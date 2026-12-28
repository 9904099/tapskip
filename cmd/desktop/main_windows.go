package main

import (
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"tapskip.local/client/internal/native"
	"tapskip.local/client/internal/padrelay"
)

//go:embed ui
var uiFiles embed.FS

// version is set with -ldflags "-X main.version=…" by the Makefile.
var version = "2.0.0-dev"

// Desktop is bound into the Wails window. It owns the PadRelay session and the
// optional host (being-controlled) connection; the window only sees summaries.
type Desktop struct {
	ctx              context.Context
	mu               sync.Mutex
	closed           bool
	padrelay         *padrelay.Client
	host             *padrelay.Host
	windowHandle     uint64
	clipMu           sync.Mutex
	allowedClipFiles map[string]int64
}

// ClipboardFileInfo summarizes one file currently copied on the local OS clipboard.
type ClipboardFileInfo struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// ClipboardSnapshot reports local OS clipboard changes (text or copied files).
type ClipboardSnapshot struct {
	Seq       uint32              `json:"seq"`
	Unchanged bool                `json:"unchanged"`
	Text      string              `json:"text"`
	Files     []ClipboardFileInfo `json:"files,omitempty"`
}

// PadRelayView is the non-secret state exposed to the PC client window.
// LocalID is this PC's device id, so the list can mark it as "本机".
type PadRelayView struct {
	Username string            `json:"username"`
	Server   string            `json:"server"`
	LocalID  string            `json:"localId"`
	Devices  []padrelay.Device `json:"devices"`
}

// PadRelayRestoreView reports whether a persisted local session was restored on startup.
type PadRelayRestoreView struct {
	Restored       bool         `json:"restored"`
	AutoHostScreen bool         `json:"autoHostScreen"`
	View           PadRelayView `json:"view"`
}

type persistedSession struct {
	Server         string `json:"server"`
	Username       string `json:"username"`
	Session        string `json:"session"`
	AutoHostScreen bool   `json:"autoHostScreen,omitempty"`
}

func sessionStorePath() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "TapSkip", "session.json")
}

func writePersistedSession(server, username, session string) {
	p := sessionStorePath()
	if p == "" || server == "" || session == "" {
		return
	}
	var existing persistedSession
	if raw, err := os.ReadFile(p); err == nil {
		_ = json.Unmarshal(raw, &existing)
	}
	next := persistedSession{
		Server:         server,
		Username:       username,
		Session:        session,
		AutoHostScreen: existing.AutoHostScreen,
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return
	}
	if raw, err := json.Marshal(next); err == nil {
		_ = os.WriteFile(p, raw, 0o600)
	}
}

func clearPersistedSession() {
	if p := sessionStorePath(); p != "" {
		_ = os.Remove(p)
	}
}

// HostStartRequest describes the screen the user shared. Width/Height are the
// encoded size; CaptureWidth/CaptureHeight the native resolution used to find
// the shared monitor. Confirm requires local approval for every session.
type HostStartRequest struct {
	Width         int  `json:"width"`
	Height        int  `json:"height"`
	H264          bool `json:"h264"`
	CaptureWidth  int  `json:"captureWidth"`
	CaptureHeight int  `json:"captureHeight"`
	Confirm       bool `json:"confirm"`
	// Window is the native handle of the shared application window
	// (0 = whole screen). Input is then confined to that window.
	Window uint64 `json:"window"`
}

// WindowMatch tells the window which application window it just captured.
type WindowMatch struct {
	Window     native.WindowInfo   `json:"window"`
	Exact      bool                `json:"exact"`
	Candidates []native.WindowInfo `json:"candidates"`
}

// PadRelayHostView is the device identity returned when this PC is published.
type PadRelayHostView struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	H264         bool   `json:"h264"`
	Confirm      bool   `json:"confirm"`
	Monitor      string `json:"monitor"`
	MonitorExact bool   `json:"monitorExact"`
	WindowMode   bool   `json:"windowMode"`
}

func (d *Desktop) startup(ctx context.Context) {
	d.mu.Lock()
	d.ctx = ctx
	d.mu.Unlock()
}

// emitHost forwards relay requests to the window (see ui/launcher.js).
func (d *Desktop) emitHost(host *padrelay.Host, signal padrelay.HostSignal) {
	d.mu.Lock()
	ctx := d.ctx
	if signal.Type == padrelay.SignalClosed && d.host == host {
		d.host = nil
		d.clearHostTargetLocked()
	}
	d.mu.Unlock()
	if ctx == nil {
		return
	}
	if signal.Type == padrelay.SignalStart && !signal.Allowed {
		// Someone asks for this screen: bring the window up for the decision.
		runtime.WindowUnminimise(ctx)
		runtime.WindowShow(ctx)
	}
	runtime.EventsEmit(ctx, hostEvent, signal)
}

// Version returns the client version (set at build time).
func (d *Desktop) Version() string { return version }

func (d *Desktop) shutdown(context.Context) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
	d.stopHostLocked()
}

func (d *Desktop) clearHostTargetLocked() {
	d.windowHandle = 0
	native.SetPointerArea(native.Rect{})
	native.SetWindowTarget(nil)
	native.ReleaseWindowCapture()
}

func (d *Desktop) stopHostLocked() {
	d.clearHostTargetLocked()
	if d.host != nil {
		if err := d.host.Stop(); err != nil {
			log.Print(err)
		}
		d.host = nil
	}
}

// PadRelayLogin authenticates against a PadRelay 1.x relay and returns the
// account's online devices. The session stays in the Go process; the window
// only receives the safe device summaries.
func (d *Desktop) PadRelayLogin(server, username, password string) (PadRelayView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return PadRelayView{}, errors.New("客户端已关闭")
	}
	d.stopHostLocked()
	client, err := padrelay.New(server)
	if err != nil {
		return PadRelayView{}, err
	}
	if err = client.Login(context.Background(), username, password); err != nil {
		return PadRelayView{}, err
	}
	devices, err := client.Devices(context.Background())
	if err != nil {
		return PadRelayView{}, err
	}
	d.padrelay = client
	writePersistedSession(client.Server(), client.Username(), client.Session())
	localID, _ := desktopHostIdentity()
	return PadRelayView{Username: client.Username(), Server: client.Server(), LocalID: localID, Devices: devices}, nil
}

// PadRelayTryRestore restores a previously saved session token on client startup.
func (d *Desktop) PadRelayTryRestore() PadRelayRestoreView {
	p := sessionStorePath()
	if p == "" {
		return PadRelayRestoreView{}
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return PadRelayRestoreView{}
	}
	var saved persistedSession
	if json.Unmarshal(raw, &saved) != nil || saved.Server == "" || saved.Session == "" {
		return PadRelayRestoreView{}
	}
	view, err := d.PadRelayResume(saved.Server, saved.Username, saved.Session)
	if err != nil {
		return PadRelayRestoreView{}
	}
	return PadRelayRestoreView{
		Restored:       true,
		AutoHostScreen: saved.AutoHostScreen,
		View:           view,
	}
}

// PadRelayResume restores an active PadRelay session token and returns online devices.
func (d *Desktop) PadRelayResume(server, username, session string) (PadRelayView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return PadRelayView{}, errors.New("客户端已关闭")
	}
	d.stopHostLocked()
	client, err := padrelay.New(server)
	if err != nil {
		return PadRelayView{}, err
	}
	devices, err := client.Resume(context.Background(), username, session)
	if err != nil {
		return PadRelayView{}, err
	}
	d.padrelay = client
	localID, _ := desktopHostIdentity()
	return PadRelayView{Username: client.Username(), Server: client.Server(), LocalID: localID, Devices: devices}, nil
}

// PadRelayDevices refreshes the device list for the current PadRelay session.
func (d *Desktop) PadRelayDevices() (PadRelayView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return PadRelayView{}, errors.New("客户端已关闭")
	}
	if d.padrelay == nil {
		return PadRelayView{}, errors.New("请先登录中继服务器")
	}
	devices, err := d.padrelay.Devices(context.Background())
	if err != nil {
		return PadRelayView{}, err
	}
	localID, _ := desktopHostIdentity()
	return PadRelayView{Username: d.padrelay.Username(), Server: d.padrelay.Server(), LocalID: localID, Devices: devices}, nil
}

// PadRelayConsole returns the PadRelay web console address for one device. The
// old relay exchanges ?s= for its own cookie before serving the console.
func (d *Desktop) PadRelayConsole(deviceID string, snapshot bool) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return "", errors.New("客户端已关闭")
	}
	if d.padrelay == nil {
		return "", errors.New("请先登录中继服务器")
	}
	if snapshot {
		return d.padrelay.ConsoleSnapshotURL(deviceID)
	}
	return d.padrelay.ConsoleURL(deviceID)
}

// PadRelaySnapshot returns a live JPEG/PNG preview data URL for a device card
// without holding d.mu across the network request.
func (d *Desktop) PadRelaySnapshot(deviceID string) (string, error) {
	d.mu.Lock()
	if d.closed || d.padrelay == nil {
		d.mu.Unlock()
		return "", errors.New("请先登录中继服务器")
	}
	server := d.padrelay.Server()
	session := d.padrelay.Session()
	d.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	return padrelay.FetchSnapshotDataURL(ctx, server, session, deviceID)
}

// PadRelayHostStart registers this PC as a PadRelay 1.x device for the screen
// the user just shared, and limits remote pointer input to that monitor.
func (d *Desktop) PadRelayHostStart(req HostStartRequest) (PadRelayHostView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return PadRelayHostView{}, errors.New("客户端已关闭")
	}
	if d.padrelay == nil {
		return PadRelayHostView{}, errors.New("请先登录中继服务器")
	}
	if req.Width <= 0 || req.Height <= 0 || req.Width > 16384 || req.Height > 16384 {
		return PadRelayHostView{}, errors.New("被控画面尺寸无效")
	}
	d.stopHostLocked()
	view := PadRelayHostView{Width: req.Width, Height: req.Height, H264: req.H264, Confirm: req.Confirm}
	if req.Window != 0 {
		target, err := native.NewWindowTarget(req.Window)
		if err != nil {
			return PadRelayHostView{}, err
		}
		d.windowHandle = req.Window
		native.SetPointerArea(native.Rect{})
		native.SetWindowTarget(target)
		view.WindowMode, view.MonitorExact = true, true
		view.Monitor = "应用 " + windowLabel(req.Window)
	} else {
		view.Monitor, view.MonitorExact = selectMonitor(req.CaptureWidth, req.CaptureHeight)
	}
	view.ID, view.Name = desktopHostIdentity()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	// Signals keep their relay order (start before stop) on one emitter goroutine.
	signals := make(chan padrelay.HostSignal, 64)
	host, err := d.padrelay.StartHost(ctx, padrelay.HostOptions{
		ID: view.ID, Name: view.Name, Width: req.Width, Height: req.Height, H264: req.H264,
		AutoAllow: !req.Confirm,
		OnSignal:  func(signal padrelay.HostSignal) { signals <- signal },
	})
	if err != nil {
		d.clearHostTargetLocked()
		return PadRelayHostView{}, err
	}
	d.host = host
	go func() {
		for {
			select {
			case signal := <-signals:
				d.emitHost(host, signal)
			case <-host.Done():
				for {
					select {
					case signal := <-signals:
						d.emitHost(host, signal)
					default:
						return
					}
				}
			}
		}
	}()
	return view, nil
}

// selectMonitor finds the shared monitor by resolution and sets the pointer
// area. It returns a label for the window and whether the match was unique.
func selectMonitor(width, height int) (string, bool) {
	monitors, err := native.Monitors()
	if err != nil || len(monitors) == 0 {
		native.SetPointerArea(native.Rect{})
		return "整个桌面", false
	}
	if len(monitors) == 1 {
		native.SetPointerArea(monitors[0].Rect)
		return monitors[0].String(), true
	}
	m, found, unique := native.MatchMonitor(monitors, width, height)
	if !found {
		native.SetPointerArea(native.Rect{})
		return "整个桌面（未找到与共享画面同分辨率的显示器）", false
	}
	native.SetPointerArea(m.Rect)
	return m.String(), unique
}

// windowLabel names a window by title and process for the host status line.
func windowLabel(handle uint64) string {
	windows, _ := native.ListWindows()
	for _, w := range windows {
		if w.Handle == handle {
			if w.Process != "" {
				return "「" + w.Title + "」（" + w.Process + "）"
			}
			return "「" + w.Title + "」"
		}
	}
	if info, err := native.PrepareWindow(handle); err == nil && info.Title != "" {
		if info.Process != "" {
			return "「" + info.Title + "」（" + info.Process + "）"
		}
		return "「" + info.Title + "」"
	}
	return "（已选择）"
}

// HostWindows lists application windows that can be shared.
func (d *Desktop) HostWindows() ([]native.WindowInfo, error) {
	return native.ListWindows()
}

// PrepareHostWindow validates and restores (if minimized) a directly chosen
// application window before starting single-application hosting.
func (d *Desktop) PrepareHostWindow(handle uint64) (native.WindowInfo, error) {
	if handle == 0 {
		return native.WindowInfo{}, errors.New("请先选择要被控的应用窗口")
	}
	return native.PrepareWindow(handle)
}

// serveInternal delivers raw BGRA window frames directly in-process to WebView2
// without Base64 JSON serialization overhead.
func (d *Desktop) serveInternal(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || r.URL.Path != "/__tapskip/window-frame" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	d.mu.Lock()
	handle := d.windowHandle
	closed := d.closed
	hasHost := d.host != nil
	d.mu.Unlock()
	if closed || !hasHost || handle == 0 {
		w.WriteHeader(http.StatusGone)
		return
	}
	maxEdge := 1920
	if raw := r.URL.Query().Get("max"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			maxEdge = parsed
		}
	}
	bgra, outW, outH, rawW, rawH, err := native.CaptureWindowBGRA(handle, maxEdge)
	if err != nil {
		switch {
		case errors.Is(err, native.ErrWindowClosed):
			w.WriteHeader(http.StatusGone)
		case errors.Is(err, native.ErrTargetUnavailable):
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Frame-Width", strconv.Itoa(outW))
	h.Set("X-Frame-Height", strconv.Itoa(outH))
	h.Set("X-Raw-Width", strconv.Itoa(rawW))
	h.Set("X-Raw-Height", strconv.Itoa(rawH))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(bgra)
}

// MatchSharedWindow identifies the window picked in the system share dialog
// from the capture track label and size (see native.MatchWindow).
func (d *Desktop) MatchSharedWindow(label string, width, height int) (WindowMatch, error) {
	windows, err := native.ListWindows()
	if err != nil {
		return WindowMatch{}, err
	}
	w, exact, candidates := native.MatchWindow(windows, label, width, height)
	return WindowMatch{Window: w, Exact: exact, Candidates: candidates}, nil
}

// PadRelayHostAllow records the local decision for the current session.
func (d *Desktop) PadRelayHostAllow(allow bool) error {
	d.mu.Lock()
	host := d.host
	d.mu.Unlock()
	if host == nil {
		return errors.New("被控未开启")
	}
	return host.Allow(allow)
}

// PadRelayHostVideo publishes one H.264 Annex B access unit (base64).
func (d *Desktop) PadRelayHostVideo(data string) error {
	d.mu.Lock()
	host := d.host
	closed := d.closed
	d.mu.Unlock()
	if closed || host == nil {
		return errors.New("被控未开启")
	}
	return host.SendVideoBase64(data)
}

// PadRelayHostMeta announces a new capture size after a quality change.
func (d *Desktop) PadRelayHostMeta(width, height int) error {
	d.mu.Lock()
	host := d.host
	d.mu.Unlock()
	if host == nil {
		return errors.New("被控未开启")
	}
	return host.SendMeta(width, height)
}

// PadRelayHostSnapshot publishes one JPEG snapshot from the selected screen.
func (d *Desktop) PadRelayHostSnapshot(data string) error {
	d.mu.Lock()
	host := d.host
	closed := d.closed
	d.mu.Unlock()
	if closed || host == nil {
		return errors.New("被控未开启")
	}
	return host.SendSnapshotBase64(data)
}

// PadRelayHostStop closes the device channel and releases held input.
func (d *Desktop) PadRelayHostStop() error {
	d.mu.Lock()
	host := d.host
	d.host = nil
	d.clearHostTargetLocked()
	d.mu.Unlock()
	if host == nil {
		return nil
	}
	return host.Stop()
}

// GetClipboardText reads plain text from the local Windows clipboard so the
// embedded controller iframe can sync clipboard content without cross-origin
// browser permission prompts.
func (d *Desktop) GetClipboardText() (string, error) {
	return native.GetClipboardText()
}

// SetClipboardText writes plain text from the remote device into the local
// Windows clipboard.
func (d *Desktop) SetClipboardText(text string) error {
	return native.SetClipboardText(text)
}

// GetClipboardSnapshot performs low-overhead OS clipboard change detection and
// returns either plain text or copied file descriptors (CF_HDROP).
func (d *Desktop) GetClipboardSnapshot(lastSeq uint32) (ClipboardSnapshot, error) {
	seq := native.ClipboardSeq()
	if lastSeq != 0 && seq == lastSeq {
		return ClipboardSnapshot{Seq: seq, Unchanged: true}, nil
	}
	paths, _ := native.GetClipboardFiles()
	if len(paths) > 0 {
		allowed := make(map[string]int64, len(paths))
		var list []ClipboardFileInfo
		const maxFile = 512 << 20
		for _, p := range paths {
			clean := filepath.Clean(p)
			st, err := os.Stat(clean)
			if err != nil || st.IsDir() || st.Size() < 0 || st.Size() > maxFile {
				continue
			}
			allowed[clean] = st.Size()
			list = append(list, ClipboardFileInfo{
				Name: filepath.Base(clean),
				Path: clean,
				Size: st.Size(),
			})
		}
		d.clipMu.Lock()
		d.allowedClipFiles = allowed
		d.clipMu.Unlock()
		if len(list) > 0 {
			return ClipboardSnapshot{Seq: seq, Files: list}, nil
		}
	}
	txt, err := native.GetClipboardText()
	if err != nil {
		return ClipboardSnapshot{Seq: seq}, err
	}
	return ClipboardSnapshot{Seq: seq, Text: txt}, nil
}

// ReadClipboardFileChunk reads a base64 chunk of a file that the user explicitly
// copied onto the local OS clipboard.
func (d *Desktop) ReadClipboardFileChunk(path string, offset, length int64) (string, error) {
	clean := filepath.Clean(path)
	d.clipMu.Lock()
	maxSize, ok := d.allowedClipFiles[clean]
	d.clipMu.Unlock()
	if !ok {
		return "", errors.New("文件不在当前剪贴板授权列表中")
	}
	if offset < 0 || length <= 0 || length > (2<<20) || offset > maxSize {
		return "", errors.New("文件分片范围无效")
	}
	f, err := os.Open(clean)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return "", err
		}
	}
	buf := make([]byte, length)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(buf[:n]), nil
}

// PadRelayLogout ends the PadRelay 1.x session and clears local state.
func (d *Desktop) PadRelayLogout() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return errors.New("客户端已关闭")
	}
	d.clipMu.Lock()
	d.allowedClipFiles = nil
	d.clipMu.Unlock()
	clearPersistedSession()
	if d.padrelay == nil {
		return nil
	}
	d.stopHostLocked()
	err := d.padrelay.Logout(context.Background())
	d.padrelay = nil
	return err
}

func main() {
	ui, err := fs.Sub(uiFiles, "ui")
	if err != nil {
		log.Fatal(err)
	}
	native.AllowElevatedFileDrop()
	keepCaptureAwake()
	d := &Desktop{}
	err = wails.Run(&options.App{
		Title: "TapSkip", Width: 1180, Height: 800, MinWidth: 940, MinHeight: 620,
		BackgroundColour: options.NewRGB(245, 248, 250),
		AssetServer:      &assetserver.Options{Assets: ui, Handler: http.HandlerFunc(d.serveInternal)},
		Bind:             []interface{}{d}, OnStartup: d.startup, OnShutdown: d.shutdown,
	})
	if err != nil {
		d.shutdown(context.Background())
		log.Fatal(err)
	}
}
