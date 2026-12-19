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
	procGetClassNameW              = user32.NewProc("GetClassNameW")
	procGetWindowRect              = user32.NewProc("GetWindowRect")
	procGetWindowPlacement         = user32.NewProc("GetWindowPlacement")
	procGetWindowLongPtrW          = user32.NewProc("GetWindowLongPtrW")
	procGetWindow                  = user32.NewProc("GetWindow")
	procGetAncestor                = user32.NewProc("GetAncestor")
	procGetForegroundWindow        = user32.NewProc("GetForegroundWindow")
	procSetForegroundWindow        = user32.NewProc("SetForegroundWindow")
	procBringWindowToTop           = user32.NewProc("BringWindowToTop")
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
	wsExAppWindow            = 0x00040000
	wsExNoActivate           = 0x08000000
	gwOwner                  = 4
	gaRootOwner              = 3
	swRestore                = 9
	dwmwaExtendedFrameBounds = 9
	dwmwaCloaked             = 14
	processQueryLimitedInfo  = 0x1000
	vkMenu                   = 0x12
	keyeventfKeyUp           = 0x0002
)

type winPoint struct{ x, y int32 }

type windowPlacement struct {
	length           uint32
	flags            uint32
	showCmd          uint32
	ptMinPosition    winPoint
	ptMaxPosition    winPoint
	rcNormalPosition winRect
}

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
	if r, _, _ := procIsWindow.Call(w.hwnd); r == 0 {
		return false
	}
	if r, _, _ := procIsIconic.Call(w.hwnd); r != 0 {
		return false
	}
	fg, _, _ := procGetForegroundWindow.Call()
	if fg == 0 {
		return false
	}
	if fg == w.hwnd {
		return true
	}
	if rootOwner, _, _ := procGetAncestor.Call(fg, gaRootOwner); rootOwner == w.hwnd {
		return true
	}
	// Owned dialogs and floating tool windows of the same process count as the
	// shared app, while independent sibling main windows do not steal input.
	if processID(fg) == processID(w.hwnd) {
		if owner, _, _ := procGetWindow.Call(fg, gwOwner); owner != 0 {
			return true
		}
		if ex, _, _ := procGetWindowLongPtrW.Call(fg, gwlExStyle); ex&wsExToolWindow != 0 {
			return true
		}
	}
	return false
}

func (w *windowsTarget) Focus() bool {
	if r, _, _ := procIsWindow.Call(w.hwnd); r == 0 {
		return false
	}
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
	procBringWindowToTop.Call(w.hwnd)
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

func windowClassName(hwnd uintptr) string {
	var buf [128]uint16
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

func isDesktopShellClass(cls string) bool {
	switch cls {
	case "Progman", "WorkerW", "Shell_TrayWnd", "Shell_SecondaryTrayWnd":
		return true
	}
	return false
}

func normalPlacementRect(hwnd uintptr) (Rect, bool) {
	wp := windowPlacement{length: uint32(unsafe.Sizeof(windowPlacement{}))}
	if r, _, _ := procGetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&wp))); r == 0 {
		return Rect{}, false
	}
	n := wp.rcNormalPosition
	rect := Rect{
		Left: int(n.left), Top: int(n.top),
		Width: int(n.right - n.left), Height: int(n.bottom - n.top),
	}
	return rect, rect.Width >= 50 && rect.Height >= 50
}

// PrepareWindow validates a chosen application window, restores it if
// minimized so live window capture has real bounds, and returns its metadata.
func PrepareWindow(handle uint64) (WindowInfo, error) {
	hwnd := uintptr(handle)
	if r, _, _ := procIsWindow.Call(hwnd); r == 0 {
		return WindowInfo{}, ErrWindowClosed
	}
	self, _, _ := procGetCurrentProcessId.Call()
	pid := processID(hwnd)
	if uintptr(pid) == self {
		return WindowInfo{}, errors.New("不能选择 TapSkip 自身窗口")
	}
	if r, _, _ := procIsIconic.Call(hwnd); r != 0 {
		procShowWindow.Call(hwnd, swRestore)
	}
	rect, ok := frameBounds(hwnd)
	if !ok || rect.Width < 16 || rect.Height < 16 {
		if nr, nok := normalPlacementRect(hwnd); nok {
			rect = nr
		} else {
			return WindowInfo{}, errors.New("所选应用窗口当前不可见")
		}
	}
	return WindowInfo{
		Handle:  uint64(hwnd),
		Title:   windowTitle(hwnd),
		Process: processName(pid),
		Rect:    rect,
	}, nil
}

// ListWindows returns visible, titled, taskbar-eligible top-level application
// windows of other processes (including minimized apps), in Z order.
func ListWindows() ([]WindowInfo, error) {
	self, _, _ := procGetCurrentProcessId.Call()
	var out []WindowInfo
	callback := syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		if r, _, _ := procIsWindowVisible.Call(hwnd); r == 0 {
			return 1
		}
		ex, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlExStyle)
		appWindow := ex&wsExAppWindow != 0
		if !appWindow {
			if ex&(wsExToolWindow|wsExNoActivate) != 0 {
				return 1
			}
			if owner, _, _ := procGetWindow.Call(hwnd, gwOwner); owner != 0 {
				return 1
			}
		}
		var cloaked uint32
		if hr, _, _ := procDwmGetWindowAttribute.Call(hwnd, dwmwaCloaked, uintptr(unsafe.Pointer(&cloaked)), 4); hr == 0 && cloaked != 0 {
			return 1
		}
		if isDesktopShellClass(windowClassName(hwnd)) {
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
		minimized := false
		if r, _, _ := procIsIconic.Call(hwnd); r != 0 {
			minimized = true
		}
		var rect Rect
		var ok bool
		if minimized {
			rect, ok = normalPlacementRect(hwnd)
			if !ok {
				rect, ok = Rect{Width: 1280, Height: 720}, true
			}
		} else {
			rect, ok = frameBounds(hwnd)
			if !ok || rect.Width < 50 || rect.Height < 50 {
				return 1
			}
		}
		out = append(out, WindowInfo{
			Handle:    uint64(hwnd),
			Title:     title,
			Process:   processName(pid),
			Rect:      rect,
			Minimized: minimized,
		})
		return 1
	})
	if r, _, err := procEnumWindows.Call(callback, 0); r == 0 {
		return nil, errors.New("枚举窗口失败: " + err.Error())
	}
	return out, nil
}
