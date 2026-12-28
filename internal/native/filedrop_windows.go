//go:build windows

package native

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

var (
	ole32    = syscall.NewLazyDLL("ole32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	oleaut32 = syscall.NewLazyDLL("oleaut32.dll")
	oleacc   = syscall.NewLazyDLL("oleacc.dll")

	procWindowFromPoint    = user32.NewProc("WindowFromPoint")
	procIsChild            = user32.NewProc("IsChild")
	procScreenToClient     = user32.NewProc("ScreenToClient")
	procPostThreadMessageW = user32.NewProc("PostThreadMessageW")
	procPeekMessageW       = user32.NewProc("PeekMessageW")
	procTranslateMessage   = user32.NewProc("TranslateMessage")
	procDispatchMessageW   = user32.NewProc("DispatchMessageW")
	procFindWindowExW      = user32.NewProc("FindWindowExW")
	procSendMessageW       = user32.NewProc("SendMessageW")
	procGetDlgCtrlID       = user32.NewProc("GetDlgCtrlID")
	procGetParent          = user32.NewProc("GetParent")
	procGetCurrentThreadId = kernel32.NewProc("GetCurrentThreadId")

	procOleInitialize    = ole32.NewProc("OleInitialize")
	procOleUninitialize  = ole32.NewProc("OleUninitialize")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
	procCoTaskMemFree    = ole32.NewProc("CoTaskMemFree")
	procDoDragDrop       = ole32.NewProc("DoDragDrop")

	procSHGetKnownFolderPath          = shell32.NewProc("SHGetKnownFolderPath")
	procSHGetPathFromIDListW          = shell32.NewProc("SHGetPathFromIDListW")
	procILCreateFromPathW             = shell32.NewProc("ILCreateFromPathW")
	procILFree                        = shell32.NewProc("ILFree")
	procILFindLastID                  = shell32.NewProc("ILFindLastID")
	procSHChangeNotify                = shell32.NewProc("SHChangeNotify")
	procSHCreateShellItemArrayFromIDs = shell32.NewProc("SHCreateShellItemArrayFromIDLists")
	procSHDoDragDrop                  = shell32.NewProc("SHDoDragDrop")
	procSysFreeString                 = oleaut32.NewProc("SysFreeString")
	procAccessibleObjectFromPoint     = oleacc.NewProc("AccessibleObjectFromPoint")
)

type winGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

// 24-byte COM VARIANT on windows/amd64.
type comVariant struct {
	vt         uint16
	wReserved1 uint16
	wReserved2 uint16
	wReserved3 uint16
	val1       uintptr
	val2       uintptr
}

type winMsg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      winPoint
}

var (
	iidIUnknown         = winGUID{0x00000000, 0x0000, 0x0000, [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIDropSource      = winGUID{0x00000121, 0x0000, 0x0000, [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIDataObject      = winGUID{0x0000010E, 0x0000, 0x0000, [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	clsidShellWindows   = winGUID{0x9BA05972, 0xF6A8, 0x11CF, [8]byte{0xA4, 0x42, 0x00, 0xA0, 0xC9, 0x0A, 0x8F, 0x39}}
	iidIShellWindows    = winGUID{0x85CB6900, 0x4D95, 0x11CF, [8]byte{0x96, 0x0C, 0x00, 0x80, 0xC7, 0xF4, 0xEE, 0x85}}
	iidIServiceProvider = winGUID{0x6D5140C1, 0x7436, 0x11CE, [8]byte{0x80, 0x34, 0x00, 0xAA, 0x00, 0x60, 0x09, 0xFA}}
	sidSTopLevelBrowser = winGUID{0x4C96BE40, 0x915C, 0x11CF, [8]byte{0x99, 0xD3, 0x00, 0xAA, 0x00, 0x4A, 0xE8, 0x37}}
	iidIShellBrowser    = winGUID{0x000214E2, 0x0000, 0x0000, [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIFolderView      = winGUID{0xCDE725B0, 0xCCC9, 0x4519, [8]byte{0x91, 0x7E, 0x32, 0x5D, 0x72, 0xFA, 0xB4, 0xCE}}
	iidIPersistFolder2  = winGUID{0x1AC3D9F0, 0x175C, 0x11D1, [8]byte{0x95, 0xBE, 0x00, 0x60, 0x97, 0x97, 0xEA, 0x4F}}
	bhidDataObject      = winGUID{0xB8C0BD9F, 0xED24, 0x455C, [8]byte{0x83, 0xE6, 0xD5, 0x39, 0x0C, 0x4F, 0xE8, 0xC4}}
	folderIDDesktop     = winGUID{0xB4BFCC3A, 0xDB2C, 0x424C, [8]byte{0xB0, 0x29, 0x7F, 0xE9, 0x9A, 0x87, 0xC6, 0x41}}
	folderIDDownloads   = winGUID{0x374DE290, 0x123F, 0x4565, [8]byte{0x91, 0x64, 0x39, 0xC4, 0x92, 0x5E, 0x46, 0x7B}}
	folderIDDocuments   = winGUID{0xFDD39AD0, 0x238F, 0x46AF, [8]byte{0xAD, 0xB4, 0x6C, 0x85, 0x48, 0x03, 0x69, 0xC7}}
	folderIDPictures    = winGUID{0x33E28130, 0x4E1E, 0x4676, [8]byte{0x83, 0x5A, 0x98, 0x39, 0x5C, 0x3B, 0xC3, 0xBB}}
	folderIDMusic       = winGUID{0x4BD8D571, 0x6D19, 0x48D3, [8]byte{0xBE, 0x97, 0x42, 0x22, 0x20, 0x08, 0x0E, 0x43}}
	folderIDVideos      = winGUID{0x18989B1D, 0x99B5, 0x455B, [8]byte{0x84, 0x1C, 0xAB, 0x7C, 0x74, 0xE4, 0xDD, 0xFC}}
)

const (
	clsctxLocalServer   = 0x4
	clsctxAll           = 0x17
	swcDesktop          = 0x8
	swfoNeedDispatch    = 0x1
	vtI4                = 3
	svsiSelect          = 0x00000001
	svsiPositionItem    = 0x00000040
	shcneCreate         = 0x00000002
	shcneUpdateDir      = 0x00001000
	shcnfPathW          = 0x0005
	shcnfFlush          = 0x1000
	gaRootWindow        = 2
	wmMouseMove         = 0x0200
	wmSetText           = 0x000C
	wmCommand           = 0x0111
	enChange            = 0x0300
	mouseeventfMove     = 0x0001
	pmRemove            = 0x0001
	dragdropSDrop       = 0x00040100
	dragdropSCancel     = 0x00040101
	dragdropSUseDefault = 0x00040102
	dropEffectCopy      = 1
	dropEffectMove      = 2
	dropEffectLink      = 4
	eNoInterface        = 0x80004002
)

type comObj struct {
	vtbl *[32]uintptr
}

func (c *comObj) addr() uintptr {
	return uintptr(unsafe.Pointer(c))
}

func comVtableMethod(obj *comObj, slot int) uintptr {
	return obj.vtbl[slot]
}

func comRelease(obj *comObj) {
	if obj != nil {
		syscall.SyscallN(comVtableMethod(obj, 2), obj.addr())
	}
}

func comQueryInterface(obj *comObj, iid *winGUID) (*comObj, bool) {
	if obj == nil {
		return nil, false
	}
	var out *comObj
	hr, _, _ := syscall.SyscallN(comVtableMethod(obj, 0), obj.addr(), uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	return out, int32(hr) >= 0 && out != nil
}

func utf16PtrToString(ptr *uint16) string {
	if ptr == nil {
		return ""
	}
	u16 := unsafe.Slice(ptr, 32768)
	n := 0
	for n < len(u16) && u16[n] != 0 {
		n++
	}
	return string(utf16.Decode(u16[:n]))
}

func knownFolderPath(id *winGUID, fallbackSub string) string {
	var ppsz *uint16
	hr, _, _ := procSHGetKnownFolderPath.Call(uintptr(unsafe.Pointer(id)), 0, 0, uintptr(unsafe.Pointer(&ppsz)))
	if int32(hr) >= 0 && ppsz != nil {
		defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(ppsz)))
		if p := utf16PtrToString(ppsz); p != "" {
			return p
		}
	}
	home, _ := os.UserHomeDir()
	if home == "" {
		home = os.Getenv("USERPROFILE")
	}
	if home != "" {
		return filepath.Join(home, fallbackSub)
	}
	return os.TempDir()
}

func desktopDir() string   { return knownFolderPath(&folderIDDesktop, "Desktop") }
func downloadsDir() string { return knownFolderPath(&folderIDDownloads, "Downloads") }

// packPoint packs an 8-byte Win32 POINT {X, Y} into one 64-bit register value
// matching the Windows x64 calling convention.
func packPoint(x, y int) uintptr {
	return uintptr(uint32(int32(x))) | (uintptr(uint32(int32(y))) << 32)
}

func windowFromPoint(x, y int) uintptr {
	h, _, _ := procWindowFromPoint.Call(packPoint(x, y))
	return h
}

func ancestorRoot(hwnd uintptr) uintptr {
	if hwnd == 0 {
		return 0
	}
	r, _, _ := procGetAncestor.Call(hwnd, gaRootWindow)
	if r != 0 {
		return r
	}
	return hwnd
}

func isChildWindow(parent, child uintptr) bool {
	if parent == 0 || child == 0 {
		return false
	}
	if parent == child {
		return true
	}
	r, _, _ := procIsChild.Call(parent, child)
	return r != 0
}

func isVisibleWindow(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	r, _, _ := procIsWindowVisible.Call(hwnd)
	return r != 0
}

func notifyShellFileCreated(fullPath string) {
	u16, err := syscall.UTF16PtrFromString(fullPath)
	if err != nil {
		return
	}
	flags := uintptr(shcnfPathW | shcnfFlush)
	procSHChangeNotify.Call(shcneCreate, flags, uintptr(unsafe.Pointer(u16)), 0)
	dir16, err := syscall.UTF16PtrFromString(filepath.Dir(fullPath))
	if err == nil {
		procSHChangeNotify.Call(shcneUpdateDir, flags, uintptr(unsafe.Pointer(dir16)), 0)
	}
}

func virtualDesktopBounds() Rect {
	left := getSystemMetrics(76)
	top := getSystemMetrics(77)
	width := getSystemMetrics(78)
	height := getSystemMetrics(79)
	if width <= 0 || height <= 0 {
		width, height = getSystemMetrics(0), getSystemMetrics(1)
		left, top = 0, 0
	}
	return Rect{Left: left, Top: top, Width: width, Height: height}
}

func isDesktopSurface(rootHwnd, childHwnd uintptr, rootClass string) bool {
	if rootClass == "Progman" || rootClass == "WorkerW" {
		return true
	}
	// Walk ancestors of childHwnd looking for SHELLDLL_DefView hosted inside Progman/WorkerW.
	cls := windowClassName(childHwnd)
	if cls == "SysListView32" || cls == "SHELLDLL_DefView" {
		rc := windowClassName(ancestorRoot(childHwnd))
		return rc == "Progman" || rc == "WorkerW"
	}
	return false
}

func accessibleNameAtPoint(px, py int) string {
	var pacc *comObj
	var varChild comVariant
	hr, _, _ := procAccessibleObjectFromPoint.Call(
		packPoint(px, py),
		uintptr(unsafe.Pointer(&pacc)),
		uintptr(unsafe.Pointer(&varChild)),
	)
	if int32(hr) < 0 || pacc == nil {
		return ""
	}
	defer comRelease(pacc)

	// IAccessible::get_accName is vtable slot 10; on x64 VARIANT (24 bytes) is passed by pointer.
	var bstr *uint16
	hrName, _, _ := syscall.SyscallN(
		comVtableMethod(pacc, 10),
		pacc.addr(),
		uintptr(unsafe.Pointer(&varChild)),
		uintptr(unsafe.Pointer(&bstr)),
	)
	if int32(hrName) < 0 || bstr == nil {
		return ""
	}
	defer procSysFreeString.Call(uintptr(unsafe.Pointer(bstr)))
	return strings.TrimSpace(utf16PtrToString(bstr))
}

// hitTestSubfolder checks via MSAA AccessibleObjectFromPoint whether (px, py)
// is hovering directly over a named folder icon inside baseDir.
func hitTestSubfolder(px, py int, baseDir string) string {
	if baseDir == "" {
		return ""
	}
	itemName := accessibleNameAtPoint(px, py)
	if itemName == "" || itemName == "." || itemName == ".." || strings.ContainsAny(itemName, `/\:`) {
		return ""
	}
	candidate := filepath.Join(baseDir, itemName)
	if st, err := os.Stat(candidate); err == nil && st.IsDir() {
		return candidate
	}
	return ""
}

// hitTestTreeFolder resolves common known folders, drives, or relative folders
// when a file is dropped onto File Explorer's left navigation tree (SysTreeView32).
func hitTestTreeFolder(px, py int, explorerDir string) string {
	label := accessibleNameAtPoint(px, py)
	if label == "" {
		return ""
	}
	switch strings.ToLower(label) {
	case "desktop", "桌面":
		return desktopDir()
	case "downloads", "下载":
		return downloadsDir()
	case "documents", "文档":
		return knownFolderPath(&folderIDDocuments, "Documents")
	case "pictures", "图片":
		return knownFolderPath(&folderIDPictures, "Pictures")
	case "music", "音乐":
		return knownFolderPath(&folderIDMusic, "Music")
	case "videos", "视频":
		return knownFolderPath(&folderIDVideos, "Videos")
	}
	// Check drive letter inside label such as "Local Disk (C:)" / "本地磁盘 (D:)".
	if openIdx := strings.LastIndexByte(label, '('); openIdx >= 0 && openIdx+3 < len(label) {
		if label[openIdx+2] == ':' && label[openIdx+3] == ')' {
			driveRoot := strings.ToUpper(label[openIdx+1:openIdx+3]) + `\`
			if st, err := os.Stat(driveRoot); err == nil && st.IsDir() {
				return driveRoot
			}
		}
	}
	if !strings.ContainsAny(label, `/\:`) {
		roots := []string{explorerDir}
		if explorerDir != "" {
			roots = append(roots, filepath.Dir(explorerDir))
		}
		if home, _ := os.UserHomeDir(); home != "" {
			roots = append(roots, home)
		}
		for _, base := range roots {
			if base == "" {
				continue
			}
			cand := filepath.Join(base, label)
			if st, err := os.Stat(cand); err == nil && st.IsDir() {
				return cand
			}
		}
	}
	return ""
}

// folderViewFromDispatch extracts IShellBrowser (and its tab HWND), the active
// IShellView HWND, and IFolderView from an IShellWindows item IDispatch.
func folderViewFromDispatch(disp *comObj) (tabHwnd uintptr, viewHwnd uintptr, folderView *comObj, ok bool) {
	sp, hasSP := comQueryInterface(disp, &iidIServiceProvider)
	if !hasSP {
		return 0, 0, nil, false
	}
	defer comRelease(sp)

	var sb *comObj
	hr, _, _ := syscall.SyscallN(
		comVtableMethod(sp, 3), // IServiceProvider::QueryService
		sp.addr(),
		uintptr(unsafe.Pointer(&sidSTopLevelBrowser)),
		uintptr(unsafe.Pointer(&iidIShellBrowser)),
		uintptr(unsafe.Pointer(&sb)),
	)
	if int32(hr) < 0 || sb == nil {
		return 0, 0, nil, false
	}
	defer comRelease(sb)

	// IOleWindow::GetWindow (slot 3) on IShellBrowser
	_, _, _ = syscall.SyscallN(comVtableMethod(sb, 3), sb.addr(), uintptr(unsafe.Pointer(&tabHwnd)))

	// IShellBrowser::QueryActiveShellView (slot 15)
	var sv *comObj
	hrSV, _, _ := syscall.SyscallN(comVtableMethod(sb, 15), sb.addr(), uintptr(unsafe.Pointer(&sv)))
	if int32(hrSV) < 0 || sv == nil {
		return 0, 0, nil, false
	}
	defer comRelease(sv)

	// IOleWindow::GetWindow (slot 3) on IShellView (SHELLDLL_DefView)
	_, _, _ = syscall.SyscallN(comVtableMethod(sv, 3), sv.addr(), uintptr(unsafe.Pointer(&viewHwnd)))

	fv, hasFV := comQueryInterface(sv, &iidIFolderView)
	if !hasFV {
		return 0, 0, nil, false
	}
	return tabHwnd, viewHwnd, fv, true
}

func folderPathFromView(fv *comObj) string {
	// IFolderView::GetFolder is slot 5
	var pf2 *comObj
	hr, _, _ := syscall.SyscallN(
		comVtableMethod(fv, 5),
		fv.addr(),
		uintptr(unsafe.Pointer(&iidIPersistFolder2)),
		uintptr(unsafe.Pointer(&pf2)),
	)
	if int32(hr) < 0 || pf2 == nil {
		return ""
	}
	defer comRelease(pf2)

	// IPersistFolder2::GetCurFolder is slot 5
	var pidl uintptr
	hrP, _, _ := syscall.SyscallN(comVtableMethod(pf2, 5), pf2.addr(), uintptr(unsafe.Pointer(&pidl)))
	if int32(hrP) < 0 || pidl == 0 {
		return ""
	}
	defer procCoTaskMemFree.Call(pidl)

	var buf [1024]uint16
	ok, _, _ := procSHGetPathFromIDListW.Call(pidl, uintptr(unsafe.Pointer(&buf[0])))
	if ok == 0 {
		return ""
	}
	p := syscall.UTF16ToString(buf[:])
	if st, err := os.Stat(p); err == nil && st.IsDir() {
		return p
	}
	return ""
}

// resolveExplorerFolder finds the filesystem directory currently open in the
// specific File Explorer window (and active tab in Win11/2025) at (rootHwnd, childHwnd).
func resolveExplorerFolder(rootHwnd, childHwnd uintptr) string {
	var sw *comObj
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidShellWindows)),
		0,
		clsctxLocalServer|clsctxAll,
		uintptr(unsafe.Pointer(&iidIShellWindows)),
		uintptr(unsafe.Pointer(&sw)),
	)
	if int32(hr) < 0 || sw == nil {
		return ""
	}
	defer comRelease(sw)

	var count int32
	hrC, _, _ := syscall.SyscallN(comVtableMethod(sw, 7), sw.addr(), uintptr(unsafe.Pointer(&count)))
	if int32(hrC) < 0 || count <= 0 {
		return ""
	}

	var fallbackPath string
	for i := int32(0); i < count; i++ {
		vIdx := comVariant{vt: vtI4, val1: uintptr(uint32(i))}
		var disp *comObj
		// IShellWindows::Item (slot 8); 24-byte VARIANT passed by pointer on x64 ABI
		hrI, _, _ := syscall.SyscallN(
			comVtableMethod(sw, 8),
			sw.addr(),
			uintptr(unsafe.Pointer(&vIdx)),
			uintptr(unsafe.Pointer(&disp)),
		)
		if int32(hrI) < 0 || disp == nil {
			continue
		}
		tabHwnd, _, fv, ok := folderViewFromDispatch(disp)
		comRelease(disp)
		if !ok {
			continue
		}
		dirPath := folderPathFromView(fv)
		comRelease(fv)
		if dirPath == "" {
			continue
		}
		if tabHwnd != 0 && ancestorRoot(tabHwnd) == rootHwnd {
			// Exact active tab match in multi-tab Windows 11 / Server 2025 Explorer!
			if isChildWindow(tabHwnd, childHwnd) && isVisibleWindow(tabHwnd) {
				return dirPath
			}
			if isVisibleWindow(tabHwnd) || fallbackPath == "" {
				fallbackPath = dirPath
			}
		}
	}
	return fallbackPath
}

// positionDesktopIcon moves a newly saved Desktop file's icon to the exact
// dropped pixel (px, py) via IFolderView::SelectAndPositionItems.
func positionDesktopIcon(fullPath string, listViewHwnd uintptr, px, py int) {
	p16, err := syscall.UTF16PtrFromString(fullPath)
	if err != nil {
		return
	}
	fullPidl, _, _ := procILCreateFromPathW.Call(uintptr(unsafe.Pointer(p16)))
	if fullPidl == 0 {
		return
	}
	defer procILFree.Call(fullPidl)

	childPidl, _, _ := procILFindLastID.Call(fullPidl)
	if childPidl == 0 {
		return
	}

	var sw *comObj
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidShellWindows)),
		0,
		clsctxLocalServer|clsctxAll,
		uintptr(unsafe.Pointer(&iidIShellWindows)),
		uintptr(unsafe.Pointer(&sw)),
	)
	if int32(hr) < 0 || sw == nil {
		return
	}
	defer comRelease(sw)

	var empty1, empty2 comVariant
	var deskHwnd int32
	var disp *comObj
	// IShellWindows::FindWindowSW is vtable slot 15 (after OnNavigate=13, OnActivated=14).
	hrF, _, _ := syscall.SyscallN(
		comVtableMethod(sw, 15),
		sw.addr(),
		uintptr(unsafe.Pointer(&empty1)),
		uintptr(unsafe.Pointer(&empty2)),
		swcDesktop,
		uintptr(unsafe.Pointer(&deskHwnd)),
		swfoNeedDispatch,
		uintptr(unsafe.Pointer(&disp)),
	)
	if int32(hrF) < 0 || disp == nil {
		return
	}
	_, viewHwnd, fv, ok := folderViewFromDispatch(disp)
	comRelease(disp)
	if !ok {
		return
	}
	defer comRelease(fv)

	coordHwnd := viewHwnd
	if listViewHwnd != 0 {
		cls := windowClassName(listViewHwnd)
		if cls == "SysListView32" || cls == "SHELLDLL_DefView" {
			coordHwnd = listViewHwnd
		}
	}
	pt := winPoint{x: int32(px), y: int32(py)}
	if coordHwnd != 0 {
		procScreenToClient.Call(coordHwnd, uintptr(unsafe.Pointer(&pt)))
	}

	// Explorer ingests the newly created file item asynchronously; retry
	// SelectAndPositionItems until the desktop view knows childPidl (S_OK).
	for attempt := 0; attempt < 10; attempt++ {
		if attempt > 0 {
			pumpThreadMessages(45 * time.Millisecond)
		} else {
			pumpThreadMessages(25 * time.Millisecond)
		}
		hrPos, _, _ := syscall.SyscallN(
			comVtableMethod(fv, 16), // IFolderView::SelectAndPositionItems
			fv.addr(),
			1,
			uintptr(unsafe.Pointer(&childPidl)),
			uintptr(unsafe.Pointer(&pt)),
			svsiSelect|svsiPositionItem,
		)
		if int32(hrPos) >= 0 {
			break
		}
	}
}

// ---- Pure-Go COM IDropSource for OLE DoDragDrop ----

type goDropSourceVtbl struct {
	queryInterface    uintptr
	addRef            uintptr
	release           uintptr
	queryContinueDrag uintptr
	giveFeedback      uintptr
}

type goDropSource struct {
	vtbl       *goDropSourceVtbl
	calls      int32
	lastEffect uint32
	startedNs  int64
}

var (
	dropSourceOnce sync.Once
	dropSourceVtbl goDropSourceVtbl
)

func initDropSourceVtbl() {
	dropSourceOnce.Do(func() {
		dropSourceVtbl = goDropSourceVtbl{
			queryInterface: syscall.NewCallback(func(this *goDropSource, riid *winGUID, ppv **goDropSource) uintptr {
				if ppv == nil {
					return 0x80004003 // E_POINTER
				}
				if riid != nil && (*riid == iidIUnknown || *riid == iidIDropSource) {
					*ppv = this
					return 0
				}
				*ppv = nil
				return eNoInterface
			}),
			addRef:  syscall.NewCallback(func(this *goDropSource) uintptr { return 1 }),
			release: syscall.NewCallback(func(this *goDropSource) uintptr { return 1 }),
			queryContinueDrag: syscall.NewCallback(func(this *goDropSource, fEscape int32, grfKeyState uint32) uintptr {
				if fEscape != 0 {
					return dragdropSCancel
				}
				this.calls++
				if this.calls <= 2 {
					return 0 // S_OK: let DragEnter and at least one DragOver settle at (px, py)
				}
				// Allow multi-process browsers/WebView2/Electron up to 180ms for async DOM hit-testing.
				if this.lastEffect == 0 && this.calls < 14 && (time.Now().UnixNano()-this.startedNs) < int64(180*time.Millisecond) {
					return 0
				}
				return dragdropSDrop
			}),
			giveFeedback: syscall.NewCallback(func(this *goDropSource, dwEffect uint32) uintptr {
				this.lastEffect = dwEffect
				return dragdropSUseDefault
			}),
		}
	})
}

func pumpThreadMessages(dur time.Duration) {
	deadline := time.Now().Add(dur)
	var m winMsg
	for time.Now().Before(deadline) {
		for {
			has, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, pmRemove)
			if has == 0 {
				break
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
		time.Sleep(12 * time.Millisecond)
	}
}

// oleDropAtPoint constructs an authentic Windows Shell IDataObject for fullPath
// and performs a real Shell/OLE drag-and-drop onto the control at (px, py).
func oleDropAtPoint(fullPath string, rootHwnd uintptr, px, py int) bool {
	initDropSourceVtbl()
	p16, err := syscall.UTF16PtrFromString(fullPath)
	if err != nil {
		return false
	}
	pidl, _, _ := procILCreateFromPathW.Call(uintptr(unsafe.Pointer(p16)))
	if pidl == 0 {
		return false
	}
	defer procILFree.Call(pidl)

	var sia *comObj
	hrA, _, _ := procSHCreateShellItemArrayFromIDs.Call(
		1,
		uintptr(unsafe.Pointer(&pidl)),
		uintptr(unsafe.Pointer(&sia)),
	)
	if int32(hrA) < 0 || sia == nil {
		return false
	}
	defer comRelease(sia)

	// IShellItemArray::BindToHandler is slot 3
	var dataObj *comObj
	hrD, _, _ := syscall.SyscallN(
		comVtableMethod(sia, 3),
		sia.addr(),
		0,
		uintptr(unsafe.Pointer(&bhidDataObject)),
		uintptr(unsafe.Pointer(&iidIDataObject)),
		uintptr(unsafe.Pointer(&dataObj)),
	)
	if int32(hrD) < 0 || dataObj == nil {
		return false
	}
	defer comRelease(dataObj)

	if rootHwnd != 0 {
		procSetForegroundWindow.Call(rootHwnd)
	}
	procSetCursorPos.Call(uintptr(int32(px)), uintptr(int32(py)))
	time.Sleep(25 * time.Millisecond)

	tid, _, _ := procGetCurrentThreadId.Call()
	done := make(chan struct{})
	go func() {
		for i := 0; i < 18; i++ {
			select {
			case <-done:
				return
			case <-time.After(16 * time.Millisecond):
				procSetCursorPos.Call(uintptr(int32(px)), uintptr(int32(py)))
				procMouseEvent.Call(mouseeventfMove, 0, 0, 0, 0)
				procPostThreadMessageW.Call(tid, wmMouseMove, 0, 0)
			}
		}
	}()

	ds := &goDropSource{vtbl: &dropSourceVtbl, startedNs: time.Now().UnixNano()}
	var effect uint32
	var hrDrop uintptr
	if procSHDoDragDrop.Find() == nil {
		hrDrop, _, _ = procSHDoDragDrop.Call(
			0,
			dataObj.addr(),
			uintptr(unsafe.Pointer(ds)),
			dropEffectCopy|dropEffectMove|dropEffectLink,
			uintptr(unsafe.Pointer(&effect)),
		)
	} else {
		hrDrop, _, _ = procDoDragDrop.Call(
			dataObj.addr(),
			uintptr(unsafe.Pointer(ds)),
			dropEffectCopy|dropEffectMove|dropEffectLink,
			uintptr(unsafe.Pointer(&effect)),
		)
	}
	close(done)

	// Pump STA COM marshaling messages so async drop targets finish reading IDataObject.
	pumpThreadMessages(320 * time.Millisecond)
	runtime.KeepAlive(ds)
	return int32(hrDrop) == dragdropSDrop && (effect != 0 || ds.lastEffect != 0)
}

func tryFillFileDialogEdit(dialogHwnd uintptr, fullPath string) bool {
	u16, err := syscall.UTF16PtrFromString(fullPath)
	if err != nil {
		return false
	}
	editClass, _ := syscall.UTF16PtrFromString("Edit")
	comboExClass, _ := syscall.UTF16PtrFromString("ComboBoxEx32")
	comboClass, _ := syscall.UTF16PtrFromString("ComboBox")

	var editHwnd uintptr
	cbEx, _, _ := procFindWindowExW.Call(dialogHwnd, 0, uintptr(unsafe.Pointer(comboExClass)), 0)
	if cbEx != 0 {
		cb, _, _ := procFindWindowExW.Call(cbEx, 0, uintptr(unsafe.Pointer(comboClass)), 0)
		if cb != 0 {
			editHwnd, _, _ = procFindWindowExW.Call(cb, 0, uintptr(unsafe.Pointer(editClass)), 0)
		}
	}
	if editHwnd == 0 {
		return false
	}
	procSendMessageW.Call(editHwnd, wmSetText, 0, uintptr(unsafe.Pointer(u16)))
	ctrlID, _, _ := procGetDlgCtrlID.Call(editHwnd)
	parentHwnd, _, _ := procGetParent.Call(editHwnd)
	if parentHwnd != 0 {
		wParam := uintptr(uint16(ctrlID)) | (uintptr(enChange) << 16)
		procSendMessageW.Call(parentHwnd, wmCommand, wParam, editHwnd)
	}
	return true
}

func deliverDroppedFile(req FileDropRequest) (FileDropResult, error) {
	type outcome struct {
		res FileDropResult
		err error
	}
	ch := make(chan outcome, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hrInit, _, _ := procOleInitialize.Call(0)
		if int32(hrInit) >= 0 {
			defer procOleUninitialize.Call()
		}
		res, err := deliverOnSTAThread(req)
		ch <- outcome{res: res, err: err}
	}()
	out := <-ch
	return out.res, out.err
}

func belongsToSharedTarget(wt *windowsTarget, rootHwnd uintptr) bool {
	if wt == nil || rootHwnd == 0 {
		return false
	}
	if rootHwnd == wt.hwnd {
		return true
	}
	if rootOwner, _, _ := procGetAncestor.Call(rootHwnd, gaRootOwner); rootOwner == wt.hwnd {
		return true
	}
	if processID(rootHwnd) == processID(wt.hwnd) {
		if owner, _, _ := procGetWindow.Call(rootHwnd, gwOwner); owner != 0 {
			return true
		}
		if ex, _, _ := procGetWindowLongPtrW.Call(rootHwnd, gwlExStyle); ex&wsExToolWindow != 0 {
			return true
		}
	}
	return false
}

func deliverOnSTAThread(req FileDropRequest) (FileDropResult, error) {
	// Untargeted toolbar upload ("传文件…"): place in Downloads and copy file to clipboard.
	if !req.Targeted {
		destPath, finalName, err := MoveStagedFile(req.StagedPath, downloadsDir(), req.Name)
		if err != nil {
			return FileDropResult{}, err
		}
		notifyShellFileCreated(destPath)
		_ = setClipboardFiles([]string{destPath})
		return FileDropResult{
			Name:   finalName,
			Path:   destPath,
			Target: destPath,
			Mode:   "downloads",
		}, nil
	}

	// Enforce Single-Application Mode confinement BEFORE MapPointer so a minimized
	// shared window is restored before computing its target coordinates.
	if t := currentTarget(); t != nil {
		if wt, ok := t.(*windowsTarget); ok {
			if _, vis := wt.Rect(); !vis {
				if !wt.Focus() {
					return FileDropResult{}, ErrTargetUnavailable
				}
				time.Sleep(25 * time.Millisecond)
			} else if !wt.Foreground() {
				wt.Focus()
				time.Sleep(25 * time.Millisecond)
			}
		}
	}

	px, py := MapPointer(req.X, req.Y, virtualDesktopBounds())

	procSetCursorPos.Call(uintptr(int32(px)), uintptr(int32(py)))
	childHwnd := windowFromPoint(px, py)
	rootHwnd := ancestorRoot(childHwnd)

	if t := currentTarget(); t != nil {
		if wt, ok := t.(*windowsTarget); ok && !belongsToSharedTarget(wt, rootHwnd) {
			rootHwnd = wt.hwnd
			childHwnd = wt.hwnd
		}
	}

	rootClass := windowClassName(rootHwnd)

	// 1. Windows Desktop: drop directly onto Desktop (or hovered Desktop folder icon!)
	// and place the icon right at (px, py)!
	if currentTarget() == nil && isDesktopSurface(rootHwnd, childHwnd, rootClass) {
		desk := desktopDir()
		if sub := hitTestSubfolder(px, py, desk); sub != "" {
			destPath, finalName, err := MoveStagedFile(req.StagedPath, sub, req.Name)
			if err != nil {
				return FileDropResult{}, err
			}
			notifyShellFileCreated(destPath)
			return FileDropResult{Name: finalName, Path: destPath, Target: destPath, Mode: "desktop_subfolder"}, nil
		}
		destPath, finalName, err := MoveStagedFile(req.StagedPath, desk, req.Name)
		if err != nil {
			return FileDropResult{}, err
		}
		notifyShellFileCreated(destPath)
		positionDesktopIcon(destPath, childHwnd, px, py)
		return FileDropResult{Name: finalName, Path: destPath, Target: destPath, Mode: "desktop_position"}, nil
	}

	// 2. Open File Explorer Window (including Win11/2025 multi-tab Explorer, left nav tree & hovered subfolders!):
	if rootClass == "CabinetWClass" || rootClass == "ExploreWClass" {
		explorerDir := resolveExplorerFolder(rootHwnd, childHwnd)
		if windowClassName(childHwnd) == "SysTreeView32" {
			if treeDir := hitTestTreeFolder(px, py, explorerDir); treeDir != "" {
				destPath, finalName, err := MoveStagedFile(req.StagedPath, treeDir, req.Name)
				if err != nil {
					return FileDropResult{}, err
				}
				notifyShellFileCreated(destPath)
				return FileDropResult{Name: finalName, Path: destPath, Target: destPath, Mode: "explorer_tree"}, nil
			}
		}
		if explorerDir != "" {
			targetDir := explorerDir
			if sub := hitTestSubfolder(px, py, explorerDir); sub != "" {
				targetDir = sub
			}
			destPath, finalName, err := MoveStagedFile(req.StagedPath, targetDir, req.Name)
			if err != nil {
				return FileDropResult{}, err
			}
			notifyShellFileCreated(destPath)
			return FileDropResult{Name: finalName, Path: destPath, Target: destPath, Mode: "explorer_folder"}, nil
		}
	}

	// 3. Terminal / Console Windows (CMD, PowerShell, Windows Terminal):
	// save to Downloads; for Windows Terminal try native pane OLE drop first, else paste quoted path!
	if rootClass == "ConsoleWindowClass" || rootClass == "CASCADIA_HOSTING_WINDOW_CLASS" {
		destPath, finalName, err := MoveStagedFile(req.StagedPath, downloadsDir(), req.Name)
		if err != nil {
			return FileDropResult{}, err
		}
		notifyShellFileCreated(destPath)
		if rootClass == "CASCADIA_HOSTING_WINDOW_CLASS" && oleDropAtPoint(destPath, rootHwnd, px, py) {
			return FileDropResult{
				Name:   finalName,
				Path:   destPath,
				Target: destPath + "（已拖入目标终端窗格）",
				Mode:   "terminal_drop",
			}, nil
		}
		if rootHwnd != 0 {
			procSetForegroundWindow.Call(rootHwnd)
			time.Sleep(30 * time.Millisecond)
		}
		sendUnicode(`"` + destPath + `" `)
		return FileDropResult{
			Name:   finalName,
			Path:   destPath,
			Target: destPath + "（已填入终端命令行）",
			Mode:   "terminal_path",
		}, nil
	}

	// 4. General Application Window or File Open Dialog (#32770):
	destPath, finalName, err := MoveStagedFile(req.StagedPath, downloadsDir(), req.Name)
	if err != nil {
		return FileDropResult{}, err
	}
	notifyShellFileCreated(destPath)

	if rootClass == "#32770" && tryFillFileDialogEdit(rootHwnd, destPath) {
		return FileDropResult{
			Name:   finalName,
			Path:   destPath,
			Target: "文件对话框 ← " + destPath,
			Mode:   "file_dialog",
		}, nil
	}

	winLabel := strings.TrimSpace(windowTitle(rootHwnd))
	if oleDropAtPoint(destPath, rootHwnd, px, py) {
		targetDesc := destPath
		if winLabel != "" {
			targetDesc = "「" + winLabel + "」 ← " + destPath
		}
		return FileDropResult{Name: finalName, Path: destPath, Target: targetDesc, Mode: "app_drop"}, nil
	}

	// Fallback when target window has no drop target: place file on clipboard ready for Ctrl+V.
	_ = setClipboardFiles([]string{destPath})
	return FileDropResult{
		Name:   finalName,
		Path:   destPath,
		Target: destPath + "（已放入系统剪贴板，可按 Ctrl+V 粘贴）",
		Mode:   "downloads_clip",
	}, nil
}
