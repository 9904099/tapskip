package padrelay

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
	host, err := c.StartHost(ctx, HostOptions{ID: "pc-host-live", Name: "PC Host", Width: 640, Height: 360, AutoAllow: true})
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

// TestLivePadRelayH264Host publishes an H.264 host, attaches a legacy
// controller, and checks that the relay asks for video (start/keyframe) and
// forwards our access unit, with SPS/PPS before the IDR, to the controller.
func TestLivePadRelayH264Host(t *testing.T) {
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
	signals := make(chan HostSignal, 16)
	host, err := c.StartHost(ctx, HostOptions{
		ID: "pc-h264-live", Name: "PC H264", Width: 1280, Height: 720, H264: true,
		OnSignal: func(signal HostSignal) { signals <- signal },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Stop()

	u := *c.base
	u.Scheme = map[string]string{"http": "ws", "https": "wss"}[u.Scheme]
	u.Path = "/ws/control"
	u.RawQuery = "s=" + url.QueryEscape(c.Session())
	control, _, err := websocket.DefaultDialer.DialContext(ctx, u.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	if err := control.WriteJSON(map[string]any{"t": "attach", "device": "pc-h264-live", "level": "mid", "max": 1280}); err != nil {
		t.Fatal(err)
	}
	started := false
	for !started {
		select {
		case s := <-signals:
			started = s.Type == SignalStart || s.Type == SignalKeyframe
		case <-ctx.Done():
			t.Fatal("relay never asked the H.264 host to start")
		}
	}
	idr := []byte{0, 0, 0, 1, 0x67, 0x42, 0xc0, 0x28, 0, 0, 0, 1, 0x68, 0xce, 0x3c, 0x80,
		0, 0, 0, 1, 0x65, 0x88, 0x84, 0x00, 0x33}
	if err := host.SendVideo(idr); err != nil {
		t.Fatal(err)
	}
	_ = control.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		kind, data, err := control.ReadMessage()
		if err != nil {
			t.Fatalf("waiting for forwarded video: %v", err)
		}
		if kind != websocket.BinaryMessage {
			continue
		}
		var types []byte
		for i := 0; i+3 < len(data); i++ {
			if data[i] == 0 && data[i+1] == 0 && data[i+2] == 1 {
				types = append(types, data[i+3]&31)
			}
		}
		if !bytes.Contains(types, []byte{7}) || !bytes.Contains(types, []byte{8}) || !bytes.Contains(types, []byte{5}) {
			t.Fatalf("forwarded unit lacks SPS/PPS/IDR: types=%v", types)
		}
		break
	}
	devices, err := c.Devices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, device := range devices {
		if device.ID == "pc-h264-live" && !contains(device.Caps, "h264") {
			t.Fatalf("H.264 host lacks h264 capability: %+v", device.Caps)
		}
	}
}
