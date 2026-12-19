//go:build windows

package native

import (
	"errors"
	"sync"
	"syscall"
	"unsafe"
)

var (
	procGetDC       = user32.NewProc("GetDC")
	procReleaseDC   = user32.NewProc("ReleaseDC")
	procPrintWindow = user32.NewProc("PrintWindow")

	gdi32                  = syscall.NewLazyDLL("gdi32.dll")
	procCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC           = gdi32.NewProc("DeleteDC")
	procCreateDIBSection   = gdi32.NewProc("CreateDIBSection")
	procSelectObject       = gdi32.NewProc("SelectObject")
	procDeleteObject       = gdi32.NewProc("DeleteObject")
	procBitBlt             = gdi32.NewProc("BitBlt")
	procStretchBlt         = gdi32.NewProc("StretchBlt")
	procSetStretchBltMode  = gdi32.NewProc("SetStretchBltMode")
	procSetBrushOrgEx      = gdi32.NewProc("SetBrushOrgEx")
	procGdiFlush           = gdi32.NewProc("GdiFlush")
)

const (
	pwRenderFullContent = 0x00000002
	srccopy             = 0x00CC0020
	captureBlt          = 0x40000000
	stretchHalftone     = 4
)

type bitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

type bitmapInfo struct {
	bmiHeader bitmapInfoHeader
	bmiColors [1]uint32
}

type gdiSurface struct {
	dc   uintptr
	bmp  uintptr
	old  uintptr
	pix  []byte
	w, h int
}

func (s *gdiSurface) release() {
	s.pix = nil
	if s.dc != 0 && s.old != 0 {
		procSelectObject.Call(s.dc, s.old)
	}
	if s.bmp != 0 {
		procDeleteObject.Call(s.bmp)
	}
	if s.dc != 0 {
		procDeleteDC.Call(s.dc)
	}
	*s = gdiSurface{}
}

func (s *gdiSurface) ensure(w, h int) error {
	if s.dc != 0 && len(s.pix) == w*h*4 && s.w == w && s.h == h {
		return nil
	}
	s.release()
	dc, _, _ := procCreateCompatibleDC.Call(0)
	if dc == 0 {
		return errors.New("创建兼容 GDI DC 失败")
	}
	bmi := bitmapInfo{
		bmiHeader: bitmapInfoHeader{
			biSize:     uint32(unsafe.Sizeof(bitmapInfoHeader{})),
			biWidth:    int32(w),
			biHeight:   -int32(h), // top-down DIB
			biPlanes:   1,
			biBitCount: 32,
		},
	}
	var bits *byte
	bmp, _, _ := procCreateDIBSection.Call(
		dc,
		uintptr(unsafe.Pointer(&bmi)),
		0,
		uintptr(unsafe.Pointer(&bits)),
		0,
		0,
	)
	if bmp == 0 || bits == nil {
		if bmp != 0 {
			procDeleteObject.Call(bmp)
		}
		procDeleteDC.Call(dc)
		return errors.New("创建窗口帧缓冲 DIB 失败")
	}
	old, _, _ := procSelectObject.Call(dc, bmp)
	procSetStretchBltMode.Call(dc, stretchHalftone)
	procSetBrushOrgEx.Call(dc, 0, 0, 0)
	*s = gdiSurface{
		dc: dc, bmp: bmp, old: old,
		pix: unsafe.Slice(bits, w*h*4),
		w:   w, h: h,
	}
	return nil
}

func (s *gdiSurface) bytes() []byte {
	return s.pix
}

var captureState struct {
	mu   sync.Mutex
	hwnd uintptr
	src  gdiSurface
	dst  gdiSurface
}

// ReleaseWindowCapture frees cached GDI surfaces when single-app hosting stops.
func ReleaseWindowCapture() {
	captureState.mu.Lock()
	defer captureState.mu.Unlock()
	captureState.hwnd = 0
	captureState.src.release()
	captureState.dst.release()
}

func blitOrStretch(dstDC uintptr, outW, outH int, srcDC uintptr, srcX, srcY, srcW, srcH int, rop uintptr) bool {
	if srcW == outW && srcH == outH {
		r, _, _ := procBitBlt.Call(dstDC, 0, 0, uintptr(outW), uintptr(outH), srcDC, uintptr(int32(srcX)), uintptr(int32(srcY)), rop)
		return r != 0
	}
	r, _, _ := procStretchBlt.Call(
		dstDC, 0, 0, uintptr(outW), uintptr(outH),
		srcDC, uintptr(int32(srcX)), uintptr(int32(srcY)), uintptr(srcW), uintptr(srcH),
		rop,
	)
	return r != 0
}

// CaptureWindowBGRA captures a single Win32 application window as top-down
// opaque BGRA pixels aligned 1:1 with frameBounds / MapPointer.
func CaptureWindowBGRA(handle uint64, maxEdge int) (bgra []byte, outW, outH, rawW, rawH int, err error) {
	hwnd := uintptr(handle)
	if r, _, _ := procIsWindow.Call(hwnd); r == 0 {
		return nil, 0, 0, 0, 0, ErrWindowClosed
	}
	if r, _, _ := procIsWindowVisible.Call(hwnd); r == 0 {
		return nil, 0, 0, 0, 0, ErrTargetUnavailable
	}
	if r, _, _ := procIsIconic.Call(hwnd); r != 0 {
		return nil, 0, 0, 0, 0, ErrTargetUnavailable
	}

	var wr winRect
	if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr))); ok == 0 {
		return nil, 0, 0, 0, 0, ErrTargetUnavailable
	}
	winBox := Rect{
		Left: int(wr.left), Top: int(wr.top),
		Width: int(wr.right - wr.left), Height: int(wr.bottom - wr.top),
	}
	if winBox.Width < 2 || winBox.Height < 2 || winBox.Width > 16384 || winBox.Height > 16384 {
		return nil, 0, 0, 0, 0, ErrTargetUnavailable
	}
	frameBox, ok := frameBounds(hwnd)
	if !ok || frameBox.Width < 2 || frameBox.Height < 2 {
		frameBox = winBox
	}

	cropX, cropY, cropW, cropH := WindowCropOffset(winBox, frameBox)
	outW, outH = ScaleCaptureSize(cropW, cropH, maxEdge)

	captureState.mu.Lock()
	defer captureState.mu.Unlock()

	if err := captureState.src.ensure(winBox.Width, winBox.Height); err != nil {
		return nil, 0, 0, 0, 0, err
	}
	if err := captureState.dst.ensure(outW, outH); err != nil {
		return nil, 0, 0, 0, 0, err
	}
	if captureState.hwnd != hwnd {
		clear(captureState.src.bytes())
		captureState.hwnd = hwnd
	}

	pwOK, _, _ := procPrintWindow.Call(hwnd, captureState.src.dc, pwRenderFullContent)
	if pwOK == 0 {
		pwOK, _, _ = procPrintWindow.Call(hwnd, captureState.src.dc, 0)
	}

	nonBlank := false
	dstBytes := captureState.dst.bytes()
	if pwOK != 0 && blitOrStretch(captureState.dst.dc, outW, outH, captureState.src.dc, cropX, cropY, cropW, cropH, srccopy) {
		procGdiFlush.Call()
		nonBlank = ForceOpaqueBGRAAndCheckNonBlank(dstBytes)
	}

	// Fallback for windows whose swapchain returns blank via PrintWindow: read
	// the window's live desktop rectangle directly from the screen DC.
	if pwOK == 0 || !nonBlank {
		screenDC, _, _ := procGetDC.Call(0)
		if screenDC != 0 {
			okBlt := blitOrStretch(captureState.dst.dc, outW, outH, screenDC, frameBox.Left, frameBox.Top, frameBox.Width, frameBox.Height, srccopy|captureBlt)
			procReleaseDC.Call(0, screenDC)
			if okBlt {
				procGdiFlush.Call()
				ForceOpaqueBGRAAndCheckNonBlank(dstBytes)
			} else if pwOK == 0 {
				return nil, 0, 0, 0, 0, errors.New("捕获应用窗口画面失败")
			}
		} else if pwOK == 0 {
			return nil, 0, 0, 0, 0, errors.New("捕获应用窗口画面失败")
		}
	}

	out := make([]byte, len(dstBytes))
	copy(out, dstBytes)
	return out, outW, outH, cropW, cropH, nil
}
