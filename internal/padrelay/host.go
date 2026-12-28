package padrelay

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"tapskip.local/client/internal/native"
)

const (
	maxSnapshotBytes = 8 << 20
	// maxAccessUnit matches the PadRelay 1.x relay limit for one H.264 access unit.
	maxAccessUnit     = 4 << 20
	heartbeatInterval = 10 * time.Second
	writeTimeout      = 10 * time.Second
)

// Host signal types delivered to HostOptions.OnSignal.
const (
	SignalStart    = "start"    // a viewer attached: begin capture/encoding
	SignalStop     = "stop"     // the last viewer left: stop encoding
	SignalKeyframe = "keyframe" // emit an IDR as soon as possible
	SignalQuality  = "quality"  // Level/Max changed
	SignalSnapshot = "snapshot" // send a fresh JPEG snapshot
	SignalClosed   = "closed"   // the device channel ended without Stop
)

// HostSignal is a relay request for the capture/encoder side (the window).
// Allowed reports whether the current session may see the screen and send
// input; with confirmation enabled it stays false until Allow(true).
type HostSignal struct {
	Type     string `json:"type"`
	Watching bool   `json:"watching"`
	Allowed  bool   `json:"allowed"`
	Level    string `json:"level,omitempty"`
	Max      int    `json:"max,omitempty"`
	Error    string `json:"error,omitempty"`
}

// HostOptions describes the PC device published to a PadRelay 1.x relay.
type HostOptions struct {
	ID     string
	Name   string
	Width  int
	Height int
	// H264 declares the h264 and h264-au capabilities: the caller sends one
	// complete Annex B access unit per SendVideo call, with SPS/PPS before
	// every IDR. Without it the relay console uses the JPEG snapshot mode.
	H264 bool
	// AutoAllow skips the per-session local confirmation (unattended use).
	// Otherwise every start leaves input blocked until Allow(true).
	AutoAllow bool
	// OnSignal receives viewer and encoder requests. It runs on the connection
	// goroutine and must return quickly.
	OnSignal func(HostSignal)
}

// Host is a registered PadRelay device connection. It publishes video or JPEG
// snapshots and applies old control messages through TapSkip's native input.
type Host struct {
	conn           *websocket.Conn
	onSignal       func(HostSignal)
	h264           bool
	autoAllow      bool
	allowed        bool
	dropped        int
	writeMu        sync.Mutex
	mu             sync.Mutex
	closed         bool
	stopped        bool
	watching       bool
	lastSnap       string
	done           chan struct{}
	closeOnce      sync.Once
	transferMu     sync.Mutex
	files          map[string]*incomingFile
	stageDir       string
	lastClipSeq    uint32
	lastSyncedClip string
	deliverCh      chan queuedDelivery
}

// Capabilities returns the PadRelay caps announced for these options.
func (o HostOptions) Capabilities() []string {
	caps := []string{"touch", "snapshot", "clip", "file"}
	if o.H264 {
		caps = append([]string{"h264", "h264-au"}, caps...)
	}
	return caps
}

// StartHost registers the PC as a PadRelay 1.x device. It authenticates with
// the login session (?s=), so the account password is never kept in memory.
func (c *Client) StartHost(ctx context.Context, options HostOptions) (*Host, error) {
	if c.session == "" {
		return nil, errors.New("请先登录中继服务器")
	}
	options.ID = strings.TrimSpace(options.ID)
	options.Name = strings.TrimSpace(options.Name)
	if options.ID == "" || len(options.ID) > 128 {
		return nil, errors.New("被控设备标识无效")
	}
	if options.Name == "" {
		options.Name = options.ID
	}
	if !validSize(options.Width, options.Height) {
		return nil, errors.New("被控画面尺寸无效")
	}
	u := *c.base
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	default:
		return nil, errors.New("中继服务器协议无效")
	}
	u.Path, u.RawPath, u.Fragment = "/ws/device", "", ""
	u.RawQuery = "s=" + url.QueryEscape(c.session)

	baseDialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 20 * time.Second}
	dialer := websocket.Dialer{
		HandshakeTimeout: 10 * time.Second,
		WriteBufferSize:  64 * 1024,
		ReadBufferSize:   64 * 1024,
		NetDialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			nc, err := baseDialer.DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			if tcp, ok := nc.(*net.TCPConn); ok {
				_ = tcp.SetNoDelay(true)
				_ = tcp.SetKeepAlive(true)
				_ = tcp.SetReadBuffer(512 * 1024)
				_ = tcp.SetWriteBuffer(512 * 1024)
			}
			return nc, nil
		},
	}
	conn, response, err := dialer.DialContext(ctx, u.String(), nil)
	if err != nil {
		if response != nil {
			return nil, fmt.Errorf("连接 PadRelay 设备通道失败: %s", response.Status)
		}
		return nil, fmt.Errorf("连接 PadRelay 设备通道失败: %w", err)
	}
	conn.SetReadLimit(32 << 20)
	h := &Host{conn: conn, onSignal: options.OnSignal, h264: options.H264, autoAllow: options.AutoAllow,
		done: make(chan struct{}), deliverCh: make(chan queuedDelivery, 16)}
	register := map[string]any{
		"t":      "register",
		"id":     options.ID,
		"name":   options.Name,
		"width":  options.Width,
		"height": options.Height,
		"rooted": false,
		"caps":   options.Capabilities(),
	}
	if err := h.writeJSON(register); err != nil {
		h.close(nil)
		return nil, err
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetReadDeadline(deadline)
	} else {
		_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	}
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			h.close(nil)
			return nil, fmt.Errorf("等待 PadRelay 注册确认失败: %w", err)
		}
		var message map[string]any
		if json.Unmarshal(data, &message) != nil {
			continue
		}
		switch strVal(message["t"]) {
		case "registered":
			_ = conn.SetReadDeadline(time.Time{})
			go h.loop()
			go h.heartbeat()
			go h.watchClipboard()
			go h.deliveryWorker()
			return h, nil
		case "error":
			h.close(nil)
			return nil, fmt.Errorf("PadRelay 拒绝被控注册: %s", strVal(message["msg"]))
		}
	}
}

func validSize(width, height int) bool {
	return width > 0 && height > 0 && width <= 16384 && height <= 16384
}

// H264 reports whether the host announced H.264 capabilities.
func (h *Host) H264() bool { return h.h264 }

// Watching reports whether at least one viewer is attached (start without stop).
func (h *Host) Watching() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.watching
}

// Allowed reports whether the current session has local approval.
func (h *Host) Allowed() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.allowed
}

// Allow records the local decision for the current session. Denying (or
// revoking) also releases any input still held.
func (h *Host) Allow(allow bool) error {
	h.mu.Lock()
	if h.closed || !h.watching {
		h.mu.Unlock()
		return errors.New("当前没有控制请求")
	}
	h.allowed = allow
	h.mu.Unlock()
	if !allow {
		h.abortAllFiles(false)
		_ = native.Release()
	}
	return nil
}

// Dropped counts remote input messages ignored because the session was not
// approved (for tests and diagnostics).
func (h *Host) Dropped() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.dropped
}

// inputAllowed gates every remote input message on local approval.
func (h *Host) inputAllowed() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.allowed {
		h.dropped++
	}
	return h.allowed
}

func (h *Host) isClosed() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.closed
}

func (h *Host) writeJSON(value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return h.write(websocket.TextMessage, data)
}

func (h *Host) write(kind int, data []byte) error {
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	if h.isClosed() {
		return errors.New("被控连接已关闭")
	}
	_ = h.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	if err := h.conn.WriteMessage(kind, data); err != nil {
		go h.close(err)
		return fmt.Errorf("被控连接发送失败: %w", err)
	}
	return nil
}

// SendSnapshotBase64 publishes one JPEG snapshot (without a data: prefix).
func (h *Host) SendSnapshotBase64(data string) error {
	if len(data) == 0 || len(data) > maxSnapshotBytes {
		return errors.New("被控快照为空或过大")
	}
	if _, err := base64.StdEncoding.DecodeString(data); err != nil {
		return errors.New("被控快照不是有效 base64")
	}
	h.mu.Lock()
	h.lastSnap = data
	h.mu.Unlock()
	return h.writeJSON(map[string]any{"t": "snapshot", "jpg": data})
}

// SendVideo publishes one complete H.264 Annex B access unit as a binary frame.
func (h *Host) SendVideo(unit []byte) error {
	if !h.h264 {
		return errors.New("被控端未声明 H.264")
	}
	if len(unit) == 0 || len(unit) > maxAccessUnit {
		return errors.New("视频帧为空或过大")
	}
	if !bytes.HasPrefix(unit, []byte{0, 0, 1}) && !bytes.HasPrefix(unit, []byte{0, 0, 0, 1}) {
		return errors.New("视频帧不是 Annex B 格式")
	}
	return h.write(websocket.BinaryMessage, unit)
}

// SendVideoBase64 decodes and publishes one access unit from the window.
func (h *Host) SendVideoBase64(data string) error {
	if len(data) == 0 || len(data) > maxAccessUnit*4/3+4 {
		return errors.New("视频帧为空或过大")
	}
	unit, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return errors.New("视频帧不是有效 base64")
	}
	return h.SendVideo(unit)
}

// SendMeta announces a new capture size. The relay resets its video cache.
func (h *Host) SendMeta(width, height int) error {
	if !validSize(width, height) {
		return errors.New("被控画面尺寸无效")
	}
	return h.writeJSON(map[string]any{"t": "meta", "width": width, "height": height})
}

func (h *Host) sendLastSnapshot() {
	h.mu.Lock()
	data := h.lastSnap
	h.mu.Unlock()
	if data != "" {
		_ = h.writeJSON(map[string]any{"t": "snapshot", "jpg": data})
	}
}

func (h *Host) signal(signal HostSignal) {
	if h.onSignal == nil {
		return
	}
	h.mu.Lock()
	signal.Watching = h.watching
	signal.Allowed = h.allowed
	h.mu.Unlock()
	h.onSignal(signal)
}

func (h *Host) heartbeat() {
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-h.done:
			return
		case <-ticker.C:
			if err := h.writeJSON(map[string]any{"t": "heartbeat"}); err != nil {
				return
			}
		}
	}
}

func (h *Host) loop() {
	for {
		kind, data, err := h.conn.ReadMessage()
		if err != nil {
			h.close(err)
			return
		}
		if kind != websocket.TextMessage {
			continue
		}
		var message map[string]any
		if json.Unmarshal(data, &message) == nil {
			h.handleControl(message)
		}
	}
}

// setWatching starts or ends a session. Each start needs fresh approval
// unless the host is unattended; each stop withdraws it.
func (h *Host) setWatching(on bool) {
	h.mu.Lock()
	h.watching = on
	h.allowed = on && h.autoAllow
	h.mu.Unlock()
}

func (h *Host) handleControl(message map[string]any) {
	switch strVal(message["t"]) {
	case "start":
		h.setWatching(true)
		if !h.h264 {
			h.sendLastSnapshot()
		}
		h.signal(HostSignal{Type: SignalStart})
		if h.h264 {
			h.signal(HostSignal{Type: SignalKeyframe})
		}
	case "stop":
		h.setWatching(false)
		h.abortAllFiles(false)
		_ = native.Release()
		h.signal(HostSignal{Type: SignalStop})
	case "keyframe":
		h.signal(HostSignal{Type: SignalKeyframe})
	case "quality":
		level := strVal(message["level"])
		switch level {
		case "low", "mid", "high":
		default:
			level = "mid"
		}
		maxSize := int(floatVal(message["max"]))
		if maxSize < 0 || maxSize > 16384 {
			maxSize = 0
		}
		h.signal(HostSignal{Type: SignalQuality, Level: level, Max: maxSize})
	case "cmd":
		if strVal(message["c"]) == "snapshot" {
			h.sendLastSnapshot()
			h.signal(HostSignal{Type: SignalSnapshot})
		}
	case "touch", "text", "scroll2", "pinch", "key", "clip", "file":
		if h.inputAllowed() {
			h.applyInput(message)
		}
	}
}

func clampDelta(v, limit float64) float64 {
	if v > limit {
		return limit
	}
	if v < -limit {
		return -limit
	}
	return v
}

func (h *Host) applyInput(message map[string]any) {
	switch strVal(message["t"]) {
	case "touch":
		h.handleTouch(message)
	case "text":
		applyText(strVal(message["text"]))
	case "scroll2":
		dy := clampDelta(floatVal(message["dy"]), 2000)
		dx := clampDelta(floatVal(message["dx"]), 2000)
		if dy != 0 || dx != 0 {
			_ = native.Apply(map[string]any{"action": "wheel", "deltaY": dy, "deltaX": dx})
		}
	case "pinch":
		handlePinch(message)
	case "key":
		handleKeyMessage(message)
	case "clip":
		h.handleClip(message)
	case "file":
		h.handleFile(message)
	}
}

func (h *Host) handleTouch(message map[string]any) {
	phase := strVal(message["a"])
	button := int(floatVal(message["b"]))
	if button < 0 || button > 2 {
		button = 0
	}
	x, y := floatVal(message["x"]), floatVal(message["y"])
	click := func() {
		_ = native.Apply(map[string]any{"action": "pointer", "phase": "down", "x": x, "y": y, "button": button})
		_ = native.Apply(map[string]any{"action": "pointer", "phase": "up", "x": x, "y": y, "button": button})
	}
	switch phase {
	case "down", "move", "up", "cancel":
		_ = native.Apply(map[string]any{
			"action": "pointer", "phase": phase,
			"x": x, "y": y, "button": button,
		})
	case "click":
		click()
	case "dblclick":
		click()
		click()
	}
}

// handlePinch maps a remote two-finger pinch/spread to Ctrl+Wheel zoom on PC.
func handlePinch(message map[string]any) {
	d1, d2 := floatVal(message["d1"]), floatVal(message["d2"])
	if d1 <= 0 || d2 <= 0 {
		return
	}
	dy := clampDelta((d2/d1-1)*360, 1200)
	if dy > -20 && dy < 20 {
		return
	}
	if _, hasX := message["x"]; hasX {
		_ = native.Apply(map[string]any{
			"action": "pointer", "phase": "move",
			"x": floatVal(message["x"]), "y": floatVal(message["y"]), "button": 0,
		})
	}
	_ = native.Apply(map[string]any{"action": "key", "phase": "down", "key": "ctrl", "down": true})
	_ = native.Apply(map[string]any{"action": "wheel", "deltaY": dy, "deltaX": 0.0})
	_ = native.Apply(map[string]any{"action": "key", "phase": "up", "key": "ctrl", "down": false})
}

func applyText(text string) {
	if text == "" {
		return
	}
	if len([]rune(text)) > 8192 {
		text = string([]rune(text)[:8192])
	}
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(text, "\n")
	for index, line := range lines {
		runes := []rune(line)
		for len(runes) > 0 {
			count := 256
			if len(runes) < count {
				count = len(runes)
			}
			_ = native.Apply(map[string]any{"action": "text", "text": string(runes[:count])})
			runes = runes[count:]
		}
		if index < len(lines)-1 {
			tapKey("enter")
		}
	}
}

func setKey(key string, down bool) {
	phase := "up"
	if down {
		phase = "down"
	}
	_ = native.Apply(map[string]any{"action": "key", "phase": phase, "key": key, "down": down})
}

func tapKey(key string) {
	setKey(key, true)
	setKey(key, false)
}

func normalizeModifier(mod string) string {
	switch strings.ToLower(strings.TrimSpace(mod)) {
	case "ctrl", "control":
		return "ctrl"
	case "alt":
		return "alt"
	case "shift":
		return "shift"
	case "win", "meta", "super", "os", "cmd":
		return "win"
	}
	return ""
}

// resolveHostKey maps a wire key name to a safe native key name, or "" if
// disallowed (e.g. "power" never sleeps the Windows host).
func resolveHostKey(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) == 1 && trimmed[0] >= 0x20 && trimmed[0] <= 0x7e {
		if trimmed == " " {
			return "space"
		}
		return strings.ToLower(trimmed)
	}
	key := strings.ToLower(trimmed)
	switch key {
	case "power", "wake", "vol_up", "vol_down":
		return ""
	case "back", "esc":
		return "escape"
	case "home":
		return "win"
	case "key_home", "nav_home":
		return "home"
	case "left":
		return "arrowleft"
	case "right":
		return "arrowright"
	case "up":
		return "arrowup"
	case "down":
		return "arrowdown"
	case "prtsc":
		return "printscreen"
	case "apps":
		return "contextmenu"
	case "ctrl", "control":
		return "ctrl"
	case "meta", "super", "os", "cmd":
		return "win"
	case "enter", "escape", "tab", "backspace", "delete", "insert", "space",
		"arrowleft", "arrowright", "arrowup", "arrowdown", "end", "pageup", "pagedown",
		"capslock", "printscreen", "contextmenu", "alt", "shift", "win",
		"f1", "f2", "f3", "f4", "f5", "f6", "f7", "f8", "f9", "f10", "f11", "f12":
		return key
	}
	return ""
}

func handleKeyMessage(message map[string]any) {
	raw := strings.TrimSpace(strVal(message["k"]))
	if raw == "" {
		return
	}
	phase := strings.ToLower(strings.TrimSpace(strVal(message["a"])))
	if phase == "down" || phase == "up" {
		if mapped := resolveHostKey(raw); mapped != "" {
			setKey(mapped, phase == "down")
		}
		return
	}
	if strings.EqualFold(raw, "recents") {
		setKey("alt", true)
		tapKey("tab")
		setKey("alt", false)
		return
	}
	var mods []string
	seenMod := map[string]bool{}
	addMod := func(m string) {
		if norm := normalizeModifier(m); norm != "" && !seenMod[norm] {
			seenMod[norm] = true
			mods = append(mods, norm)
		}
	}
	if list, ok := message["mods"].([]any); ok {
		for _, item := range list {
			addMod(strVal(item))
		}
	}
	// Support chord strings like "ctrl+c", "ctrl+shift+z", "alt+f4", "win+d"
	// while keeping literal "+" as a single-character key.
	mainRaw := raw
	if len(raw) > 1 && strings.Contains(raw, "+") {
		parts := strings.Split(raw, "+")
		mainRaw = parts[len(parts)-1]
		if mainRaw == "" && len(parts) >= 2 && parts[len(parts)-2] == "" {
			// e.g. "ctrl++" -> modifier ctrl + key "+"
			mainRaw = "+"
			parts = parts[:len(parts)-1]
		}
		for _, p := range parts[:len(parts)-1] {
			if p != "" {
				addMod(p)
			}
		}
	}
	mapped := resolveHostKey(mainRaw)
	if mapped == "" {
		return
	}
	for _, m := range mods {
		setKey(m, true)
	}
	tapKey(mapped)
	for i := len(mods) - 1; i >= 0; i-- {
		setKey(mods[i], false)
	}
}

// close tears the connection down once. A non-nil cause on a connection that
// was not stopped locally is reported to the window as SignalClosed.
func (h *Host) close(cause error) {
	h.closeOnce.Do(func() {
		h.mu.Lock()
		h.closed = true
		h.watching = false
		h.allowed = false
		stopped := h.stopped
		h.mu.Unlock()
		_ = h.conn.Close()
		h.abortAllFiles(true)
		_ = native.Release()
		if !stopped && cause != nil && h.onSignal != nil {
			h.onSignal(HostSignal{Type: SignalClosed, Error: "被控连接已断开: " + cause.Error()})
		}
		// Done closes after the last signal so listeners can drain in order.
		close(h.done)
	})
}

// Stop closes the device channel and releases any held native input.
func (h *Host) Stop() error {
	h.mu.Lock()
	h.stopped = true
	h.mu.Unlock()
	h.close(nil)
	return nil
}

// Done is closed when the device channel has ended.
func (h *Host) Done() <-chan struct{} { return h.done }

func strVal(value any) string {
	text, _ := value.(string)
	return text
}

func floatVal(value any) float64 {
	switch number := value.(type) {
	case float64:
		return number
	case int:
		return float64(number)
	case int64:
		return float64(number)
	}
	return 0
}
