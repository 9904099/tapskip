package native

import (
	"errors"
	"testing"
)

type fakeWindow struct {
	rect                              Rect
	visible, front                    bool
	focusWorks, restoreWorks, focused bool
}

func (w *fakeWindow) Rect() (Rect, bool) { return w.rect, w.visible }
func (w *fakeWindow) Foreground() bool   { return w.front }
func (w *fakeWindow) Focus() bool {
	w.focused = true
	if w.restoreWorks {
		w.visible = true
	}
	if w.focusWorks {
		w.front = true
	}
	return w.front
}

func boolp(b bool) *bool { return &b }

func TestWindowModeGuardsInput(t *testing.T) {
	var applied []Event
	oldHook := Hook
	Hook = func(e Event) error { applied = append(applied, e); return nil }
	t.Cleanup(func() { Hook = oldHook; SetWindowTarget(nil) })

	w := &fakeWindow{rect: Rect{Left: 100, Top: 50, Width: 800, Height: 600}, visible: true, focusWorks: true}
	SetWindowTarget(w)
	full := Rect{Width: 1920, Height: 1080}

	// Pointer maps into the window and activates it on press.
	if x, y := MapPointer(0, 0, full); x != 100 || y != 50 {
		t.Fatalf("window origin: %d,%d", x, y)
	}
	if x, y := MapPointer(1, 1, full); x != 899 || y != 649 {
		t.Fatalf("window corner: %d,%d", x, y)
	}
	if err := Apply(map[string]any{"action": "pointer", "phase": "down", "x": 0.5, "y": 0.5}); err != nil || !w.focused {
		t.Fatalf("press must focus the window: %v", err)
	}
	// The window moves: mapping follows it.
	w.rect.Left = 1000
	if x, _ := MapPointer(0, 0, full); x != 1000 {
		t.Fatalf("mapping must follow the window: %d", x)
	}

	// Task switching and Start menu are blocked; their releases still pass.
	if err := Apply(map[string]any{"action": "key", "phase": "down", "key": "win", "down": true}); !errors.Is(err, ErrBlockedInWindowMode) {
		t.Fatalf("win key: %v", err)
	}
	_ = Apply(map[string]any{"action": "key", "phase": "down", "key": "alt", "down": true})
	if err := Apply(map[string]any{"action": "key", "phase": "down", "key": "tab", "down": true}); !errors.Is(err, ErrBlockedInWindowMode) {
		t.Fatalf("alt+tab: %v", err)
	}
	if err := Apply(map[string]any{"action": "key", "phase": "up", "key": "alt", "down": false}); err != nil {
		t.Fatalf("alt release: %v", err)
	}
	if err := Apply(map[string]any{"action": "key", "phase": "down", "key": "tab", "down": true}); err != nil {
		t.Fatalf("plain tab: %v", err)
	}

	// Keys need the window in front; if it cannot be activated they are dropped.
	w.front, w.focusWorks = false, false
	if err := Apply(map[string]any{"action": "text", "text": "x"}); !errors.Is(err, ErrTargetNotFocused) {
		t.Fatalf("text to background window: %v", err)
	}
	if err := Apply(map[string]any{"action": "key", "phase": "up", "key": "tab", "down": false}); err != nil {
		t.Fatalf("key release must pass: %v", err)
	}

	// Minimized: move and wheel stay paused, release still passes, while an
	// explicit press restores and focuses the window when allowed.
	w.visible = false
	if err := Apply(map[string]any{"action": "pointer", "phase": "move", "x": 0.1, "y": 0.1}); !errors.Is(err, ErrTargetUnavailable) {
		t.Fatalf("pointer to minimized window: %v", err)
	}
	if err := Apply(map[string]any{"action": "wheel", "deltaY": 10.0}); !errors.Is(err, ErrTargetUnavailable) {
		t.Fatalf("wheel to minimized window: %v", err)
	}
	if err := Apply(map[string]any{"action": "pointer", "phase": "down", "x": 0.1, "y": 0.1}); !errors.Is(err, ErrTargetUnavailable) {
		t.Fatalf("press to closed/unrestorable window: %v", err)
	}
	if err := Apply(map[string]any{"action": "pointer", "phase": "up", "x": 0.1, "y": 0.1}); err != nil {
		t.Fatalf("pointer release must pass: %v", err)
	}
	w.restoreWorks, w.focusWorks = true, true
	if err := Apply(map[string]any{"action": "pointer", "phase": "down", "x": 0.25, "y": 0.25}); err != nil || !w.visible || !w.front {
		t.Fatalf("press must restore minimized window: err=%v visible=%v front=%v", err, w.visible, w.front)
	}

	// Partially offscreen window: visible area maps 1:1 to window pixels while
	// clicks on the offscreen half clamp to the visible desktop edge.
	w.rect = Rect{Left: 1520, Top: 100, Width: 800, Height: 600}
	if x, y := MapPointer(0.25, 0.5, full); x != 1520+200 || y != 100+300 {
		t.Fatalf("partially offscreen visible point: %d,%d", x, y)
	}
	if x, _ := MapPointer(0.95, 0.5, full); x != 1919 {
		t.Fatalf("partially offscreen clamp: %d", x)
	}

	// Screen mode again: everything passes.
	SetWindowTarget(nil)
	if err := Apply(map[string]any{"action": "key", "phase": "down", "key": "win", "down": true}); err != nil {
		t.Fatalf("screen mode win key: %v", err)
	}
	if len(applied) == 0 {
		t.Fatal("hook never called")
	}
}

func TestMatchWindow(t *testing.T) {
	windows := []WindowInfo{
		{Handle: 0x1001, Title: "文档 - Word", Process: "WINWORD.EXE", Rect: Rect{Width: 1280, Height: 800}},
		{Handle: 0x2002, Title: "计算器", Process: "CalculatorApp.exe", Rect: Rect{Width: 320, Height: 500}},
		{Handle: 0x3003, Title: "记事本", Process: "notepad.exe", Rect: Rect{Width: 1280, Height: 800}},
	}
	if w, exact, _ := MatchWindow(windows, "window:8194:0", 1, 1); !exact || w.Handle != 0x2002 {
		t.Fatalf("label handle: %+v %v", w, exact)
	}
	if w, exact, _ := MatchWindow(windows, "", 322, 497); !exact || w.Title != "计算器" {
		t.Fatalf("unique size: %+v %v", w, exact)
	}
	if _, exact, c := MatchWindow(windows, "Window", 1280, 800); exact || len(c) != 2 {
		t.Fatalf("ambiguous size must list both: %v %d", exact, len(c))
	}
	if _, exact, c := MatchWindow(windows, "", 999, 999); exact || len(c) != 3 {
		t.Fatalf("no match must offer all windows: %v %d", exact, len(c))
	}
	if _, exact, _ := MatchWindow(windows, "window:77:0", 999, 999); exact {
		t.Fatal("unknown handle must not match")
	}
}
