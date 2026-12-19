package native

import (
	"regexp"
	"strconv"
)

var windowLabel = regexp.MustCompile(`^window:(\d+):`)

// MatchWindow identifies the window chosen in the system share picker.
// Chromium labels window captures "window:<id>:<n>" on some versions, where
// id is the native handle; otherwise the window is matched by its frame size
// (±4 px). exact is true when the choice is unambiguous; candidates lists the
// windows to offer the user when it is not (all windows if none match).
func MatchWindow(windows []WindowInfo, label string, width, height int) (chosen WindowInfo, exact bool, candidates []WindowInfo) {
	if m := windowLabel.FindStringSubmatch(label); m != nil {
		if id, err := strconv.ParseUint(m[1], 10, 64); err == nil {
			for _, w := range windows {
				if w.Handle == id {
					return w, true, []WindowInfo{w}
				}
			}
		}
	}
	for _, w := range windows {
		if abs(w.Rect.Width-width) <= 4 && abs(w.Rect.Height-height) <= 4 {
			candidates = append(candidates, w)
		}
	}
	if len(candidates) == 1 {
		return candidates[0], true, candidates
	}
	if len(candidates) == 0 {
		return WindowInfo{}, false, windows
	}
	return candidates[0], false, candidates
}
