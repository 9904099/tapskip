package native

import (
	"errors"
	"strings"
	"sync"
)

// WindowTarget restricts remote input to one application window. The
// platform implementation (target_windows.go) wraps a native window handle.
type WindowTarget interface {
	// Rect is the window frame in physical virtual-screen pixels; false when
	// the window is minimized, hidden or gone.
	Rect() (Rect, bool)
	// Foreground reports whether the window (or a window of the same
	// process, e.g. its dialogs) has keyboard focus.
	Foreground() bool
	// Focus restores and activates the window; it reports Foreground after.
	Focus() bool
}

// WindowInfo describes a top-level window offered for sharing.
type WindowInfo struct {
	Handle    uint64 `json:"handle"`
	Title     string `json:"title"`
	Process   string `json:"process"`
	Rect      Rect   `json:"rect"`
	Minimized bool   `json:"minimized,omitempty"`
}

var (
	// ErrWindowClosed: the shared window handle is no longer valid.
	ErrWindowClosed = errors.New("共享的窗口已关闭")
	// ErrTargetUnavailable: the shared window is minimized or closed.
	ErrTargetUnavailable = errors.New("共享的窗口已最小化或关闭，输入已暂停")
	// ErrTargetNotFocused: the shared window lost focus and could not be activated.
	ErrTargetNotFocused = errors.New("共享的窗口不在前台，输入已丢弃")
	// ErrBlockedInWindowMode: a key that would leave the shared application.
	ErrBlockedInWindowMode = errors.New("单窗口模式下不允许切换程序的按键")
)

var windowTarget struct {
	sync.Mutex
	target    WindowTarget
	modifiers map[string]bool
}

// SetWindowTarget limits input to one window; nil returns to screen mode.
func SetWindowTarget(t WindowTarget) {
	windowTarget.Lock()
	defer windowTarget.Unlock()
	windowTarget.target = t
	windowTarget.modifiers = map[string]bool{}
}

func currentTarget() WindowTarget {
	windowTarget.Lock()
	defer windowTarget.Unlock()
	return windowTarget.target
}

// escapeKeys leave the shared application (Start menu, task switching).
var escapeKeys = map[string]bool{"win": true, "meta": true, "os": true, "super": true, "lwin": true, "rwin": true}

func normalizedKey(k string) string { return strings.ToLower(strings.TrimSpace(k)) }

// guard decides whether e may reach the system while a window target is set.
// It also activates the window before input that needs focus.
func guard(e Event) error {
	t := currentTarget()
	if t == nil {
		return nil
	}
	switch e.Action {
	case "pointer":
		if e.Phase == "up" || e.Phase == "cancel" {
			return nil // releases always pass so no button stays held
		}
		if e.Phase == "down" {
			_, vis := t.Rect()
			if (!vis || !t.Foreground()) && !t.Focus() {
				if !vis {
					return ErrTargetUnavailable
				}
				return ErrTargetNotFocused
			}
		}
		if _, ok := t.Rect(); !ok {
			return ErrTargetUnavailable
		}
	case "wheel":
		if _, ok := t.Rect(); !ok {
			return ErrTargetUnavailable
		}
	case "key", "text":
		if e.Action == "key" {
			key := normalizedKey(e.Key)
			down := e.Down != nil && *e.Down
			windowTarget.Lock()
			if key == "alt" || key == "control" || key == "ctrl" {
				windowTarget.modifiers[key] = down
			}
			alt := windowTarget.modifiers["alt"]
			ctrl := windowTarget.modifiers["control"] || windowTarget.modifiers["ctrl"]
			windowTarget.Unlock()
			if down && (escapeKeys[key] || (key == "tab" && alt) || (key == "escape" && (alt || ctrl))) {
				return ErrBlockedInWindowMode
			}
			if !down {
				return nil // releases always pass so nothing stays held
			}
		}
		_, vis := t.Rect()
		if (!vis || !t.Foreground()) && !t.Focus() {
			if !vis {
				return ErrTargetUnavailable
			}
			return ErrTargetNotFocused
		}
		if _, ok := t.Rect(); !ok {
			return ErrTargetUnavailable
		}
	}
	return nil
}

// targetArea returns the live window frame when a window target is set.
func targetArea() (Rect, bool, bool) {
	t := currentTarget()
	if t == nil {
		return Rect{}, false, false
	}
	r, ok := t.Rect()
	return r, ok, true
}
