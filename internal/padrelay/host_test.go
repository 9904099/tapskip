package padrelay

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"tapskip.local/client/internal/native"
)

func TestHostRegistersPublishesSnapshotsAndMapsInput(t *testing.T) {
	oldHook := native.Hook
	events := make(chan native.Event, 32)
	native.Hook = func(event native.Event) error {
		events <- event
		return nil
	}
	t.Cleanup(func() { native.Hook = oldHook })

	registered := make(chan map[string]any, 1)
	serverMessages := make(chan map[string]any, 16)
	controlConn := make(chan *websocket.Conn, 1)
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws/device" {
			http.NotFound(w, r)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		_, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var message map[string]any
		if json.Unmarshal(data, &message) == nil {
			message["session"] = r.URL.Query().Get("s")
			registered <- message
		}
		_ = conn.WriteJSON(map[string]string{"t": "registered"})
		controlConn <- conn
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var incoming map[string]any
			if json.Unmarshal(data, &incoming) == nil {
				serverMessages <- incoming
			}
		}
	}))
	defer server.Close()

	base, _ := url.Parse(server.URL)
	client := &Client{
		base: base, http: server.Client(),
		session: "test-session", username: "alice",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	host, err := client.StartHost(ctx, HostOptions{ID: "pc-test", Name: "测试电脑", Width: 1280, Height: 720, AutoAllow: true})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Stop()

	register := <-registered
	if _, leaked := register["password"]; leaked || register["username"] != nil {
		t.Fatalf("register must authenticate with the session only: %+v", register)
	}
	if register["t"] != "register" || register["session"] != "test-session" ||
		register["id"] != "pc-test" || register["name"] != "测试电脑" || register["width"] != float64(1280) ||
		register["height"] != float64(720) {
		t.Fatalf("unexpected register: %+v", register)
	}

	snapshot := base64.StdEncoding.EncodeToString([]byte{0xff, 0xd8, 0xff, 0xd9})
	if err := host.SendSnapshotBase64(snapshot); err != nil {
		t.Fatal(err)
	}
	select {
	case message := <-serverMessages:
		if message["t"] != "snapshot" || message["jpg"] != snapshot {
			t.Fatalf("unexpected snapshot: %+v", message)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("host did not send snapshot")
	}

	conn := <-controlConn
	controls := []map[string]any{
		{"t": "start"},
		{"t": "touch", "a": "down", "x": 0.25, "y": 0.5},
		{"t": "text", "text": "a😀b"},
		{"t": "scroll2", "x": 0.5, "y": 0.5, "dy": 120},
		{"t": "key", "k": "back"},
	}
	for _, control := range controls {
		if err := conn.WriteJSON(control); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.After(3 * time.Second)
	if event := nextEvent(t, events, deadline); event.Action != "pointer" || event.Phase != "down" ||
		event.X != 0.25 || event.Y != 0.5 {
		t.Fatalf("unexpected touch event: %+v", event)
	}
	if event := nextEvent(t, events, deadline); event.Action != "text" || event.Text != "a😀b" {
		t.Fatalf("unexpected text event: %+v", event)
	}
	if event := nextEvent(t, events, deadline); event.Action != "wheel" || event.DeltaY != 120 {
		t.Fatalf("unexpected wheel event: %+v", event)
	}
	down := nextEvent(t, events, deadline)
	up := nextEvent(t, events, deadline)
	if down.Action != "key" || down.Phase != "down" || down.Key != "escape" ||
		up.Action != "key" || up.Phase != "up" || up.Key != "escape" {
		t.Fatalf("unexpected back key events: %+v %+v", down, up)
	}
}

func nextEvent(t *testing.T, events <-chan native.Event, deadline <-chan time.Time) native.Event {
	t.Helper()
	select {
	case event := <-events:
		return event
	case <-deadline:
		t.Fatal("timed out waiting for native input event")
		return native.Event{}
	}
}

// h264Relay is a minimal /ws/device endpoint that records text and binary
// frames and lets the test push relay messages to the host.
type h264Relay struct {
	server   *httptest.Server
	register chan map[string]any
	text     chan map[string]any
	binary   chan []byte
	conn     chan *websocket.Conn
}

func newH264Relay(t *testing.T) *h264Relay {
	t.Helper()
	relay := &h264Relay{
		register: make(chan map[string]any, 1), text: make(chan map[string]any, 16),
		binary: make(chan []byte, 16), conn: make(chan *websocket.Conn, 1),
	}
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	relay.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		_, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var message map[string]any
		_ = json.Unmarshal(data, &message)
		relay.register <- message
		_ = conn.WriteJSON(map[string]string{"t": "registered"})
		relay.conn <- conn
		for {
			kind, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if kind == websocket.BinaryMessage {
				relay.binary <- data
				continue
			}
			var incoming map[string]any
			if json.Unmarshal(data, &incoming) == nil {
				relay.text <- incoming
			}
		}
	}))
	t.Cleanup(relay.server.Close)
	return relay
}

func (r *h264Relay) client() *Client {
	base, _ := url.Parse(r.server.URL)
	return &Client{base: base, http: r.server.Client(), session: "s", username: "alice"}
}

func nextSignal(t *testing.T, signals <-chan HostSignal) HostSignal {
	t.Helper()
	select {
	case signal := <-signals:
		return signal
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for host signal")
		return HostSignal{}
	}
}

func TestHostH264CapabilitiesVideoAndSignals(t *testing.T) {
	oldHook := native.Hook
	native.Hook = func(native.Event) error { return nil }
	t.Cleanup(func() { native.Hook = oldHook })

	relay := newH264Relay(t)
	signals := make(chan HostSignal, 16)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	host, err := relay.client().StartHost(ctx, HostOptions{
		ID: "pc-h264", Name: "PC", Width: 1920, Height: 1080, H264: true,
		OnSignal: func(signal HostSignal) { signals <- signal },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Stop()

	register := <-relay.register
	caps, _ := register["caps"].([]any)
	want := map[string]bool{"h264": false, "h264-au": false, "touch": false, "snapshot": false}
	for _, c := range caps {
		if s, ok := c.(string); ok {
			if _, known := want[s]; known {
				want[s] = true
			}
		}
	}
	for c, seen := range want {
		if !seen {
			t.Fatalf("missing capability %q in %v", c, caps)
		}
	}

	conn := <-relay.conn
	_ = conn.WriteJSON(map[string]any{"t": "start"})
	if s := nextSignal(t, signals); s.Type != SignalStart || !s.Watching {
		t.Fatalf("unexpected start signal: %+v", s)
	}
	if s := nextSignal(t, signals); s.Type != SignalKeyframe {
		t.Fatalf("start must request a keyframe: %+v", s)
	}
	if !host.Watching() {
		t.Fatal("host should be watching after start")
	}

	idr := []byte{0, 0, 0, 1, 0x67, 1, 2, 0, 0, 0, 1, 0x68, 3, 0, 0, 0, 1, 0x65, 9, 9}
	if err := host.SendVideoBase64(base64.StdEncoding.EncodeToString(idr)); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-relay.binary:
		if string(got) != string(idr) {
			t.Fatalf("binary frame mismatch: %v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("video frame not delivered")
	}
	if err := host.SendVideo([]byte{1, 2, 3}); err == nil {
		t.Fatal("non Annex B data must be rejected")
	}
	if err := host.SendMeta(1280, 720); err != nil {
		t.Fatal(err)
	}
	if m := <-relay.text; m["t"] != "meta" || m["width"] != float64(1280) {
		t.Fatalf("unexpected meta: %+v", m)
	}

	_ = conn.WriteJSON(map[string]any{"t": "keyframe"})
	if s := nextSignal(t, signals); s.Type != SignalKeyframe {
		t.Fatalf("unexpected keyframe signal: %+v", s)
	}
	_ = conn.WriteJSON(map[string]any{"t": "quality", "level": "high", "max": 1080})
	if s := nextSignal(t, signals); s.Type != SignalQuality || s.Level != "high" || s.Max != 1080 {
		t.Fatalf("unexpected quality signal: %+v", s)
	}
	_ = conn.WriteJSON(map[string]any{"t": "quality", "level": "bogus"})
	if s := nextSignal(t, signals); s.Level != "mid" {
		t.Fatalf("unknown level must fall back to mid: %+v", s)
	}
	_ = conn.WriteJSON(map[string]any{"t": "cmd", "c": "snapshot"})
	if s := nextSignal(t, signals); s.Type != SignalSnapshot {
		t.Fatalf("unexpected snapshot signal: %+v", s)
	}
	_ = conn.WriteJSON(map[string]any{"t": "stop"})
	if s := nextSignal(t, signals); s.Type != SignalStop || s.Watching {
		t.Fatalf("unexpected stop signal: %+v", s)
	}

	// The relay going away is reported once; a local Stop is not.
	_ = conn.Close()
	if s := nextSignal(t, signals); s.Type != SignalClosed || s.Error == "" {
		t.Fatalf("unexpected closed signal: %+v", s)
	}
	select {
	case <-host.Done():
	case <-time.After(time.Second):
		t.Fatal("host not done after relay close")
	}
}

func TestHostWithoutH264RejectsVideoAndStopIsSilent(t *testing.T) {
	relay := newH264Relay(t)
	signals := make(chan HostSignal, 4)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	host, err := relay.client().StartHost(ctx, HostOptions{
		ID: "pc-jpeg", Width: 640, Height: 360,
		OnSignal: func(signal HostSignal) { signals <- signal },
	})
	if err != nil {
		t.Fatal(err)
	}
	register := <-relay.register
	for _, c := range register["caps"].([]any) {
		if c == "h264" || c == "h264-au" {
			t.Fatalf("JPEG host must not announce %v", c)
		}
	}
	if err := host.SendVideo([]byte{0, 0, 0, 1, 0x65}); err == nil {
		t.Fatal("JPEG host must reject video")
	}
	_ = host.Stop()
	select {
	case s := <-signals:
		t.Fatalf("local stop must not signal: %+v", s)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestHostRequiresLocalApprovalPerSession(t *testing.T) {
	events := make(chan native.Event, 16)
	releases := make(chan struct{}, 16)
	oldHook, oldRelease := native.Hook, native.ReleaseHook
	native.Hook = func(event native.Event) error { events <- event; return nil }
	native.ReleaseHook = func() { releases <- struct{}{} }
	t.Cleanup(func() { native.Hook, native.ReleaseHook = oldHook, oldRelease })

	relay := newH264Relay(t)
	signals := make(chan HostSignal, 16)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	host, err := relay.client().StartHost(ctx, HostOptions{
		ID: "pc-confirm", Width: 640, Height: 360,
		OnSignal: func(signal HostSignal) { signals <- signal },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Stop()
	<-relay.register
	conn := <-relay.conn
	touch := map[string]any{"t": "touch", "a": "down", "x": 0.5, "y": 0.5}

	if err := host.Allow(true); err == nil {
		t.Fatal("allow without a session must fail")
	}
	_ = conn.WriteJSON(map[string]any{"t": "start"})
	if s := nextSignal(t, signals); s.Type != SignalStart || s.Allowed {
		t.Fatalf("start must wait for approval: %+v", s)
	}
	_ = conn.WriteJSON(touch)
	_ = conn.WriteJSON(map[string]any{"t": "text", "text": "x"})
	_ = conn.WriteJSON(map[string]any{"t": "key", "k": "enter"})
	waitFor(t, func() bool { return host.Dropped() == 3 })
	select {
	case e := <-events:
		t.Fatalf("input before approval reached the system: %+v", e)
	default:
	}

	if err := host.Allow(true); err != nil || !host.Allowed() {
		t.Fatalf("allow: %v", err)
	}
	_ = conn.WriteJSON(touch)
	if e := nextEvent(t, events, time.After(3*time.Second)); e.Action != "pointer" {
		t.Fatalf("approved input: %+v", e)
	}

	// Revoking blocks input again and releases held keys/buttons.
	drain(releases)
	if err := host.Allow(false); err != nil || host.Allowed() {
		t.Fatalf("revoke: %v", err)
	}
	waitFor(t, func() bool { return len(releases) > 0 })
	_ = conn.WriteJSON(touch)
	waitFor(t, func() bool { return host.Dropped() == 4 })

	// A new session (stop, start) needs approval again.
	_ = host.Allow(true)
	_ = conn.WriteJSON(map[string]any{"t": "stop"})
	if s := nextSignal(t, signals); s.Type != SignalStop || s.Allowed {
		t.Fatalf("stop must withdraw approval: %+v", s)
	}
	_ = conn.WriteJSON(map[string]any{"t": "start"})
	if s := nextSignal(t, signals); s.Type != SignalStart || s.Allowed {
		t.Fatalf("second session must ask again: %+v", s)
	}
}

func TestHostAutoAllowForUnattendedUse(t *testing.T) {
	relay := newH264Relay(t)
	signals := make(chan HostSignal, 4)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	host, err := relay.client().StartHost(ctx, HostOptions{
		ID: "pc-auto", Width: 640, Height: 360, AutoAllow: true,
		OnSignal: func(signal HostSignal) { signals <- signal },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Stop()
	<-relay.register
	conn := <-relay.conn
	_ = conn.WriteJSON(map[string]any{"t": "start"})
	if s := nextSignal(t, signals); s.Type != SignalStart || !s.Allowed {
		t.Fatalf("unattended start must be allowed: %+v", s)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func drain(ch chan struct{}) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}

func TestHostMousePadPinchAndVirtualKeyboard(t *testing.T) {
	events := make(chan native.Event, 64)
	oldHook := native.Hook
	native.Hook = func(event native.Event) error {
		events <- event
		return nil
	}
	t.Cleanup(func() { native.Hook = oldHook })

	relay := newH264Relay(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	host, err := relay.client().StartHost(ctx, HostOptions{
		ID: "pc-mouse-kbd", Width: 1280, Height: 720, AutoAllow: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Stop()
	<-relay.register
	conn := <-relay.conn
	_ = conn.WriteJSON(map[string]any{"t": "start"})

	deadline := time.After(3 * time.Second)
	// Right-click (button 2) and double-click (button 0).
	_ = conn.WriteJSON(map[string]any{"t": "touch", "a": "click", "x": 0.4, "y": 0.6, "b": 2})
	if d, u := nextEvent(t, events, deadline), nextEvent(t, events, deadline); d.Button != 2 || d.Phase != "down" || u.Button != 2 || u.Phase != "up" {
		t.Fatalf("right click mismatch: %+v %+v", d, u)
	}
	_ = conn.WriteJSON(map[string]any{"t": "touch", "a": "dblclick", "x": 0.2, "y": 0.3})
	for i := 0; i < 4; i++ {
		if e := nextEvent(t, events, deadline); e.Action != "pointer" || e.Button != 0 {
			t.Fatalf("dblclick step %d: %+v", i, e)
		}
	}

	// 2D scroll2 (dx + dy).
	_ = conn.WriteJSON(map[string]any{"t": "scroll2", "dx": -80, "dy": 160})
	if w := nextEvent(t, events, deadline); w.Action != "wheel" || w.DeltaX != -80 || w.DeltaY != 160 {
		t.Fatalf("2D wheel mismatch: %+v", w)
	}

	// Remote pinch -> move + Ctrl down + wheel + Ctrl up.
	_ = conn.WriteJSON(map[string]any{"t": "pinch", "x": 0.5, "y": 0.5, "d1": 100, "d2": 150})
	if mv := nextEvent(t, events, deadline); mv.Action != "pointer" || mv.Phase != "move" {
		t.Fatalf("pinch move: %+v", mv)
	}
	if kd := nextEvent(t, events, deadline); kd.Key != "ctrl" || kd.Phase != "down" {
		t.Fatalf("pinch ctrl down: %+v", kd)
	}
	if wh := nextEvent(t, events, deadline); wh.Action != "wheel" || wh.DeltaY <= 0 {
		t.Fatalf("pinch zoom in wheel: %+v", wh)
	}
	if ku := nextEvent(t, events, deadline); ku.Key != "ctrl" || ku.Phase != "up" {
		t.Fatalf("pinch ctrl up: %+v", ku)
	}

	// Virtual keyboard: chord "ctrl+c", mods array, F5, key_home, stateful Shift, power ignored.
	_ = conn.WriteJSON(map[string]any{"t": "key", "k": "power"})
	_ = conn.WriteJSON(map[string]any{"t": "key", "k": "ctrl+c"})
	wantSeq := []struct{ key, phase string }{
		{"ctrl", "down"}, {"c", "down"}, {"c", "up"}, {"ctrl", "up"},
	}
	for _, w := range wantSeq {
		if e := nextEvent(t, events, deadline); e.Key != w.key || e.Phase != w.phase {
			t.Fatalf("ctrl+c got %+v, want %+v", e, w)
		}
	}
	_ = conn.WriteJSON(map[string]any{"t": "key", "k": "F5", "mods": []string{"alt"}})
	wantAltF5 := []struct{ key, phase string }{
		{"alt", "down"}, {"f5", "down"}, {"f5", "up"}, {"alt", "up"},
	}
	for _, w := range wantAltF5 {
		if e := nextEvent(t, events, deadline); e.Key != w.key || e.Phase != w.phase {
			t.Fatalf("alt+f5 got %+v, want %+v", e, w)
		}
	}
	_ = conn.WriteJSON(map[string]any{"t": "key", "k": "key_home"})
	if d, u := nextEvent(t, events, deadline), nextEvent(t, events, deadline); d.Key != "home" || u.Key != "home" {
		t.Fatalf("key_home: %+v %+v", d, u)
	}
	_ = conn.WriteJSON(map[string]any{"t": "key", "k": "shift", "a": "down"})
	_ = conn.WriteJSON(map[string]any{"t": "key", "k": "shift", "a": "up"})
	if d, u := nextEvent(t, events, deadline), nextEvent(t, events, deadline); d.Key != "shift" || d.Phase != "down" || u.Key != "shift" || u.Phase != "up" {
		t.Fatalf("stateful shift: %+v %+v", d, u)
	}
}
