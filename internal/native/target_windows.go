//go:build windows

package native

import (
	"errors"
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	procEnumWindows                = user32.NewProc("EnumWindows")
	procIsWindow                   = user32.NewProc("IsWindow")
	procIsWindowVisible            = user32.NewProc("IsWindowVisible")
	procIsIconic                   = user32.NewProc("IsIconic")
	procGetWindowTextW             = user32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW       = user32.NewProc("GetWindowTextLengthW")
	procGetWindowRect              = user32.NewProc("GetWindowRect")
	procGetWindowLongPtrW          = user32.NewProc("GetWindowLongPtrW")
	procGetWindow                  = user32.NewProc("GetWindow")
	procGetForegroundWindow        = user32.NewProc("GetForegroundWindow")
	procSetForegroundWindow        = user32.NewProc("SetForegroundWindow")
	procShowWindow                 = user32.NewProc("ShowWindow")
	procGetWindowThreadProcessId   = user32.NewProc("GetWindowThreadProcessId")
	dwmapi                         = syscall.NewLazyDLL("dwmapi.dll")
	procDwmGetWindowAttribute      = dwmapi.NewProc("DwmGetWindowAttribute")
	kernel32                       = syscall.NewLazyDLL("kernel32.dll")
	procOpenProcess                = kernel32.NewProc("OpenProcess")
	procCloseHandle                = kernel32.NewProc("CloseHandle")
	procQueryFullProcessImageNameW = kernel32.NewProc("QueryFullProcessImageNameW")
	procGetCurrentProcessId        = kernel32.NewProc("GetCurrentProcessId")
)

const (
	gwlExStyle               = ^uintptr(19) // -20
	wsExToolWindow           = 0x00000080
	gwOwner                  = 4
	swRestore                = 9
	dwmwaExtendedFrameBounds = 9
	dwmwaCloaked             = 14
	processQueryLimitedInfo  = 0x1000
	vkMenu                   = 0x12
	keyeventfKeyUp           = 0x0002
)

type windowsTarget struct{ hwnd uintptr }

// NewWindowTarget wraps a top-level window handle chosen by the user.
func NewWindowTarget(handle uint64) (WindowTarget, error) {
	hwnd := uintptr(handle)
	if r, _, _ := procIsWindow.Call(hwnd); r == 0 {
		return nil, errors.New("选择的窗口已经关闭")
	}
	return &windowsTarget{hwnd: hwnd}, nil
}

func (w *windowsTarget) Rect() (Rect, bool) {
	if r, _, _ := procIsWindow.Call(w.hwnd); r == 0 {
		return Rect{}, false
	}
	if r, _, _ := procIsWindowVisible.Call(w.hwnd); r == 0 {
		return Rect{}, false
	}
	if r, _, _ := procIsIconic.Call(w.hwnd); r != 0 {
		return Rect{}, false
	}
	rect, ok := frameBounds(w.hwnd)
	return rect, ok && !rect.empty()
}

func processID(hwnd uintptr) uint32 {
	var pid uint32
	procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return pid
}

func (w *windowsTarget) Foreground() bool {
	fg, _, _ := procGetForegroundWindow.Call()
	if fg == 0 {
		return false
	}
	// Dialogs and popups of the same application count as the shared app.
	return fg == w.hwnd || processID(fg) == processID(w.hwnd)
}

func (w *windowsTarget) Focus() bool {
	if r, _, _ := procIsIconic.Call(w.hwnd); r != 0 {
		procShowWindow.Call(w.hwnd, swRestore)
	}
	if r, _, _ := procSetForegroundWindow.Call(w.hwnd); r == 0 {
		// Windows refuses focus changes unless the caller produced the last
		// input; a synthetic Alt tap satisfies the foreground lock rules.
		procKeybdEvent.Call(vkMenu, 0, 0, 0)
		procKeybdEvent.Call(vkMenu, 0, keyeventfKeyUp, 0)
		procSetForegroundWindow.Call(w.hwnd)
	}
	return w.Foreground()
}

// frameBounds prefers the DWM frame (what window capture shows, no shadow).
func frameBounds(hwnd uintptr) (Rect, bool) {
	var r winRect
	if hr, _, _ := procDwmGetWindowAttribute.Call(hwnd, dwmwaExtendedFrameBounds,
		uintptr(unsafe.Pointer(&r)), unsafe.Sizeof(r)); hr != 0 {
		if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r))); ok == 0 {
			return Rect{}, false
		}
	}
	return Rect{Left: int(r.left), Top: int(r.top), Width: int(r.right - r.left), Height: int(r.bottom - r.top)}, true
}

func windowTitle(hwnd uintptr) string {
	n, _, _ := procGetWindowTextLengthW.Call(hwnd)
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n+1)
	procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), n+1)
	return syscall.UTF16ToString(buf)
}

func processName(pid uint32) string {
	h, _, _ := procOpenProcess.Call(processQueryLimitedInfo, 0, uintptr(pid))
	if h == 0 {
		return ""
	}
	defer procCloseHandle.Call(h)
	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	if r, _, _ := procQueryFullProcessImageNameW.Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size))); r == 0 {
		return ""
	}
	return filepath.Base(syscall.UTF16ToString(buf[:size]))
}

// ListWindows returns visible, titled, non-tool top-level windows of other
// processes, in Z order (front first).
func ListWindows() ([]WindowInfo, error) {
	self, _, _ := procGetCurrentProcessId.Call()
	var out []WindowInfo
	callback := syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		if r, _, _ := procIsWindowVisible.Call(hwnd); r == 0 {
			return 1
		}
		if owner, _, _ := procGetWindow.Call(hwnd, gwOwner); owner != 0 {
			return 1
		}
		if ex, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlExStyle); ex&wsExToolWindow != 0 {
			return 1
		}
		var cloaked uint32
		if hr, _, _ := procDwmGetWindowAttribute.Call(hwnd, dwmwaCloaked, uintptr(unsafe.Pointer(&cloaked)), 4); hr == 0 && cloaked != 0 {
			return 1
		}
		title := windowTitle(hwnd)
		if title == "" {
			return 1
		}
		pid := processID(hwnd)
		if uintptr(pid) == self {
			return 1
		}
		rect, ok := frameBounds(hwnd)
		if !ok || rect.Width < 50 || rect.Height < 50 {
			return 1
		}
		out = append(out, WindowInfo{Handle: uint64(hwnd), Title: title, Process: processName(pid), Rect: rect})
		return 1
	})
	if r, _, err := procEnumWindows.Call(callback, 0); r == 0 {
		return nil, errors.New("枚举窗口失败: " + err.Error())
	}
	return out, nil
}
