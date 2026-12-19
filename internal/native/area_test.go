package native

import "testing"

func TestMapPointerWithAndWithoutArea(t *testing.T) {
	t.Cleanup(func() { SetPointerArea(Rect{}) })
	// Virtual desktop: secondary 1920×1080 on the left (negative x), primary 2560×1440.
	full := Rect{Left: -1920, Top: 0, Width: 4480, Height: 1440}
	SetPointerArea(Rect{})
	if x, y := MapPointer(0, 0, full); x != -1920 || y != 0 {
		t.Fatalf("whole desktop origin: %d,%d", x, y)
	}
	if x, y := MapPointer(1, 1, full); x != 2559 || y != 1439 {
		t.Fatalf("whole desktop corner: %d,%d", x, y)
	}

	SetPointerArea(Rect{Left: 0, Top: 0, Width: 2560, Height: 1440})
	if x, y := MapPointer(0.5, 0.5, full); x != 1280 || y != 720 {
		t.Fatalf("primary centre: %d,%d", x, y)
	}
	SetPointerArea(Rect{Left: -1920, Top: 0, Width: 1920, Height: 1080})
	if x, y := MapPointer(0, 0, full); x != -1920 || y != 0 {
		t.Fatalf("secondary origin: %d,%d", x, y)
	}
	if x, y := MapPointer(1, 1, full); x != -1 || y != 1079 {
		t.Fatalf("secondary corner: %d,%d", x, y)
	}
	// An area outside the desktop (monitor unplugged) falls back to the desktop.
	SetPointerArea(Rect{Left: 9000, Top: 0, Width: 100, Height: 100})
	if x, _ := MapPointer(0, 0, full); x != -1920 {
		t.Fatalf("stale area must fall back: %d", x)
	}
	if r, ok := PointerArea(); !ok || r.Left != 9000 {
		t.Fatalf("area getter: %+v %v", r, ok)
	}
	SetPointerArea(Rect{Width: -1})
	if _, ok := PointerArea(); ok {
		t.Fatal("empty rect must clear the area")
	}
}

func TestMatchMonitor(t *testing.T) {
	monitors := []Monitor{
		{Name: `\\.\DISPLAY1`, Rect: Rect{Width: 2560, Height: 1440}, Primary: true},
		{Name: `\\.\DISPLAY2`, Rect: Rect{Left: -1920, Width: 1920, Height: 1080}},
		{Name: `\\.\DISPLAY3`, Rect: Rect{Left: 2560, Width: 1920, Height: 1080}},
	}
	if m, found, unique := MatchMonitor(monitors, 2560, 1440); !found || !unique || m.Name != `\\.\DISPLAY1` {
		t.Fatalf("unique match: %+v %v %v", m, found, unique)
	}
	if m, found, unique := MatchMonitor(monitors, 1920, 1080); !found || unique || m.Name != `\\.\DISPLAY2` {
		t.Fatalf("ambiguous match must pick the first non-primary candidate: %+v %v %v", m, found, unique)
	}
	if _, found, _ := MatchMonitor(monitors, 1280, 720); found {
		t.Fatal("no match expected")
	}
	if m, found, _ := MatchMonitor(monitors, 2558, 1440); !found || m.Name != `\\.\DISPLAY1` {
		t.Fatal("±2 px tolerance")
	}
	twins := []Monitor{{Name: "A", Rect: Rect{Width: 1920, Height: 1080}}, {Name: "B", Rect: Rect{Width: 1920, Height: 1080}, Primary: true}}
	if m, _, unique := MatchMonitor(twins, 1920, 1080); m.Name != "B" || unique {
		t.Fatalf("primary wins among twins: %+v", m)
	}
	if s := monitors[0].String(); s != `\\.\DISPLAY1 2560×1440 @ (0,0)，主屏` {
		t.Fatalf("label: %q", s)
	}
}
