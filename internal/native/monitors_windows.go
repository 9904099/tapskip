//go:build windows

package native

import (
	"errors"
	"syscall"
	"unsafe"
)

var (
	procEnumDisplayMonitors = user32.NewProc("EnumDisplayMonitors")
	procGetMonitorInfoW     = user32.NewProc("GetMonitorInfoW")
)

type winRect struct{ left, top, right, bottom int32 }

// MONITORINFOEXW
type monitorInfoEx struct {
	size    uint32
	monitor winRect
	work    winRect
	flags   uint32
	device  [32]uint16
}

const monitorInfoPrimary = 1

// Monitors lists attached displays in physical pixels. The process must be
// per-monitor DPI aware (see cmd/desktop manifest) for these to match both
// the captured resolution and SetCursorPos coordinates.
func Monitors() ([]Monitor, error) {
	var monitors []Monitor
	callback := syscall.NewCallback(func(handle, _ uintptr, _ uintptr, _ uintptr) uintptr {
		info := monitorInfoEx{size: uint32(unsafe.Sizeof(monitorInfoEx{}))}
		if r, _, _ := procGetMonitorInfoW.Call(handle, uintptr(unsafe.Pointer(&info))); r != 0 {
			monitors = append(monitors, Monitor{
				Name: syscall.UTF16ToString(info.device[:]),
				Rect: Rect{
					Left: int(info.monitor.left), Top: int(info.monitor.top),
					Width:  int(info.monitor.right - info.monitor.left),
					Height: int(info.monitor.bottom - info.monitor.top),
				},
				Primary: info.flags&monitorInfoPrimary != 0,
			})
		}
		return 1 // continue enumeration
	})
	if r, _, err := procEnumDisplayMonitors.Call(0, 0, callback, 0); r == 0 {
		return nil, errors.New("枚举显示器失败: " + err.Error())
	}
	return monitors, nil
}
