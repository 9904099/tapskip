package padrelayclient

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
		session: "test-session", username: "alice", password: "testing-only",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	host, err := client.StartHost(ctx, HostOptions{ID: "pc-test", Name: "测试电脑", Width: 1280, Height: 720})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Stop()

	register := <-registered
	if register["t"] != "register" || register["username"] != "alice" || register["password"] != "testing-only" ||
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
