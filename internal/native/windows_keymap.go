package native

import (
	"strings"
)

// windowsNamedVirtualKey maps the named keys produced by the browser
// workbench to Win32 virtual-key codes. extended marks keys that must carry
// KEYEVENTF_EXTENDEDKEY so apps do not interpret them as numpad keys.
func windowsNamedVirtualKey(key string) (vk int, extended bool, ok bool) {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "tab":
		return 9, false, true
	case "enter":
		return 13, false, true
	case "escape", "esc":
		return 27, false, true
	case "space", " ":
		return 32, false, true
	case "backspace":
		return 8, false, true
	case "insert":
		return 45, true, true
	case "delete":
		return 46, true, true
	case "arrowleft", "left":
		return 37, true, true
	case "arrowup", "up":
		return 38, true, true
	case "arrowright", "right":
		return 39, true, true
	case "arrowdown", "down":
		return 40, true, true
	case "control", "ctrl":
		return 17, false, true
	case "shift":
		return 16, false, true
	case "alt":
		return 18, false, true
	case "meta", "win", "super", "os":
		return 91, true, true
	case "home", "key_home":
		return 36, true, true
	case "end":
		return 35, true, true
	case "pageup":
		return 33, true, true
	case "pagedown":
		return 34, true, true
	case "capslock":
		return 20, false, true
	case "printscreen", "prtsc":
		return 44, true, true
	case "contextmenu", "apps":
		return 93, true, true
	case "f1":
		return 112, false, true
	case "f2":
		return 113, false, true
	case "f3":
		return 114, false, true
	case "f4":
		return 115, false, true
	case "f5":
		return 116, false, true
	case "f6":
		return 117, false, true
	case "f7":
		return 118, false, true
	case "f8":
		return 119, false, true
	case "f9":
		return 120, false, true
	case "f10":
		return 121, false, true
	case "f11":
		return 122, false, true
	case "f12":
		return 123, false, true
	}
	return 0, false, false
}

// windowsAsciiVirtualKey returns a virtual-key for a single ASCII letter or
// digit, independent of keyboard layout. Non-ASCII single runes must go through
// VkKeyScanW on the Windows host.
func windowsAsciiVirtualKey(r rune) (int, bool) {
	switch {
	case r >= 'a' && r <= 'z':
		return int(r - 'a' + 'A'), true
	case r >= 'A' && r <= 'Z':
		return int(r), true
	case r >= '0' && r <= '9':
		return int(r), true
	}
	return 0, false
}

// windowsScanVirtualKey decodes VkKeyScanW's SHORT result. -1 means the
// current keyboard layout cannot produce the character; its low byte must not
// be mistaken for VK 255.
func windowsScanVirtualKey(raw uint16) (int, bool) {
	if raw == 0xffff {
		return 0, false
	}
	vk := raw & 0xff
	if vk == 0 {
		return 0, false
	}
	return int(vk), true
}

// windowsKeyEventFlags returns keybd_event flags for a key state. Extended
// keys require KEYEVENTF_EXTENDEDKEY (1); release adds KEYEVENTF_KEYUP (2).
func windowsKeyEventFlags(extended, release bool) uint32 {
	var flags uint32
	if extended {
		flags |= 1
	}
	if release {
		flags |= 2
	}
	return flags
}

func windowsExtendedKey(key string) bool {
	_, extended, _ := windowsNamedVirtualKey(key)
	return extended
}

// windowsMouseButtonFlags maps W3C MouseEvent.button (0=left, 1=middle, 2=right)
// to Win32 MOUSEEVENTF_*DOWN / *UP flags.
func windowsMouseButtonFlags(button int, release bool) uintptr {
	var down uintptr
	switch button {
	case 0:
		down = 0x0002 // MOUSEEVENTF_LEFTDOWN
	case 1:
		down = 0x0020 // MOUSEEVENTF_MIDDLEDOWN
	case 2:
		down = 0x0008 // MOUSEEVENTF_RIGHTDOWN
	default:
		return 0
	}
	if release {
		return down << 1
	}
	return down
}

// windowsHorizontalWheelData converts the workbench's wheel delta into the
// MOUSEEVENTF_HWHEEL amount. The workbench negates browser deltas (negative
// means right); Windows uses the opposite sign (positive means right).
func windowsHorizontalWheelData(deltaX float64) int {
	dx := int(-deltaX * 120 / 100)
	if dx > 12000 {
		dx = 12000
	}
	if dx < -12000 {
		dx = -12000
	}
	return dx
}
