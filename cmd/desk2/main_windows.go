//go:build tapskipweb

package main

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"golang.org/x/sys/windows"
	"tapskip.local/client/internal/deskbridge"
	"tapskip.local/client/internal/hostapp"
	"tapskip.local/client/internal/padrelayclient"
	"tapskip.local/client/internal/relay"
)

//go:embed launcher
var launcher embed.FS

//go:embed webdist/index.html webdist/assets
var workbench embed.FS

type Desktop struct {
	mu       sync.Mutex
	closed   bool
	server   *hostapp.Server
	dir      string
	bridge   *deskbridge.Bridge
	upstream string
	padrelay *padrelayclient.Client
	host     *padrelayclient.Host
}

// PadRelayView is the non-secret state exposed to the PC client window.
type PadRelayView struct {
	Username string                  `json:"username"`
	Server   string                  `json:"server"`
	Devices  []padrelayclient.Device `json:"devices"`
}

// PadRelayHostView is the device identity returned when this PC is published.
type PadRelayHostView struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

func (d *Desktop) shutdown(context.Context) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
	d.stopHostLocked()
	d.stopLocal()
	d.stopBridge()
}

func (d *Desktop) stopHostLocked() {
	if d.host != nil {
		if err := d.host.Stop(); err != nil {
			log.Print(err)
		}
		d.host = nil
	}
}

func (d *Desktop) stopBridge() {
	if d.bridge != nil {
		if err := d.bridge.Close(); err != nil {
			log.Print(err)
		}
		d.bridge = nil
		d.upstream = ""
	}
}

func (d *Desktop) stopLocal() {
	if d.server != nil {
		if err := d.server.Close(); err != nil {
			log.Print(err)
		}
		d.server = nil
	}
	if d.dir != "" {
		if err := os.RemoveAll(d.dir); err != nil {
			log.Print(err)
		}
		d.dir = ""
	}
}

func (d *Desktop) ensureLocalLocked() (bool, error) {
	if d.server != nil {
		select {
		case <-d.server.Done:
			d.stopLocal()
		default:
			return false, nil
		}
	}
	if d.server != nil {
		return false, nil
	}
	dir, err := os.MkdirTemp("", "TapSkip-Local-")
	if err != nil {
		return false, errors.New("创建临时目录失败，请检查可用空间。")
	}
	d.dir = dir
	_ = os.Setenv("TAPSKIP_NATIVE_INPUT", "1")
	d.server, err = hostapp.Start(hostapp.Config{Listen: hostapp.Loopback, Data: dir, Signup: true}, workbench, relay.New)
	if err != nil {
		d.stopLocal()
		return false, errors.New("启动本机服务失败，请检查临时目录和本机网络。")
	}
	return true, nil
}

func (d *Desktop) ensureBridgeLocked(address string) error {
	if d.bridge != nil && d.upstream == address {
		return nil
	}
	d.stopBridge()
	bridge, err := deskbridge.Start(address, workbench)
	if err != nil {
		return errors.New("连接中继服务器失败，请检查地址、证书或网络。")
	}
	d.bridge = bridge
	d.upstream = address
	return nil
}

// Only the embedded local launcher has this bridge. The remote workspace
// opens separately and cannot launch applications through these bindings.
func (d *Desktop) OpenAssistant(choice string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return errors.New("启动器已关闭")
	}
	return systemHandoff(choice, func(name string) error {
		item, err := windows.UTF16PtrFromString(name)
		if err != nil {
			return err
		}
		return windows.ShellExecute(0, nil, item, nil, nil, windows.SW_SHOWNORMAL)
	})
}

func (d *Desktop) Open(raw, mode string, local bool) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed || (mode != "edge" && mode != "default") {
		return "", errors.New("请重新选择打开方式。")
	}
	started := false
	if local {
		var err error
		started, err = d.ensureLocalLocked()
		if err != nil {
			return "", err
		}
		raw = d.server.URL
	}
	address, err := siteAddress(raw)
	if err == nil && !local {
		if err = d.ensureBridgeLocked(address); err == nil {
			address = d.bridge.URL
		}
	}
	if err == nil {
		err = launch(address, mode)
	}
	if err != nil && started {
		d.stopLocal()
	}
	return address, err
}

// ConnectInApp starts the local workbench bridge and returns its loopback URL.
// The launcher navigates the same Wails window to that URL, so the EXE remains
// the client for both controlling other devices and allowing itself to be
// controlled. Local mode also goes through the bridge so canHostInput is
// advertised and the host can receive system input.
func (d *Desktop) ConnectInApp(raw string, local bool) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return "", errors.New("客户端已关闭")
	}
	started := false
	if local {
		var err error
		started, err = d.ensureLocalLocked()
		if err != nil {
			return "", err
		}
		raw = d.server.URL
	} else if d.server != nil {
		d.stopLocal()
	}
	address, err := siteAddress(raw)
	if err != nil {
		if started {
			d.stopLocal()
		}
		return "", err
	}
	if err = d.ensureBridgeLocked(address); err != nil {
		if started {
			d.stopLocal()
		}
		return "", err
	}
	return d.bridge.URL, nil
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
	client, err := padrelayclient.New(server)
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
	d.stopLocal()
	d.stopBridge()
	d.padrelay = client
	return PadRelayView{Username: client.Username(), Server: client.Server(), Devices: devices}, nil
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
	return PadRelayView{Username: d.padrelay.Username(), Server: d.padrelay.Server(), Devices: devices}, nil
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

func desktopHostIdentity() (string, string) {
	name, err := os.Hostname()
	if err != nil || strings.TrimSpace(name) == "" {
		name = "windows-pc"
	}
	name = strings.TrimSpace(name)
	var id strings.Builder
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' || r == '.' {
			id.WriteRune(r)
		} else {
			id.WriteByte('-')
		}
	}
	clean := "pc-" + id.String()
	if len(clean) > 64 {
		clean = clean[:64]
	}
	return clean, name
}

// PadRelayHostStart registers this PC as a PadRelay 1.x device. The caller has
// already selected a screen and supplies the capture dimensions.
func (d *Desktop) PadRelayHostStart(width, height int) (PadRelayHostView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return PadRelayHostView{}, errors.New("客户端已关闭")
	}
	if d.padrelay == nil {
		return PadRelayHostView{}, errors.New("请先登录中继服务器")
	}
	if width <= 0 || height <= 0 || width > 16384 || height > 16384 {
		return PadRelayHostView{}, errors.New("被控画面尺寸无效")
	}
	d.stopHostLocked()
	id, name := desktopHostIdentity()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	host, err := d.padrelay.StartHost(ctx, padrelayclient.HostOptions{
		ID: id, Name: name, Width: width, Height: height,
	})
	if err != nil {
		return PadRelayHostView{}, err
	}
	d.host = host
	return PadRelayHostView{ID: id, Name: name, Width: width, Height: height}, nil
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
	d.mu.Unlock()
	if host == nil {
		return nil
	}
	return host.Stop()
}

// PadRelayLogout ends the PadRelay 1.x session and clears local state.
func (d *Desktop) PadRelayLogout() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return errors.New("客户端已关闭")
	}
	if d.padrelay == nil {
		return nil
	}
	d.stopHostLocked()
	err := d.padrelay.Logout(context.Background())
	d.padrelay = nil
	return err
}

func launch(address, mode string) error {
	if mode == "default" {
		target, err := windows.UTF16PtrFromString(address)
		if err != nil || windows.ShellExecute(0, nil, target, nil, nil, windows.SW_SHOWNORMAL) != nil {
			return errors.New("启动失败，请检查 Windows 默认浏览器设置。")
		}
		return nil
	}
	// Only use the system installation in a known Program Files location.
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_ProgramFilesX86, windows.FOLDERID_ProgramFilesX64} {
		root, err := windows.KnownFolderPath(id, 0)
		if err != nil {
			continue
		}
		bin := filepath.Join(root, "Microsoft", "Edge", "Application", "msedge.exe")
		cmd := exec.Command(bin, "--app="+address)
		if cmd.Start() == nil {
			go cmd.Wait()
			return nil
		}
	}
	return errors.New("未能启动系统安装的 Edge，请选择默认浏览器后重试。")
}

func main() {
	ui, err := fs.Sub(launcher, "launcher")
	if err != nil {
		log.Fatal(err)
	}
	d := &Desktop{}
	err = wails.Run(&options.App{
		Title: "TapSkip", Width: 1180, Height: 800, MinWidth: 940, MinHeight: 620,
		BackgroundColour: options.NewRGB(245, 248, 250),
		AssetServer:      &assetserver.Options{Assets: ui},
		Bind:             []interface{}{d}, OnShutdown: d.shutdown,
	})
	if err != nil {
		d.shutdown(context.Background())
		log.Fatal(err)
	}
}
