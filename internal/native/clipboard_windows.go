//go:build windows

package native

import (
	"errors"
	"strings"
	"time"
	"unicode/utf16"
	"unsafe"
)

var (
	procOpenClipboard              = user32.NewProc("OpenClipboard")
	procCloseClipboard             = user32.NewProc("CloseClipboard")
	procEmptyClipboard             = user32.NewProc("EmptyClipboard")
	procGetClipboardData           = user32.NewProc("GetClipboardData")
	procSetClipboardData           = user32.NewProc("SetClipboardData")
	procIsClipboardFormatAvailable = user32.NewProc("IsClipboardFormatAvailable")
	procGetClipboardSequenceNumber = user32.NewProc("GetClipboardSequenceNumber")
	procChangeWindowMessageFilter  = user32.NewProc("ChangeWindowMessageFilter")
	procDragQueryFileW             = shell32.NewProc("DragQueryFileW")

	procGlobalAlloc   = kernel32.NewProc("GlobalAlloc")
	procGlobalFree    = kernel32.NewProc("GlobalFree")
	procGlobalLock    = kernel32.NewProc("GlobalLock")
	procGlobalUnlock  = kernel32.NewProc("GlobalUnlock")
	procGlobalSize    = kernel32.NewProc("GlobalSize")
	procRtlMoveMemory = kernel32.NewProc("RtlMoveMemory")
)

const (
	cfUnicodeText = 13
	cfHDrop       = 15
	gmemMoveable  = 0x0002
	gmemZeroInit  = 0x0040
)

func openClipboardRetry() error {
	for i := 0; i < 12; i++ {
		r, _, _ := procOpenClipboard.Call(0)
		if r != 0 {
			return nil
		}
		time.Sleep(12 * time.Millisecond)
	}
	return errors.New("无法打开 Windows 剪贴板")
}

func clipboardSeq() uint32 {
	r, _, _ := procGetClipboardSequenceNumber.Call()
	return uint32(r)
}

func getClipboardText() (string, error) {
	avail, _, _ := procIsClipboardFormatAvailable.Call(cfUnicodeText)
	if avail == 0 {
		return "", nil
	}
	if err := openClipboardRetry(); err != nil {
		return "", err
	}
	defer procCloseClipboard.Call()

	h, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if h == 0 {
		return "", nil
	}
	ptr, _, _ := procGlobalLock.Call(h)
	if ptr == 0 {
		return "", nil
	}
	defer procGlobalUnlock.Call(h)

	byteSize, _, _ := procGlobalSize.Call(h)
	maxUnits := int(byteSize / 2)
	if maxUnits <= 0 {
		return "", nil
	}
	if maxUnits > MaxClipboardBytes {
		maxUnits = MaxClipboardBytes
	}
	u16 := make([]uint16, maxUnits)
	procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&u16[0])), ptr, uintptr(maxUnits*2))
	n := 0
	for n < len(u16) && u16[n] != 0 {
		n++
	}
	return string(utf16.Decode(u16[:n])), nil
}

func setClipboardText(text string) error {
	// Convert LF to Windows CRLF so Notepad and classic Win32 controls paste line breaks properly.
	winText := strings.ReplaceAll(NormalizeClipboardText(text), "\n", "\r\n")
	units := utf16.Encode([]rune(winText))
	units = append(units, 0)
	byteLen := uintptr(len(units) * 2)

	if err := openClipboardRetry(); err != nil {
		return err
	}
	defer procCloseClipboard.Call()

	procEmptyClipboard.Call()
	hMem, _, _ := procGlobalAlloc.Call(gmemMoveable, byteLen)
	if hMem == 0 {
		return errors.New("分配剪贴板内存失败")
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		procGlobalFree.Call(hMem)
		return errors.New("锁定剪贴板内存失败")
	}
	procRtlMoveMemory.Call(ptr, uintptr(unsafe.Pointer(&units[0])), byteLen)
	procGlobalUnlock.Call(hMem)

	r, _, _ := procSetClipboardData.Call(cfUnicodeText, hMem)
	if r == 0 {
		procGlobalFree.Call(hMem)
		return errors.New("写入 Windows 剪贴板失败")
	}
	return nil
}

// setClipboardFiles places CF_HDROP file paths onto the Windows clipboard so the
// user can also Ctrl+V paste dropped files anywhere if a target window does not
// register an OLE IDropTarget.
func setClipboardFiles(paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	type dropFilesHeader struct {
		pFiles uint32
		ptX    int32
		ptY    int32
		fNC    int32
		fWide  int32
	}
	var encoded []uint16
	for _, p := range paths {
		if p == "" {
			continue
		}
		encoded = append(encoded, utf16.Encode([]rune(p))...)
		encoded = append(encoded, 0)
	}
	if len(encoded) == 0 {
		return nil
	}
	encoded = append(encoded, 0) // double NUL terminator

	hdrSize := unsafe.Sizeof(dropFilesHeader{}) // 20 bytes
	totalBytes := hdrSize + uintptr(len(encoded)*2)

	if err := openClipboardRetry(); err != nil {
		return err
	}
	defer procCloseClipboard.Call()

	procEmptyClipboard.Call()
	hMem, _, _ := procGlobalAlloc.Call(gmemMoveable|gmemZeroInit, totalBytes)
	if hMem == 0 {
		return errors.New("分配文件剪贴板内存失败")
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		procGlobalFree.Call(hMem)
		return errors.New("锁定文件剪贴板内存失败")
	}
	hdr := dropFilesHeader{
		pFiles: uint32(hdrSize),
		fWide:  1,
	}
	procRtlMoveMemory.Call(ptr, uintptr(unsafe.Pointer(&hdr)), hdrSize)
	procRtlMoveMemory.Call(ptr+hdrSize, uintptr(unsafe.Pointer(&encoded[0])), uintptr(len(encoded)*2))
	procGlobalUnlock.Call(hMem)

	r, _, _ := procSetClipboardData.Call(cfHDrop, hMem)
	if r == 0 {
		procGlobalFree.Call(hMem)
		return errors.New("写入文件到剪贴板失败")
	}
	return nil
}

func getClipboardFiles() ([]string, error) {
	avail, _, _ := procIsClipboardFormatAvailable.Call(cfHDrop)
	if avail == 0 {
		return nil, nil
	}
	if err := openClipboardRetry(); err != nil {
		return nil, err
	}
	defer procCloseClipboard.Call()

	hDrop, _, _ := procGetClipboardData.Call(cfHDrop)
	if hDrop == 0 {
		return nil, nil
	}
	countR, _, _ := procDragQueryFileW.Call(hDrop, 0xFFFFFFFF, 0, 0)
	count := int(uint32(countR))
	if count <= 0 {
		return nil, nil
	}
	if count > 64 {
		count = 64
	}
	var paths []string
	for i := 0; i < count; i++ {
		lenR, _, _ := procDragQueryFileW.Call(hDrop, uintptr(i), 0, 0)
		n := int(uint32(lenR))
		if n <= 0 || n > 32768 {
			continue
		}
		buf := make([]uint16, n+1)
		copied, _, _ := procDragQueryFileW.Call(hDrop, uintptr(i), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if copied == 0 {
			continue
		}
		p := strings.TrimSpace(string(utf16.Decode(buf[:copied])))
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths, nil
}

func allowElevatedFileDrop() {
	const msgfltAdd = 1
	const wmDropFiles = 0x0233
	const wmCopyData = 0x004A
	const wmCopyGlobalData = 0x0049
	if procChangeWindowMessageFilter.Find() == nil {
		procChangeWindowMessageFilter.Call(wmDropFiles, msgfltAdd)
		procChangeWindowMessageFilter.Call(wmCopyData, msgfltAdd)
		procChangeWindowMessageFilter.Call(wmCopyGlobalData, msgfltAdd)
	}
}
