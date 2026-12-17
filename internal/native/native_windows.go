//go:build windows

package native

import (
	"strings"
	"sync"
	"syscall"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"
)

var user32 = syscall.NewLazyDLL("user32.dll")
var procSetCursorPos = user32.NewProc("SetCursorPos")
var procGetSystemMetrics = user32.NewProc("GetSystemMetrics")
var procMouseEvent = user32.NewProc("mouse_event")
var procKeybdEvent = user32.NewProc("keybd_event")
var procVkKeyScanW = user32.NewProc("VkKeyScanW")
var procSendInput = user32.NewProc("SendInput")

var windowsInput struct {
	sync.Mutex
	buttons map[int]bool
	keys    map[string]bool
}

func apply(e Event) error {
	windowsInput.Lock()
	defer windowsInput.Unlock()
	if windowsInput.buttons == nil {
		windowsInput.buttons = make(map[int]bool)
		windowsInput.keys = make(map[string]bool)
	}
	switch e.Action {
	case "pointer":
		left := getSystemMetrics(76)
		top := getSystemMetrics(77)
		width := getSystemMetrics(78)
		height := getSystemMetrics(79)
		if width <= 0 || height <= 0 {
			width, height = getSystemMetrics(0), getSystemMetrics(1)
			left, top = 0, 0
		}
		x, y := int(e.X*float64(width)), int(e.Y*float64(height))
		if x < 0 {
			x = 0
		}
		if x >= width {
			x = width - 1
		}
		if y < 0 {
			y = 0
		}
		if y >= height {
			y = height - 1
		}
		procSetCursorPos.Call(uintptr(left+x), uintptr(top+y))
		var flags uintptr
		switch e.Button {
		case 0:
			flags = 2
		case 1:
			flags = 8
		case 2:
			flags = 32
		}
		switch e.Phase {
		case "down":
			if flags == 0 {
				return nil
			}
			windowsInput.buttons[e.Button] = true
			procMouseEvent.Call(flags, 0, 0, 0, 0)
		case "up", "cancel":
			delete(windowsInput.buttons, e.Button)
			procMouseEvent.Call(flags<<1, 0, 0, 0, 0)
		case "move":
		default:
			return nil
		}
	case "wheel":
		dy := int(e.DeltaY * 120 / 100)
		if dy > 12000 {
			dy = 12000
		}
		if dy < -12000 {
			dy = -12000
		}
		if dy != 0 {
			procMouseEvent.Call(0x0800, 0, 0, uintptr(dy), 0)
		}
		if dx := windowsHorizontalWheelData(e.DeltaX); dx != 0 {
			procMouseEvent.Call(0x01000, 0, 0, uintptr(dx), 0)
		}
	case "key":
		vk := keyCode(e.Key)
		if vk == 0 {
			return nil
		}
		key := strings.ToLower(strings.TrimSpace(e.Key))
		if e.Down != nil && *e.Down {
			windowsInput.keys[key] = true
			procKeybdEvent.Call(uintptr(vk), 0, uintptr(windowsKeyEventFlags(windowsExtendedKey(key), false)), 0)
		} else {
			delete(windowsInput.keys, key)
			procKeybdEvent.Call(uintptr(vk), 0, uintptr(windowsKeyEventFlags(windowsExtendedKey(key), true)), 0)
		}
	case "text":
		sendUnicode(e.Text)
	}
	return nil
}

// Win32 KEYEVENTF_UNICODE accepts one UTF-16 code unit per input record.
// Unlike single-character keyboard messages this supports Chinese and IME input.
func sendUnicode(text string) {
	for _, unit := range utf16.Encode([]rune(text)) {
		sendInput(unit, 4)
		sendInput(unit, 6)
	}
}

func sendInput(unit uint16, flags uint32) {
	// INPUT is 40 bytes on amd64: a 4-byte type, 4 bytes of alignment, and a
	// 32-byte union. KEYBDINPUT starts at offset 8 and carries wVk, wScan,
	// dwFlags, time and the pointer-sized dwExtraInfo. Unicode injection sets
	// wVk to zero and KEYEVENTF_UNICODE (4) + KEYEVENTF_KEYUP (2).
	type keyboardInput struct {
		kind      uint32
		_         uint32
		vk        uint16
		scan      uint16
		keyflags  uint32
		time      uint32
		_         uint32
		extraInfo uintptr
		tail      [8]byte // union tail padding to the 40-byte INPUT size
	}
	input := keyboardInput{kind: 1, scan: unit, keyflags: flags}
	procSendInput.Call(1, uintptr(unsafe.Pointer(&input)), unsafe.Sizeof(input))
}

func release() error {
	windowsInput.Lock()
	defer windowsInput.Unlock()
	for key := range windowsInput.keys {
		if vk := keyCode(key); vk != 0 {
			procKeybdEvent.Call(uintptr(vk), 0,
				uintptr(windowsKeyEventFlags(windowsExtendedKey(key), true)), 0)
		}
		delete(windowsInput.keys, key)
	}
	for button := range windowsInput.buttons {
		var flags uintptr
		switch button {
		case 0:
			flags = 4
		case 1:
			flags = 16
		case 2:
			flags = 64
		}
		if flags != 0 {
			procMouseEvent.Call(flags, 0, 0, 0, 0)
		}
		delete(windowsInput.buttons, button)
	}
	return nil
}

func getSystemMetrics(index int) int {
	r, _, _ := procGetSystemMetrics.Call(uintptr(index))
	return int(int32(r))
}

func keyCode(k string) int {
	k = strings.ToLower(strings.TrimSpace(k))
	if vk, _, ok := windowsNamedVirtualKey(k); ok {
		return vk
	}
	if r, size := utf8.DecodeRuneInString(k); size == len(k) && r != utf8.RuneError {
		if vk, ok := windowsAsciiVirtualKey(r); ok {
			return vk
		}
		// Let the active Windows keyboard layout resolve punctuation and
		// layout-specific single runes. Shift state is carried by the browser's
		// independent Shift key events; an unsupported rune is rejected instead
		// of becoming a fabricated VK.
		raw, _, _ := procVkKeyScanW.Call(uintptr(r))
		if vk, ok := windowsScanVirtualKey(uint16(raw)); ok {
			return vk
		}
	}
	return 0
}

var _ = unsafe.Sizeof(0)
