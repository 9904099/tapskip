package native

import "testing"

func TestWindowsNamedKeyCodesAndExtendedFlags(t *testing.T) {
	cases := []struct {
		key      string
		vk       int
		extended bool
	}{
		{"enter", 13, false},
		{"space", 32, false},
		{"tab", 9, false},
		{"backspace", 8, false},
		{"control", 17, false},
		{"shift", 16, false},
		{"alt", 18, false},
		{"arrowleft", 37, true},
		{"ArrowRight", 39, true},
		{"up", 38, true},
		{"down", 40, true},
		{"delete", 46, true},
		{"home", 36, true},
		{"end", 35, true},
		{"pageup", 33, true},
		{"pagedown", 34, true},
		{"meta", 91, true},
		{"key_home", 36, true},
		{"capslock", 20, false},
		{"printscreen", 44, true},
		{"contextmenu", 93, true},
		{"f1", 112, false},
		{"F12", 123, false},
	}
	for _, c := range cases {
		vk, ext, ok := windowsNamedVirtualKey(c.key)
		if !ok || vk != c.vk || ext != c.extended {
			t.Errorf("%q: got vk=%d ext=%v ok=%v; want vk=%d ext=%v", c.key, vk, ext, ok, c.vk, c.extended)
			continue
		}
		if flags := windowsKeyEventFlags(ext, false); (flags&1 != 0) != ext || flags&2 != 0 {
			t.Errorf("%q down flags=%#x", c.key, flags)
		}
		if flags := windowsKeyEventFlags(ext, true); (flags&1 != 0) != ext || flags&2 == 0 {
			t.Errorf("%q up flags=%#x", c.key, flags)
		}
		if windowsExtendedKey(c.key) != c.extended {
			t.Errorf("%q extended helper mismatch", c.key)
		}
	}
	if _, _, ok := windowsNamedVirtualKey("not-a-key"); ok {
		t.Fatal("unknown named key accepted")
	}
	if vk, ok := keyVk('a'); !ok || vk != 65 {
		t.Fatalf("ascii a: %d %v", vk, ok)
	}
	if vk, ok := keyVk('Z'); !ok || vk != 90 {
		t.Fatalf("ascii Z: %d %v", vk, ok)
	}
	if vk, ok := keyVk('7'); !ok || vk != 55 {
		t.Fatalf("ascii 7: %d %v", vk, ok)
	}
}

func keyVk(r rune) (int, bool) {
	if vk, ok := windowsAsciiVirtualKey(r); ok {
		return vk, true
	}
	raw, _, _ := windowsNamedVirtualKey(string(r))
	return raw, raw != 0
}

func TestWindowsScanFailureIsNotVK255(t *testing.T) {
	if _, ok := windowsScanVirtualKey(0xffff); ok {
		t.Fatal("VkKeyScanW -1 sentinel treated as a key")
	}
	if vk, ok := windowsScanVirtualKey(0x2031); !ok || vk != 0x31 {
		t.Fatalf("shifted scan result: %d %v", vk, ok)
	}
	if got := windowsHorizontalWheelData(-100); got != 120 {
		t.Fatalf("right wheel amount: %d", got)
	}
	if got := windowsHorizontalWheelData(100); got != -120 {
		t.Fatalf("left wheel amount: %d", got)
	}
	if got := windowsHorizontalWheelData(-20000); got != 12000 {
		t.Fatalf("wheel clamp: %d", got)
	}
	if _, ok := windowsScanVirtualKey(0x0100); ok {
		t.Fatal("zero virtual key accepted")
	}
	if windowsMouseButtonFlags(0, false) != 0x02 || windowsMouseButtonFlags(0, true) != 0x04 ||
		windowsMouseButtonFlags(1, false) != 0x20 || windowsMouseButtonFlags(1, true) != 0x40 ||
		windowsMouseButtonFlags(2, false) != 0x08 || windowsMouseButtonFlags(2, true) != 0x10 ||
		windowsMouseButtonFlags(9, false) != 0 {
		t.Fatal("mouse button flags must match W3C button numbering (0=left, 1=middle, 2=right)")
	}
}
