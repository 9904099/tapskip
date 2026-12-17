//go:build linux

package native

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLinuxX11InputAndRelease(t *testing.T) {
	if os.Getenv("DISPLAY") == "" {
		t.Skip("X11 display required")
	}
	if _, err := exec.LookPath("xev"); err != nil {
		t.Skip("xev missing")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "xev.log")
	f, err := os.Create(log)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("xev", "-geometry", "300x120+20+20")
	cmd.Stdout = f
	cmd.Stderr = f
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	time.Sleep(800 * time.Millisecond)
	wid, err := exec.Command("xdotool", "search", "--name", "Event Tester").Output()
	if err != nil {
		t.Fatal("find fixture window: ", err)
	}
	window := strings.Fields(string(wid))[0]
	if err := exec.Command("xdotool", "windowfocus", "--sync", window).Run(); err != nil {
		t.Fatal(err)
	}
	ev := func(m map[string]any) {
		if err := Apply(m); err != nil {
			t.Fatal(err)
		}
	}
	ev(map[string]any{"action": "key", "phase": "down", "key": "a", "down": true})
	ev(map[string]any{"action": "key", "phase": "up", "key": "a", "down": false})
	// The test window is at +20+20 inside a 640x360 fixture display.
	ev(map[string]any{"action": "pointer", "phase": "down", "x": 0.25, "y": 0.25, "button": 0})
	ev(map[string]any{"action": "pointer", "phase": "up", "x": 0.25, "y": 0.25, "button": 0})
	if err := Apply(map[string]any{"action": "wheel", "deltaX": 0, "deltaY": -80}); err != nil {
		t.Fatal(err)
	}
	if err := Apply(map[string]any{"action": "wheel", "deltaX": -80, "deltaY": 0}); err != nil {
		t.Fatal(err)
	}
	ev(map[string]any{"action": "key", "phase": "down", "key": "shift", "down": true})
	if err := Release(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	for _, want := range []string{"KeyPress", "KeyRelease", "ButtonPress", "ButtonRelease", "button 5", "button 7"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %s in xev log", want)
		}
	}
}
