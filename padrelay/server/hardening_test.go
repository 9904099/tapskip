package main

import (
	"bytes"
	"context"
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
