package main

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSnapshotWaitersShareRequestAndRejectOldConnection(t *testing.T) {
	c := &WSConn{ctlQ: make(chan []byte, 2)}
	d := &Device{conn: c, seen: time.Now(), Caps: []string{"snapshot"}}
	h := &Hub{devices: map[string]*Device{"d": d}}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	got := make(chan []byte, 2)
	read := func() {
		jpg, _ := h.snapshotFresh(ctx, "d", time.Second)
		got <- jpg
	}
	go read()
	select {
	case <-c.ctlQ:
	case <-ctx.Done():
		t.Fatal("snapshot command was not queued")
	}
	go read()
	picture := []byte("new picture")
	h.setSnap("d", &WSConn{}, []byte("stale picture"))
	h.setSnap("d", c, picture)
	for range 2 {
		select {
		case jpg := <-got:
			if !bytes.Equal(jpg, picture) {
				t.Fatalf("expected current picture, got %q", jpg)
			}
		case <-ctx.Done():
			t.Fatal("snapshot waiter did not wake")
		}
	}
	if len(c.ctlQ) != 0 {
		t.Fatal("sent redundant capture command")
	}
}

func TestSnapshotWaitCanBeCancelled(t *testing.T) {
	c := &WSConn{ctlQ: make(chan []byte, 1)}
	d := &Device{conn: c, seen: time.Now(), Caps: []string{"snapshot"},
		snap: []byte("cached"), snapAt: time.Now().Add(-7 * time.Second)}
	h := &Hub{devices: map[string]*Device{"d": d}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	returned := make(chan []byte, 1)
	go func() {
		jpg, _ := h.snapshotFresh(ctx, "d", time.Minute)
		returned <- jpg
	}()
	select {
	case <-c.ctlQ:
	case <-time.After(time.Second):
		t.Fatal("snapshot command was not queued")
	}
	cancel()
	select {
	case jpg := <-returned:
		if !bytes.Equal(jpg, d.snap) {
			t.Fatal("lost cached image after cancellation")
		}
	case <-time.After(time.Second):
		t.Fatal("wait did not respect cancellation")
	}
}

func TestDelayedStopCannotStopActiveOrReplacedEncoder(t *testing.T) {
	c := &WSConn{ctlQ: make(chan []byte, 2)}
	d := &Device{conn: c, idleSince: time.Now()}
	key := "d"
	h := &Hub{devices: map[string]*Device{key: d}, controls: map[*WSConn]*controlState{}}
	idle := d.idleSince
	viewer := &WSConn{}
	h.controls[viewer] = &controlState{device: key}
	h.stopIdleCapture(key, d, idle)
	delete(h.controls, viewer)
	h.devices[key] = &Device{conn: c, idleSince: idle}
	h.stopIdleCapture(key, d, idle)
	if len(c.ctlQ) != 0 {
		t.Fatal("stopped an active or replacement capture")
	}
	h.stopIdleCapture(key, h.devices[key], idle)
	h.stopIdleCapture(key, h.devices[key], idle)
	if len(c.ctlQ) != 1 || !bytes.Contains(<-c.ctlQ, []byte(`"stop"`)) {
		t.Fatal("a truly idle encoder must stop exactly once")
	}
}

func TestLegacyAccountFileAndFailedRegistration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accounts.json")
	// PBKDF2-HMAC-SHA256 with 120,000 rounds and the original file format.
	old := `{"users":{"test-user":{"salt":"000102030405060708090a0b0c0d0e0f","hash":"98f6ee2b6f0a2d85bec9f85ba8e5dbed22c462fd349f1b1e6f0a36ac1ffb85a9","created":1},` +
		`"empty-hash":{"salt":"000102030405060708090a0b0c0d0e0f","hash":"","created":1}}}`
	if err := os.WriteFile(path, []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := openAccounts(path)
	if err != nil {
		t.Fatal(err)
	}
	if !store.Verify("test-user", "fixture-password") || store.Verify("test-user", "incorrect") || store.Verify("empty-hash", "fixture-password") {
		t.Fatal("legacy password verification failed")
	}
	store.path = filepath.Join(path, "invalid", "accounts.json")
	if err := store.Register("new-user", "fixture-password", "", "", true); err == nil || store.Has("new-user") {
		t.Fatal("failed persistence must not leave a registered account")
	}
}

func TestDeterministicDeviceSortAndJPEGDimensionMemo(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 1280, 800))
	img.Set(0, 0, color.RGBA{R: 20, G: 40, B: 80, A: 255})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 70}); err != nil {
		t.Fatal(err)
	}

	cTab := &WSConn{ctlQ: make(chan []byte, 2)}
	now := time.Now()
	h := &Hub{
		devices: map[string]*Device{
			devKey("u", "PHONE-M1"): {
				ID: "PHONE-M1", Owner: "u", Name: "Phone M1", Width: 1080, Height: 2248,
				seen: now,
			},
			devKey("u", "TAB-PRO-11"): {
				ID: "TAB-PRO-11", Owner: "u", Name: "Tablet 11", Width: 0, Height: 0,
				conn: cTab, seen: now,
			},
			devKey("u", "pc-DESK-01"): {
				ID: "pc-DESK-01", Owner: "u", Name: "Workstation 01", Width: 1920, Height: 1080,
				seen: now,
			},
		},
	}

	// setSnap must populate missing Width/Height from JPEG header and persist memo.
	tabKey := devKey("u", "TAB-PRO-11")
	h.setSnap(tabKey, cTab, buf.Bytes())
	if d := h.devices[tabKey]; d.Width != 1280 || d.Height != 800 {
		t.Fatalf("expected JPEG dimensions 1280x800, got %dx%d", d.Width, d.Height)
	}

	// Repeated list() calls must return identical order: PC -> landscape tablet -> portrait phone.
	for i := 0; i < 20; i++ {
		got := h.list("u")
		if len(got) != 3 ||
			got[0]["id"] != "pc-DESK-01" ||
			got[1]["id"] != "TAB-PRO-11" ||
			got[2]["id"] != "PHONE-M1" {
			t.Fatalf("iter %d: non-deterministic order: %+v", i, got)
		}
	}

	// Transient disconnect must keep memo snapshot available.
	h.mu.Lock()
	h.saveMemoLocked(tabKey, h.devices[tabKey])
	delete(h.devices, tabKey)
	h.mu.Unlock()
	if snap, _ := h.snapshotFresh(context.Background(), tabKey, 50*time.Millisecond); !bytes.Equal(snap, buf.Bytes()) {
		t.Fatal("expected memo snapshot fallback during transient disconnect")
	}

	// Portrait 16:10 tablet (800x1280) must sort ahead of portrait 20:9 phone (574x1280) even if phone name is earlier alphabetically,
	// and legacy chunked (!accessUnits) keyframe without full GOP must return cached d.snap instead of empty nil.
	h.mu.Lock()
	h.devices[tabKey] = &Device{
		ID: "TAB-PRO-11", Owner: "u", Name: "Tablet 11", Width: 800, Height: 1280,
		seen: now, snap: buf.Bytes(), snapAt: now.Add(-30 * time.Second),
		accessUnits: false, keyframe: []byte{0, 0, 0, 1, 0x65, 0x88}, lastKey: now,
	}
	h.devices[devKey("u", "01-PHONE-NEW")] = &Device{
		ID: "01-PHONE-NEW", Owner: "u", Name: "01 Phone New", Width: 574, Height: 1280,
		seen: now,
	}
	h.mu.Unlock()
	gotPort := h.list("u")
	if len(gotPort) != 4 || gotPort[1]["id"] != "TAB-PRO-11" {
		t.Fatalf("portrait 16:10 tablet should sort right after PC and ahead of phones: %+v", gotPort)
	}
	if snap, _ := h.snapshot(tabKey); !bytes.Equal(snap, buf.Bytes()) {
		t.Fatal("snapshot() must fall back to cached JPEG when legacy root stream lacks a complete GOP")
	}

	// While a viewer is actively watching live video, background list polling (snapshotFresh / r=1)
	// must NOT send {"t":"cmd","c":"snapshot"} (screencap -p) to interrupt the device's GPU compositor.
	viewerConn := &WSConn{ctlQ: make(chan []byte, 2), done: make(chan struct{})}
	liveDevConn := &WSConn{ctlQ: make(chan []byte, 4), done: make(chan struct{})}
	h.mu.Lock()
	h.controls = map[*WSConn]*controlState{viewerConn: {owner: "u", device: tabKey}}
	h.devices[tabKey].conn = liveDevConn
	h.devices[tabKey].Caps = []string{"h264", "touch", "snapshot", "root"}
	h.devices[tabKey].lastAt = time.Now()
	h.mu.Unlock()
	snapDuringPlay, _ := h.snapshotFresh(context.Background(), tabKey, 200*time.Millisecond)
	if len(liveDevConn.ctlQ) != 0 {
		t.Fatalf("active live stream must never be interrupted by screencap command, got %d queued cmds", len(liveDevConn.ctlQ))
	}
	if !bytes.Equal(snapDuringPlay, buf.Bytes()) {
		t.Fatal("snapshotFresh during active streaming must still serve fallback/decoded JPEG")
	}
}
