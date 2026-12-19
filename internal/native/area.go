package native

import (
	"fmt"
	"sync"
)

// Rect is an area of the desktop in physical pixels (virtual-screen
// coordinates; monitors left of or above the primary have negative origins).
type Rect struct {
	Left   int `json:"left"`
	Top    int `json:"top"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Monitor describes one attached display.
type Monitor struct {
	Name    string `json:"name"`
	Rect    Rect   `json:"rect"`
	Primary bool   `json:"primary"`
}

func (m Monitor) String() string {
	name := m.Name
	if name == "" {
		name = "显示器"
	}
	primary := ""
	if m.Primary {
		primary = "，主屏"
	}
	return fmt.Sprintf("%s %d×%d @ (%d,%d)%s", name, m.Rect.Width, m.Rect.Height, m.Rect.Left, m.Rect.Top, primary)
}

func (r Rect) empty() bool { return r.Width <= 0 || r.Height <= 0 }

func (r Rect) intersect(o Rect) Rect {
	left, top := max(r.Left, o.Left), max(r.Top, o.Top)
	right, bottom := min(r.Left+r.Width, o.Left+o.Width), min(r.Top+r.Height, o.Top+o.Height)
	if right <= left || bottom <= top {
		return Rect{}
	}
	return Rect{Left: left, Top: top, Width: right - left, Height: bottom - top}
}

var pointerArea struct {
	sync.Mutex
	rect Rect
}

// SetPointerArea limits pointer input to one area (the shared monitor), so
// normalized coordinates from the viewer land on the screen they are seeing.
// An empty rect restores the whole desktop.
func SetPointerArea(r Rect) {
	pointerArea.Lock()
	defer pointerArea.Unlock()
	if r.empty() {
		r = Rect{}
	}
	pointerArea.rect = r
}

// PointerArea returns the current pointer area and whether one is set.
func PointerArea() (Rect, bool) {
	pointerArea.Lock()
	defer pointerArea.Unlock()
	return pointerArea.rect, !pointerArea.rect.empty()
}

// MapPointer maps normalized coordinates (0–1) into the shared window (window
// mode), else the pointer area, else full (also when the area lies outside it). The result is clamped to
// the chosen rectangle.
func MapPointer(nx, ny float64, full Rect) (int, int) {
	if r, ok, windowMode := targetArea(); windowMode {
		// Single-window mode: map 1:1 to the captured window frame, then
		// clamp to the visible desktop intersection so clicks never escape.
		if !ok || r.empty() {
			return 0, 0
		}
		x := r.Left + int(nx*float64(r.Width-1)+0.5)
		y := r.Top + int(ny*float64(r.Height-1)+0.5)
		bounds := r
		if !full.empty() {
			clipped := r.intersect(full)
			if clipped.empty() {
				return 0, 0
			}
			bounds = clipped
		}
		x = min(max(x, bounds.Left), bounds.Left+bounds.Width-1)
		y = min(max(y, bounds.Top), bounds.Top+bounds.Height-1)
		return x, y
	}
	target := full
	if area, ok := PointerArea(); ok {
		if full.empty() {
			target = area
		} else if clipped := area.intersect(full); !clipped.empty() {
			target = clipped
		}
	}
	if target.empty() {
		return 0, 0
	}
	x := target.Left + int(nx*float64(target.Width-1)+0.5)
	y := target.Top + int(ny*float64(target.Height-1)+0.5)
	x = min(max(x, target.Left), target.Left+target.Width-1)
	y = min(max(y, target.Top), target.Top+target.Height-1)
	return x, y
}

// MatchMonitor picks the monitor whose resolution equals the captured screen
// (±2 px for encoder rounding). With several candidates the primary wins,
// otherwise the first; unique reports whether the choice was unambiguous.
func MatchMonitor(monitors []Monitor, width, height int) (chosen Monitor, found, unique bool) {
	var candidates []Monitor
	for _, m := range monitors {
		if abs(m.Rect.Width-width) <= 2 && abs(m.Rect.Height-height) <= 2 {
			candidates = append(candidates, m)
		}
	}
	switch len(candidates) {
	case 0:
		return Monitor{}, false, false
	case 1:
		return candidates[0], true, true
	}
	for _, m := range candidates {
		if m.Primary {
			return m, true, false
		}
	}
	return candidates[0], true, false
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
