package padrelayclient

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"tapskip.local/client/internal/native"
)

// TestLivePadRelay is opt-in: it expects a running PadRelay 1.x server and an
// account that owns at least one registered device. The compatibility script
// starts an isolated old server and a synthetic device before calling this.
func TestLivePadRelay(t *testing.T) {
	server := os.Getenv("TAPSKIP_PADRELAY_SERVER")
	if server == "" {
		t.Skip("set TAPSKIP_PADRELAY_SERVER to run against a live PadRelay server")
	}
	user := os.Getenv("TAPSKIP_PADRELAY_USER")
	pass := os.Getenv("TAPSKIP_PADRELAY_PASSWORD")
	deviceID := os.Getenv("TAPSKIP_PADRELAY_DEVICE")
	c, err := New(server)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Login(context.Background(), user, pass); err != nil {
		t.Fatal(err)
	}
	if c.Username() != user {
		t.Fatalf("server returned user %q, want %q", c.Username(), user)
	}
	devices, err := c.Devices(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) == 0 {
		t.Fatal("live PadRelay server returned no devices")
	}
	found := deviceID == ""
	for _, device := range devices {
		if device.ID == deviceID {
			found = true
			if !device.Online {
				t.Fatalf("live device %q is offline", deviceID)
			}
		}
	}
	if !found {
		t.Fatalf("live device %q missing from %+v", deviceID, devices)
	}
	console, err := c.ConsoleURL(deviceID)
	if err != nil || !strings.Contains(console, "/console?") || !strings.Contains(console, "device="+deviceID) {
		t.Fatalf("unexpected console URL %q: %v", console, err)
	}
}

// TestLivePadRelayHost publishes this process as a PadRelay device, checks the
// JPEG snapshot path, attaches a legacy controller, and verifies that an old
// touch message reaches TapSkip's native input adapter.
func TestLivePadRelayHost(t *testing.T) {
	server := os.Getenv("TAPSKIP_PADRELAY_SERVER")
	if server == "" {
		t.Skip("set TAPSKIP_PADRELAY_SERVER to run against a live PadRelay server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	c, err := New(server)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Login(ctx, os.Getenv("TAPSKIP_PADRELAY_USER"), os.Getenv("TAPSKIP_PADRELAY_PASSWORD")); err != nil {
		t.Fatal(err)
	}
	host, err := c.StartHost(ctx, HostOptions{ID: "pc-host-live", Name: "PC Host", Width: 640, Height: 360})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Stop()

	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, color.RGBA{R: 10, G: 115, B: 106, A: 255})
		}
	}
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, img, &jpeg.Options{Quality: 70}); err != nil {
		t.Fatal(err)
	}
	if err := host.SendSnapshotBase64(base64.StdEncoding.EncodeToString(jpg.Bytes())); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		devices, err := c.Devices(ctx)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, device := range devices {
			if device.ID == "pc-host-live" && device.Online {
				found = true
				if !contains(device.Caps, "snapshot") {
					t.Fatalf("host device lacks snapshot capability: %+v", device.Caps)
				}
			}
		}
		if found {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("host device did not appear online: %+v", devices)
		}
		time.Sleep(50 * time.Millisecond)
	}
	snapshot, status, err := c.request(ctx, http.MethodGet, "/api/snapshot?id=pc-host-live", nil)
	if err != nil || status != http.StatusOK || len(snapshot) == 0 {
		t.Fatalf("snapshot endpoint failed: status=%d err=%v len=%d", status, err, len(snapshot))
	}

	events := make(chan native.Event, 8)
	oldHook := native.Hook
	native.Hook = func(event native.Event) error {
		events <- event
		return nil
	}
	t.Cleanup(func() { native.Hook = oldHook })
	u := *c.base
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	}
	u.Path = "/ws/control"
	u.RawQuery = "s=" + url.QueryEscape(c.Session())
	control, _, err := websocket.DefaultDialer.DialContext(ctx, u.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	_ = control.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err := control.WriteJSON(map[string]any{"t": "attach", "device": "pc-host-live"}); err != nil {
		t.Fatal(err)
	}
	for {
		_, data, err := control.ReadMessage()
		if err != nil {
			t.Fatalf("waiting for attach: %v", err)
		}
		var message map[string]any
		if json.Unmarshal(data, &message) != nil {
			continue
		}
		if message["t"] == "error" {
			t.Fatalf("attach rejected: %v", message["msg"])
		}
		if message["t"] == "attached" {
			break
		}
	}
	_ = control.WriteJSON(map[string]any{"t": "touch", "a": "down", "x": 0.25, "y": 0.5})
	select {
	case event := <-events:
		if event.Action != "pointer" || event.Phase != "down" || event.X != 0.25 || event.Y != 0.5 {
			t.Fatalf("unexpected host input event: %+v", event)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("old control touch did not reach native input")
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
