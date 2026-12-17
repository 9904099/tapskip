package deskbridge

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gorilla/websocket"
	"tapskip.local/client/internal/native"
	"tapskip.local/client/internal/relay"
)

type sessionMessage struct {
	Type, ID, Role, Phase, Source, System, InputToken, Reason, Error string
}

type devicesMessage struct {
	Type    string `json:"type"`
	Self    string `json:"self"`
	Devices []struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		CanInput bool   `json:"canInput"`
	} `json:"devices"`
}

type sysMessage struct {
	Type, ID, Action, Phase, Error, Key, Text string
	X, Y, DeltaX, DeltaY                      float64
	Button                                    int
	Down                                      bool
}

func readDevices(t *testing.T, conn *websocket.Conn) devicesMessage {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(4 * time.Second))
	var got devicesMessage
	if err := conn.ReadJSON(&got); err != nil {
		t.Fatalf("read devices: %v", err)
	}
	if got.Type != "devices" {
		t.Fatalf("want devices, got %+v", got)
	}
	return got
}

func nextSession(t *testing.T, conn *websocket.Conn) sessionMessage {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(4 * time.Second))
	for {
		var got sessionMessage
		if err := conn.ReadJSON(&got); err != nil {
			t.Fatalf("read session: %v", err)
		}
		if got.Type == "devices" {
			continue
		}
		if got.Type != "session" {
			t.Fatalf("want session, got %+v", got)
		}
		return got
	}
}

func nextSystem(t *testing.T, conn *websocket.Conn) sysMessage {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(4 * time.Second))
	for {
		var got sysMessage
		if err := conn.ReadJSON(&got); err != nil {
			t.Fatalf("read system event: %v", err)
		}
		if got.Type == "devices" {
			continue
		}
		if got.Type != "sys" {
			t.Fatalf("want sys event, got %+v", got)
		}
		return got
	}
}

func sendJSON(t *testing.T, conn *websocket.Conn, value any) {
	t.Helper()
	if err := conn.WriteJSON(value); err != nil {
		t.Fatal(err)
	}
}

func postJSON(t *testing.T, base, path string, body any, cookie *http.Cookie, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	r, err := http.NewRequest(http.MethodPost, base+"/api/"+path, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", base)
	if cookie != nil {
		r.AddCookie(cookie)
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(res.Body)
	res.Body.Close()
	return res, data
}

func cookieNamed(cookies []*http.Cookie, name string) *http.Cookie {
	for _, c := range cookies {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestBridgeRealSessionExecutionRevocationAndIsolation(t *testing.T) {
	t.Setenv("TAPSKIP_NATIVE_INPUT", "")
	var executed []native.Event
	released := 0
	native.Hook = func(e native.Event) error {
		executed = append(executed, e)
		return nil
	}
	native.ReleaseHook = func() { released++ }
	t.Cleanup(func() {
		native.Hook = nil
		native.ReleaseHook = nil
	})

	relayHandler, err := relay.New(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(relayHandler)
	t.Cleanup(func() {
		_ = relayHandler.(io.Closer).Close()
		upstream.Close()
	})
	assets := fstest.MapFS{
		"webdist/index.html":    {Data: []byte("<!doctype html><html><head></head><body>bridge</body></html>")},
		"webdist/assets/app.js": {Data: []byte("console.log('bridge')")},
	}
	bridge, err := Start(upstream.URL, assets)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bridge.Close() })

	page, err := http.Get(bridge.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	html, _ := io.ReadAll(page.Body)
	page.Body.Close()
	if page.StatusCode != http.StatusOK || !strings.Contains(string(html), `/__tapskip_bridge.js`) {
		t.Fatalf("workbench did not inject the bridge script: %d %s", page.StatusCode, html)
	}
	script, err := http.Get(bridge.URL + "/__tapskip_bridge.js")
	if err != nil {
		t.Fatal(err)
	}
	scriptBody, _ := io.ReadAll(script.Body)
	script.Body.Close()
	secretMatches := regexp.MustCompile(`secret:"([0-9a-f]+)"`).FindSubmatch(scriptBody)
	if script.StatusCode != http.StatusOK || len(secretMatches) != 2 {
		t.Fatalf("bridge secret missing: %d %s", script.StatusCode, scriptBody)
	}
	if !strings.Contains(string(scriptBody), "server:"+jsonString(upstream.URL)) {
		t.Fatalf("bridge server origin missing: %s", scriptBody)
	}
	secret := string(secretMatches[1])

	account := map[string]string{"username": "bridge_test_user", "password": "testing-only"}
	reg, _ := postJSON(t, bridge.URL, "register", account, nil, nil)
	if reg.StatusCode != http.StatusOK {
		t.Fatalf("register through bridge: %d", reg.StatusCode)
	}
	hostCookie := cookieNamed(reg.Cookies(), "tapskip_session")
	login, _ := postJSON(t, bridge.URL, "login", account, nil, nil)
	viewerCookie := cookieNamed(login.Cookies(), "tapskip_session")
	if login.StatusCode != http.StatusOK || hostCookie == nil || viewerCookie == nil {
		t.Fatalf("login through bridge failed: %d", login.StatusCode)
	}

	wsBase := "ws" + strings.TrimPrefix(bridge.URL, "http") + "/api/live"
	header := func(c *http.Cookie) http.Header {
		return http.Header{"Origin": {bridge.URL}, "Cookie": {c.Name + "=" + c.Value}}
	}
	host, _, err := websocket.DefaultDialer.Dial(wsBase, header(hostCookie))
	if err != nil {
		t.Fatal("host websocket through bridge:", err)
	}
	t.Cleanup(func() { host.Close() })
	sendJSON(t, host, map[string]any{"type": "hello", "kind": "desktop", "name": "桥接被控端", "canShare": false, "canInput": true, "jpegOnly": false})
	hostList := readDevices(t, host)
	hostID := hostList.Self
	if hostID == "" || len(hostList.Devices) != 1 || !hostList.Devices[0].CanInput {
		t.Fatalf("host capability or identity missing: %+v", hostList)
	}

	viewer, _, err := websocket.DefaultDialer.Dial(wsBase, header(viewerCookie))
	if err != nil {
		t.Fatal("viewer websocket through bridge:", err)
	}
	t.Cleanup(func() { viewer.Close() })
	sendJSON(t, viewer, map[string]any{"type": "hello", "kind": "desktop", "name": "查看端", "canShare": false, "canInput": false, "jpegOnly": false})
	_ = readDevices(t, host)
	viewerList := readDevices(t, viewer)
	if len(viewerList.Devices) != 2 {
		t.Fatalf("viewer device list not relayed: %+v", viewerList)
	}

	sendJSON(t, host, map[string]any{"type": "availability", "canShare": true})
	_ = readDevices(t, host)
	_ = readDevices(t, viewer)
	sendJSON(t, viewer, map[string]any{"type": "request", "peer": hostID})
	hostPending := nextSession(t, host)
	viewerPending := nextSession(t, viewer)
	if hostPending.ID == "" || hostPending.ID != viewerPending.ID || hostPending.Phase != "pending" || viewerPending.Phase != "pending" {
		t.Fatalf("pending sessions differ: %+v / %+v", hostPending, viewerPending)
	}
	sessionID := hostPending.ID
	sendJSON(t, host, map[string]any{"type": "accept", "id": sessionID, "source": "screen"})
	_ = nextSession(t, host)
	_ = nextSession(t, viewer)
	sendJSON(t, viewer, map[string]any{"type": "sys-request", "id": sessionID})
	_ = nextSession(t, viewer)
	_ = nextSession(t, host)
	sendJSON(t, host, map[string]any{"type": "sys-grant", "id": sessionID})
	_ = nextSession(t, viewer)
	// Relay sends the token only on the host's own session update.
	var token string
	for i := 0; i < 3 && token == ""; i++ {
		e := nextSession(t, host)
		token = e.InputToken
	}
	if token == "" {
		t.Fatal("host input token missing after sys-grant")
	}

	sendJSON(t, viewer, map[string]any{"type": "sys", "id": sessionID, "action": "pointer", "phase": "down", "x": 0.25, "y": 0.5, "button": 0})
	relayed := nextSystem(t, host)
	if relayed.Action != "pointer" || relayed.X != 0.25 || relayed.Y != 0.5 {
		t.Fatalf("unexpected relayed event: %+v", relayed)
	}
	event := map[string]any{
		"type": "sys", "id": sessionID, "action": "pointer",
		"phase": "down", "x": 0.25, "y": 0.5, "button": 0,
	}
	bridgeSecret := map[string]string{"X-TapSkip-Bridge": secret}

	run := func(cookie *http.Cookie, body map[string]any, headers map[string]string, status int) []byte {
		t.Helper()
		res, data := postJSON(t, bridge.URL, "native-input", body, cookie, headers)
		if res.StatusCode != status {
			t.Fatalf("native-input status %d, want %d: %s", res.StatusCode, status, data)
		}
		return data
	}
	validBody := map[string]any{"id": sessionID, "token": token, "event": event}

	// The local bridge secret is not accepted from a cross-site page.
	run(hostCookie, validBody, map[string]string{"X-TapSkip-Bridge": secret, "Origin": "https://attacker.invalid"}, http.StatusForbidden)
	run(hostCookie, validBody, nil, http.StatusForbidden)
	run(hostCookie, map[string]any{"id": sessionID, "token": "wrong-token", "event": event}, bridgeSecret, http.StatusForbidden)
	run(viewerCookie, validBody, bridgeSecret, http.StatusForbidden)
	if len(executed) != 0 {
		t.Fatalf("rejected requests executed native input: %+v", executed)
	}
	run(hostCookie, validBody, bridgeSecret, http.StatusOK)
	if len(executed) != 1 || executed[0].Action != "pointer" || executed[0].Phase != "down" {
		t.Fatalf("native backend did not receive the authorized pointer: %+v", executed)
	}

	// Revoke on the remote Hub. The Hub must not execute on its own machine,
	// and the bridge must reject its now-stale token on the next attempt.
	sendJSON(t, host, map[string]any{"type": "sys-revoke", "id": sessionID})
	_ = nextSession(t, viewer)
	_ = nextSession(t, host)
	if released != 0 {
		t.Fatalf("remote Hub executed a local OS release: %d", released)
	}
	run(hostCookie, validBody, bridgeSecret, http.StatusForbidden)
	if len(executed) != 1 {
		t.Fatal("revoked bridge token executed input")
	}
	// A page-local release is the one path that must free this machine's
	// still-held key or button state even if the remote session is gone.
	run(hostCookie, map[string]any{"id": sessionID, "token": "", "event": map[string]any{"type": "sys", "id": sessionID, "action": "release"}}, bridgeSecret, http.StatusOK)
	if released != 1 {
		t.Fatalf("local release did not clear OS state: %d", released)
	}
}
