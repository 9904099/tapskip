package native

import "testing"

func TestScaleCaptureSize(t *testing.T) {
	if w, h := ScaleCaptureSize(1281, 719, 1920); w != 1280 || h != 718 {
		t.Fatalf("must round odd dimensions down to even: %dx%d", w, h)
	}
	if w, h := ScaleCaptureSize(3840, 2160, 1920); w != 1920 || h != 1080 {
		t.Fatalf("4k->1080p: %dx%d", w, h)
	}
	if w, h := ScaleCaptureSize(900, 1800, 1280); w != 640 || h != 1280 {
		t.Fatalf("portrait cap: %dx%d", w, h)
	}
}

func TestWindowCropOffset(t *testing.T) {
	// Typical Windows 10/11 overlapped window with 7px left/right/bottom DWM shadow.
	winR := Rect{Left: 93, Top: 100, Width: 1294, Height: 807}
	frameR := Rect{Left: 100, Top: 100, Width: 1280, Height: 800}
	x, y, w, h := WindowCropOffset(winR, frameR)
	if x != 7 || y != 0 || w != 1280 || h != 800 {
		t.Fatalf("dwm shadow crop: %d,%d %dx%d", x, y, w, h)
	}

	// Maximized window (-8px border on all sides).
	maxWin := Rect{Left: -8, Top: -8, Width: 1936, Height: 1056}
	maxFrame := Rect{Left: 0, Top: 0, Width: 1920, Height: 1040}
	x, y, w, h = WindowCropOffset(maxWin, maxFrame)
	if x != 8 || y != 8 || w != 1920 || h != 1040 {
		t.Fatalf("maximized crop: %d,%d %dx%d", x, y, w, h)
	}
}

func TestForceOpaqueBGRAAndCheckNonBlank(t *testing.T) {
	blank := make([]byte, 12) // 3 pixels (odd count: tests 8-byte + 4-byte tail)
	if ForceOpaqueBGRAAndCheckNonBlank(blank) {
		t.Fatal("all-zero RGB must report blank")
	}
	for i := 3; i < len(blank); i += 4 {
		if blank[i] != 0xff {
			t.Fatalf("alpha byte %d not forced to 0xff: %#x", i, blank[i])
		}
	}

	pix := []byte{
		0, 0, 0, 0,
		0, 0, 0, 0,
		30, 80, 220, 0, // trailing 3rd pixel has RGB != 0, alpha == 0
	}
	if !ForceOpaqueBGRAAndCheckNonBlank(pix) {
		t.Fatal("non-zero RGB in tail pixel must report non-blank")
	}
	if pix[3] != 0xff || pix[7] != 0xff || pix[11] != 0xff {
		t.Fatalf("alpha bytes not set: %v", pix)
	}
	if pix[8] != 30 || pix[9] != 80 || pix[10] != 220 {
		t.Fatalf("BGR channels altered: %v", pix[8:12])
	}
}
