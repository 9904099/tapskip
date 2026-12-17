package relay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"tapskip.local/client/internal/native"
)

func TestSystemInputRequiresSeparateGrantAndDiesOnRevoke(t *testing.T) {
	t.Setenv("TAPSKIP_NATIVE_INPUT", "1")
	f := setup(t, t.TempDir(), true)
	a := f.api("register", testAccount, nil, 200)
	b := f.api("login", testAccount, nil, 200)
	host := f.connect(a, "控制端", false, false)
	viewer := f.connect(b, "查看端", false, false)
	host.send(obj{"type": "capabilities", "canInput": true})
	host.send(obj{"type": "availability", "canShare": true})
	host.next("devices")
	viewer.next("devices")
	viewer.send(obj{"type": "request", "peer": host.id})
	id := phase(t, host, viewer, "pending")
	host.send(obj{"type": "accept", "id": id, "source": "screen"})
	host.next("session")
	viewer.next("session")
	viewer.rejected(obj{"type": "sys", "id": id, "action": "key", "phase": "down", "key": "a", "down": true})
	viewer.send(obj{"type": "sys-request", "id": id})
	if e := viewer.next("session"); e.System != "requested" {
		t.Fatalf("missing sys request %+v", e)
	}
	host.next("session")
	viewer.rejected(obj{"type": "sys", "id": id, "action": "pointer", "phase": "down", "button": 0, "x": 0.5, "y": 0.5})
	host.send(obj{"type": "sys-grant", "id": id})
	viewer.next("session")
	if e := host.next("session"); e.System != "allowed" {
		t.Fatalf("missing sys grant %+v", e)
	}
	viewer.send(obj{"type": "sys", "id": id, "action": "pointer", "phase": "down", "button": 0, "x": 0.1, "y": 0.7})
	if e := host.nextEvent("sys"); e.Action != "pointer" || e.Phase != "down" || e.Button != 0 {
		t.Fatalf("got %+v", e)
	}
	viewer.send(obj{"type": "sys", "id": id, "action": "text", "text": "你好 TapSkip"})
	if e := host.nextEvent("sys"); e.Action != "text" || e.Text != "你好 TapSkip" {
		t.Fatalf("system text not relayed: %+v", e)
	}
	viewer.rejected(obj{"type": "sys", "id": id, "action": "key", "phase": "down", "key": "a\n", "down": true})
	host.send(obj{"type": "sys-revoke", "id": id})
	viewer.next("session")
	host.next("session")
	viewer.rejected(obj{"type": "sys", "id": id, "action": "pointer", "phase": "down", "button": 0, "x": 0.1, "y": 0.7})
}

func TestSystemInputHostTokenOnly(t *testing.T) {
	t.Setenv("TAPSKIP_NATIVE_INPUT", "1")
	f := setup(t, t.TempDir(), true)
	a := f.api("register", testAccount, nil, 200)
	host := f.connect(a, "控制端", false, false)
	viewer := f.connect(f.api("login", testAccount, nil, 200), "查看端", false, false)
	host.send(obj{"type": "capabilities", "canInput": true})
	host.send(obj{"type": "availability", "canShare": true})
	host.next("devices")
	viewer.next("devices")
	viewer.send(obj{"type": "request", "peer": host.id})
	id := phase(t, host, viewer, "pending")
	host.send(obj{"type": "accept", "id": id, "source": "screen"})
	host.next("session")
	viewer.next("session")
	viewer.send(obj{"type": "sys-request", "id": id})
	viewer.next("session")
	host.next("session")
	host.send(obj{"type": "sys-grant", "id": id})
	viewer.next("session")
	e := host.next("session")
	if e.InputToken == "" {
		t.Fatal("missing input token")
	}
}

func TestNativeInputEndpointExecutesOnceAndReleasesOnRevoke(t *testing.T) {
	t.Setenv("TAPSKIP_NATIVE_INPUT", "1")
	var got []native.Event
	released := 0
	native.Hook = func(e native.Event) error {
		got = append(got, e)
		return nil
	}
	native.ReleaseHook = func() { released++ }
	t.Cleanup(func() {
		native.Hook = nil
		native.ReleaseHook = nil
	})
	f := setup(t, t.TempDir(), true)
	cookie := f.api("register", testAccount, nil, 200)
	host := f.connect(cookie, "控制端", false, false)
	viewer := f.connect(f.api("login", testAccount, nil, 200), "查看端", false, false)
	host.send(obj{"type": "availability", "canShare": true})
	host.next("devices")
	viewer.next("devices")
	viewer.send(obj{"type": "request", "peer": host.id})
	id := phase(t, host, viewer, "pending")
	host.send(obj{"type": "accept", "id": id, "source": "screen"})
	host.next("session")
	viewer.next("session")
	viewer.send(obj{"type": "sys-request", "id": id})
	viewer.next("session")
	host.next("session")
	host.send(obj{"type": "sys-grant", "id": id})
	viewer.next("session")
	token := host.next("session").InputToken
	if token == "" {
		t.Fatal("host token missing")
	}
	call := func(token string, status int) {
		t.Helper()
		event, _ := json.Marshal(map[string]any{
			"type": "sys", "id": id, "action": "pointer",
			"phase": "down", "x": 0.25, "y": 0.5, "button": 0,
		})
		body, _ := json.Marshal(map[string]any{"id": id, "token": token, "event": json.RawMessage(event)})
		r, err := http.NewRequest(http.MethodPost, f.URL+"/api/native-input", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.AddCookie(cookie)
		r.Header.Set("Origin", f.URL)
		r.Header.Set("Content-Type", "application/json")
		res, err := f.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != status {
			var out map[string]string
			_ = json.NewDecoder(res.Body).Decode(&out)
			t.Fatalf("native input status %d, want %d: %v", res.StatusCode, status, out)
		}
	}
	call("wrong-token", http.StatusForbidden)
	call(token, http.StatusOK)
	if len(got) != 1 || got[0].Action != "pointer" || got[0].Phase != "down" || got[0].X != 0.25 || got[0].Y != 0.5 {
		t.Fatalf("native backend did not receive pointer: %+v", got)
	}
	host.send(obj{"type": "sys-revoke", "id": id})
	viewer.next("session")
	host.next("session")
	if released == 0 {
		t.Fatal("revoke did not release OS input")
	}
	call(token, http.StatusForbidden)
	if len(got) != 1 {
		t.Fatal("revoked token executed an event")
	}
}

func TestNativeInputRechecksTokenAfterBackendLockWait(t *testing.T) {
	t.Setenv("TAPSKIP_NATIVE_INPUT", "1")
	calls := 0
	native.Hook = func(e native.Event) error {
		calls++
		return nil
	}
	native.ReleaseHook = func() {}
	t.Cleanup(func() {
		native.Hook = nil
		native.ReleaseHook = nil
	})
	f := setup(t, t.TempDir(), true)
	cookie := f.api("register", testAccount, nil, 200)
	host := f.connect(cookie, "控制端", false, false)
	viewer := f.connect(f.api("login", testAccount, nil, 200), "查看端", false, false)
	host.send(obj{"type": "availability", "canShare": true})
	host.next("devices")
	viewer.next("devices")
	viewer.send(obj{"type": "request", "peer": host.id})
	id := phase(t, host, viewer, "pending")
	host.send(obj{"type": "accept", "id": id, "source": "screen"})
	host.next("session")
	viewer.next("session")
	viewer.send(obj{"type": "sys-request", "id": id})
	viewer.next("session")
	host.next("session")
	host.send(obj{"type": "sys-grant", "id": id})
	viewer.next("session")
	token := host.next("session").InputToken
	if token == "" {
		t.Fatal("host token missing")
	}

	// Hold the backend lock before sending the request. The request passes the
	// pre-lock checks and waits at nativeRun.Lock(); revoke while it waits.
	nativeRun.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			nativeRun.Unlock()
		}
	}()
	done := make(chan error, 1)
	go func() {
		event, _ := json.Marshal(map[string]any{
			"type": "sys", "id": id, "action": "pointer",
			"phase": "down", "x": 0.25, "y": 0.5, "button": 0,
		})
		body, _ := json.Marshal(map[string]any{"id": id, "token": token, "event": json.RawMessage(event)})
		r, err := http.NewRequest(http.MethodPost, f.URL+"/api/native-input", bytes.NewReader(body))
		if err != nil {
			done <- err
			return
		}
		r.AddCookie(cookie)
		r.Header.Set("Origin", f.URL)
		r.Header.Set("Content-Type", "application/json")
		res, err := f.Client().Do(r)
		if err != nil {
			done <- err
			return
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusForbidden {
			done <- fmt.Errorf("native input status %d, want 403", res.StatusCode)
			return
		}
		done <- nil
	}()
	// Give the local request time to pass the pre-lock authorization checks
	// and block on the backend lock before revoking it.
	time.Sleep(300 * time.Millisecond)
	host.send(obj{"type": "sys-revoke", "id": id})
	viewer.next("session")
	host.next("session")
	nativeRun.Unlock()
	unlocked = true
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("native input request did not finish")
	}
	if calls != 0 {
		t.Fatalf("revoked queued event reached native backend %d times", calls)
	}
}
