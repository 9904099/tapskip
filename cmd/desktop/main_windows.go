package main

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"log"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"tapskip.local/client/internal/padrelay"
)

//go:embed ui
var uiFiles embed.FS

// Desktop is bound into the Wails window. It owns the PadRelay session and the
// optional host (being-controlled) connection; the window only sees summaries.
type Desktop struct {
	ctx      context.Context
	mu       sync.Mutex
	closed   bool
	padrelay *padrelay.Client
	host     *padrelay.Host
}

// PadRelayView is the non-secret state exposed to the PC client window.
type PadRelayView struct {
	Username string            `json:"username"`
	Server   string            `json:"server"`
	Devices  []padrelay.Device `json:"devices"`
}

// PadRelayHostView is the device identity returned when this PC is published.
type PadRelayHostView struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	H264   bool   `json:"h264"`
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
	}
	d.mu.Unlock()
	if ctx != nil {
		runtime.EventsEmit(ctx, hostEvent, signal)
	}
}

func (d *Desktop) shutdown(context.Context) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
	d.stopHostLocked()
}

func (d *Desktop) stopHostLocked() {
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

// PadRelayHostStart registers this PC as a PadRelay 1.x device. The caller has
// already selected a screen and supplies the capture dimensions; h264 is true
// when the window can encode H.264 with WebCodecs.
func (d *Desktop) PadRelayHostStart(width, height int, h264 bool) (PadRelayHostView, error) {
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
	// Signals keep their relay order (start before stop) on one emitter goroutine.
	signals := make(chan padrelay.HostSignal, 64)
	host, err := d.padrelay.StartHost(ctx, padrelay.HostOptions{
		ID: id, Name: name, Width: width, Height: height, H264: h264,
		OnSignal: func(signal padrelay.HostSignal) { signals <- signal },
	})
	if err != nil {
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
	return PadRelayHostView{ID: id, Name: name, Width: width, Height: height, H264: h264}, nil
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

func main() {
	ui, err := fs.Sub(uiFiles, "ui")
	if err != nil {
		log.Fatal(err)
	}
	keepCaptureAwake()
	d := &Desktop{}
	err = wails.Run(&options.App{
		Title: "TapSkip", Width: 1180, Height: 800, MinWidth: 940, MinHeight: 620,
		BackgroundColour: options.NewRGB(245, 248, 250),
		AssetServer:      &assetserver.Options{Assets: ui},
		Bind:             []interface{}{d}, OnStartup: d.startup, OnShutdown: d.shutdown,
	})
	if err != nil {
		d.shutdown(context.Background())
		log.Fatal(err)
	}
}
