package relay

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type fixture struct {
	*testing.T
	*httptest.Server
	s *server
}

func setup(t *testing.T, dir string, signup bool) *fixture {
	t.Helper()
	h, err := New(dir, signup)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t, httptest.NewServer(h), h.(*server)}
	t.Cleanup(func() { f.s.Close(); f.Server.Close() })
	return f
}

const testAccount = `{"username":"临时用户","password":"testing-only"}`

func (f *fixture) api(path, body string, cookie *http.Cookie, status int) *http.Cookie {
	f.Helper()
	method := "POST"
	if path == "me" {
		method = "GET"
	}
	r, err := http.NewRequest(method, f.URL+"/api/"+path, strings.NewReader(body))
	if err != nil {
		f.Fatal(err)
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	if method == "POST" {
		r.Header.Set("Origin", f.URL)
	}
	r.Header.Set("Content-Type", "application/json")
	res, err := f.Client().Do(r)
	if err != nil {
		f.Fatal(err)
	}
	defer res.Body.Close()
	var obj map[string]string
	if err := json.NewDecoder(res.Body).Decode(&obj); err != nil {
		f.Fatal(err)
	}
	if res.StatusCode != status || (status >= 400 && obj["error"] == "") || (status == 200 && path != "logout" && obj["username"] == "") {
		f.Fatalf("%s: got %d %v, want %d", path, res.StatusCode, obj, status)
	}
	if status != 200 || path == "me" {
		return nil
	}
	if len(res.Cookies()) != 1 {
		f.Fatal("expected one session cookie")
	}
	return res.Cookies()[0]
}

func TestAccounts(t *testing.T) {
	dir := t.TempDir()
	f := setup(t, dir, true)
	f.api("me", "", nil, 401)
	f.api("register", `{"username":"临时用户","password":"short"}`, nil, 400)
	a := f.api("register", testAccount, nil, 200)
	if a.SameSite != http.SameSiteStrictMode || !a.HttpOnly || a.Path != "/api/" || len(a.Value) != 64 {
		t.Fatal("unexpected cookie configuration")
	}
	f.api("me", "", a, 200)
	f.api("register", testAccount, nil, 409)
	f.api("login", strings.Replace(testAccount, "testing-only", "wrong-test-password", 1), nil, 401)
	data, err := os.ReadFile(filepath.Join(dir, "accounts.json"))
	if err != nil || bytes.Contains(data, []byte("testing-only")) || bytes.Contains(data, []byte(a.Value)) {
		t.Fatal("invalid account storage", err)
	}
	for _, path := range []string{"logout", "live"} {
		method := "POST"
		if path == "live" {
			method = "GET"
		}
		r := httptest.NewRequest(method, f.URL+"/api/"+path, nil)
		r.AddCookie(a)
		r.Header.Set("Origin", "https://different.invalid")
		res := httptest.NewRecorder()
		f.s.ServeHTTP(res, r)
		if res.Code != 403 {
			t.Errorf("%s: origin not checked", path)
		}
	}
	f.api("me", "", a, 200)
	f.s.Close()
	g := setup(t, dir, false)
	g.api("me", "", a, 401)
	g.api("register", testAccount, nil, 403)
	b := g.api("login", testAccount, nil, 200)
	if a.Value == b.Value {
		t.Fatal("expected independent login")
	}
	if g.api("logout", "", b, 200).MaxAge >= 0 {
		t.Fatal("cookie still active")
	}
	g.api("me", "", b, 401)
}

type event struct {
	Type, ID, Self, Phase, Role, Source, Error, Text, Reason, System, Action, Key string
	InputToken                                                                    string
	Button, DeltaX, DeltaY                                                        int
	Devices                                                                       []device
	Peer                                                                          device
	X, Y                                                                          float64
	Step                                                                          int
}

func (c *socket) nextEvent(want string) event {
	c.Helper()
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		var got event
		if err := c.ReadJSON(&got); err != nil {
			c.Fatalf("want %s: %v", want, err)
		}
		if got.Type == "devices" || (got.Type == "session" && want == "sys") {
			continue
		}
		if got.Type != want {
			c.Fatalf("want %s, got %+v", want, got)
		}
		return got
	}
}

type socket struct {
	*testing.T
	*websocket.Conn
	id string
}

type obj = map[string]any

func (f *fixture) connect(cookie *http.Cookie, name string, share, jpegOnly bool) *socket {
	f.Helper()
	h := http.Header{"Origin": {f.URL}, "Cookie": {cookie.Name + "=" + cookie.Value}}
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(f.URL, "http")+"/api/live", h)
	if err != nil {
		f.Fatal(err)
	}
	f.Cleanup(func() { conn.Close() })
	c := &socket{f.T, conn, ""}
	c.send(obj{"type": "hello", "kind": "desktop", "name": name, "canShare": share, "jpegOnly": jpegOnly})
	e := c.next("devices")
	c.id = e.Self
	if c.id == "" {
		f.Fatal("missing self")
	}
	return c
}

func (c *socket) send(value any) {
	c.Helper()
	var err error
	if b, ok := value.([]byte); ok {
		err = c.WriteMessage(websocket.BinaryMessage, b)
	} else {
		err = c.WriteJSON(value)
	}
	if err != nil {
		c.Fatal(err)
	}
}

func (c *socket) next(want string) event {
	c.Helper()
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		var got event
		if err := c.ReadJSON(&got); err != nil {
			c.Fatalf("want %s: %v", want, err)
		}
		if got.Type == "devices" && want != "devices" {
			continue
		}
		if got.Type != want || (want == "error" && got.Error == "") {
			c.Fatalf("want %s, got %+v", want, got)
		}
		return got
	}
}

func (c *socket) rejected(value any) {
	c.Helper()
	c.send(value)
	c.next("error")
}

func phase(t *testing.T, host, viewer *socket, want string) string {
	t.Helper()
	h, v := host.next("session"), viewer.next("session")
	if _, err := hex.DecodeString(h.ID); err != nil || len(h.ID) != 16 || h.ID != v.ID || h.Role != "host" || v.Role != "viewer" || h.Peer.ID != viewer.id || v.Peer.ID != host.id || h.Phase != want || v.Phase != want || h.Source != v.Source || h.Peer.Busy != (want != "ended") {
		t.Fatalf("want %s, got %+v and %+v", want, h, v)
	}
	return h.ID
}

func TestAttendedSharing(t *testing.T) {
	f := setup(t, t.TempDir(), true)
	a := f.api("register", testAccount, nil, 200)
	b := f.api("login", testAccount, nil, 200)
	other := f.api("register", strings.Replace(testAccount, "临时用户", "其他测试用户", 1), nil, 200)
	host := f.connect(a, "工作台", false, false)
	viewer := f.connect(b, "查看端", false, false)
	third := f.connect(other, "另一个账号", true, false)
	if len(host.next("devices").Devices) != 2 {
		t.Fatal("device list mismatch")
	}
	request := obj{"type": "request", "peer": host.id}
	viewer.rejected(request)
	host.send(obj{"type": "availability", "canShare": true})
	host.next("devices")
	third.rejected(request)
	host.rejected(request)
	viewer.send(request)
	id := phase(t, host, viewer, "pending")
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewGray(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}
	frame := append([]byte(id+"\x01"), jpg.Bytes()...)
	host.rejected(frame)
	host.rejected(obj{"type": "availability", "canShare": false})
	accept := obj{"type": "accept", "id": id, "source": "board"}
	viewer.rejected(accept)
	host.send(accept)
	phase(t, host, viewer, "view")
	viewer.rejected(frame)
	host.rejected([]byte(id + "\x04invalid"))
	host.rejected([]byte(id + "\x01bad jpeg"))
	for _, packet := range [][]byte{frame, []byte(id + "\x02\x00\x00\x00\x01\x65\x01"), []byte(id + "\x03\x00\x00\x01\x41\x01")} {
		host.send(packet)
		kind, got, err := viewer.ReadMessage()
		if err != nil || kind != websocket.BinaryMessage || !bytes.Equal(got, packet) {
			t.Fatal("media mismatch", err)
		}
	}
	mark := obj{"type": "mark", "id": id, "x": 0, "y": 0.7}
	page := obj{"type": "page", "id": id, "step": 1}
	grant := obj{"type": "grant", "id": id}
	viewer.rejected(page)
	viewer.rejected(mark)
	host.rejected(grant)
	viewer.send(obj{"type": "ask", "id": id})
	phase(t, host, viewer, "requested")
	viewer.rejected(page)
	viewer.rejected(mark)
	viewer.rejected(grant)
	host.send(grant)
	phase(t, host, viewer, "control")
	host.rejected(mark)
	host.rejected(page)
	for _, invalid := range []any{nil, 0, -2, 2, 0.5, "1"} {
		viewer.rejected(obj{"type": "page", "id": id, "step": invalid})
	}
	for _, step := range []int{-1, 1} {
		viewer.send(obj{"type": "page", "id": id, "step": step})
		if got := host.next("page"); got.Step != step || got.ID != id {
			t.Fatal("incorrect page event")
		}
	}
	viewer.rejected(obj{"type": "mark", "id": id, "x": 1.01, "y": 0})
	viewer.rejected(obj{"type": "mark", "id": id, "y": 0})
	viewer.rejected(obj{"type": "note", "id": id, "text": strings.Repeat("注", 121)})
	viewer.rejected(obj{"type": "unknown", "id": id})
	viewer.rejected(obj{"type": "clear", "id": id, "extra": true})
	viewer.send(mark)
	if got := host.next("mark"); got.X != 0 || got.Y != 0.7 || got.ID != id {
		t.Fatal("incorrect mark")
	}
	viewer.send(obj{"type": "note", "id": id, "text": "看这里"})
	if host.next("note").Text != "看这里" {
		t.Fatal("incorrect note")
	}
	viewer.send(obj{"type": "clear", "id": id})
	host.next("clear")
	host.send(obj{"type": "revoke", "id": id})
	phase(t, host, viewer, "view")
	viewer.rejected(page)
	viewer.rejected(mark)
	viewer.send(obj{"type": "stop", "id": id})
	phase(t, host, viewer, "ended")
	host.rejected(frame)
	viewer.send(request)
	newID := phase(t, host, viewer, "pending")
	host.rejected(accept)
	host.send(obj{"type": "decline", "id": newID})
	phase(t, host, viewer, "ended")
	secondTab := f.connect(a, "第二个标签页", false, false)
	viewer.send(request)
	phase(t, host, viewer, "pending")
	secondTab.rejected(request)
	f.api("logout", "", a, 200)
	if e := viewer.next("session"); e.Phase != "ended" || e.Reason == "" {
		t.Fatal("logout did not end session")
	}
	for _, tab := range []*socket{host, secondTab} {
		tab.SetReadDeadline(time.Now().Add(3 * time.Second))
		for {
			_, _, err := tab.ReadMessage()
			if err == nil {
				continue // drain any devices event queued before logout
			}
			if timeout, ok := err.(interface{ Timeout() bool }); ok && timeout.Timeout() {
				t.Fatal("socket still connected after logout")
			}
			break
		}
	}
	viewer.send(obj{"type": "ping"})
	viewer.next("pong")
	f.api("me", "", b, 200)
}

func TestTimeoutAndDisconnect(t *testing.T) {
	f := setup(t, t.TempDir(), true)
	a := f.api("register", testAccount, nil, 200)
	host := f.connect(a, "电脑", true, false)
	viewer := f.connect(a, "平板", false, true)
	request := obj{"type": "request", "peer": host.id}
	viewer.send(request)
	phase(t, host, viewer, "pending")
	f.s.mu.Lock()
	q := f.s.devices["临时用户"][host.id].sharing
	q.timer.Reset(time.Millisecond)
	f.s.mu.Unlock()
	phase(t, host, viewer, "ended")
	viewer.send(request)
	id := phase(t, host, viewer, "pending")
	host.send(obj{"type": "accept", "id": id, "source": "screen"})
	if e := host.next("session"); !e.Peer.JPEGOnly || e.Source != "screen" {
		t.Fatal("missing media negotiation")
	}
	viewer.next("session")
	host.rejected([]byte(id + "\x02\x00\x00\x00\x01\x65\x01"))
	viewer.send(obj{"type": "ask", "id": id})
	phase(t, host, viewer, "requested")
	host.send(obj{"type": "grant", "id": id})
	phase(t, host, viewer, "control")
	viewer.rejected(obj{"type": "page", "id": id, "step": 1})
	viewer.Close()
	if e := host.next("session"); e.Phase != "ended" || e.Peer.Busy {
		t.Fatal("disconnect did not end session")
	}
	if e := host.next("devices"); len(e.Devices) != 1 || e.Devices[0].Busy {
		t.Fatal("stale device list")
	}
}
