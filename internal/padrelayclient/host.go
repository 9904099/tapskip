package padrelayclient

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"tapskip.local/client/internal/native"
)

const maxSnapshotBytes = 8 << 20

// HostOptions describes the PC device published to a PadRelay 1.x relay.
type HostOptions struct {
	ID     string
	Name   string
	Width  int
	Height int
}

// Host is a registered PadRelay device connection. It publishes JPEG
// snapshots and applies old control messages through TapSkip's native input.
type Host struct {
	conn      *websocket.Conn
	writeMu   sync.Mutex
	mu        sync.Mutex
	closed    bool
	lastSnap  string
	closeOnce sync.Once
}

// StartHost registers the PC as a PadRelay 1.x device. The caller supplies
// the account credentials used by the existing login session.
func (c *Client) StartHost(ctx context.Context, options HostOptions) (*Host, error) {
	if c.session == "" || c.username == "" || c.password == "" {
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
	if options.Width <= 0 || options.Height <= 0 || options.Width > 16384 || options.Height > 16384 {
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
	u.Path, u.RawPath, u.RawQuery, u.Fragment = "/ws/device", "", "", ""

	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	conn, response, err := dialer.DialContext(ctx, u.String(), nil)
	if err != nil {
		if response != nil {
			return nil, fmt.Errorf("连接旧 PadRelay 设备通道失败: %s", response.Status)
		}
		return nil, fmt.Errorf("连接旧 PadRelay 设备通道失败: %w", err)
	}
	h := &Host{conn: conn}
	register := map[string]any{
		"t":        "register",
		"username": c.username,
		"password": c.password,
		"id":       options.ID,
		"name":     options.Name,
		"width":    options.Width,
		"height":   options.Height,
		"rooted":   false,
		"caps":     []string{"touch", "snapshot"},
	}
	if err := h.writeJSON(register); err != nil {
		h.close()
		return nil, err
	}
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			h.close()
			return nil, fmt.Errorf("等待旧 PadRelay 注册确认失败: %w", err)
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
			return h, nil
		case "error":
			h.close()
			return nil, fmt.Errorf("旧 PadRelay 拒绝被控注册: %s", strVal(message["msg"]))
		}
	}
}

func (h *Host) writeJSON(value any) error {
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	h.mu.Lock()
	closed := h.closed
	h.mu.Unlock()
	if closed {
		return errors.New("被控连接已关闭")
	}
	_ = h.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return h.conn.WriteJSON(value)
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

func (h *Host) sendLastSnapshot() {
	h.mu.Lock()
	data := h.lastSnap
	h.mu.Unlock()
	if data != "" {
		_ = h.writeJSON(map[string]any{"t": "snapshot", "jpg": data})
	}
}

func (h *Host) heartbeat() {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		if err := h.writeJSON(map[string]any{"t": "heartbeat"}); err != nil {
			h.close()
			return
		}
	}
}

func (h *Host) loop() {
	for {
		_, data, err := h.conn.ReadMessage()
		if err != nil {
			h.close()
			return
		}
		var message map[string]any
		if json.Unmarshal(data, &message) == nil {
			h.handleControl(message)
		}
	}
}

func (h *Host) handleControl(message map[string]any) {
	switch strVal(message["t"]) {
	case "start":
		h.sendLastSnapshot()
	case "stop":
		_ = native.Release()
	case "cmd":
		if strVal(message["c"]) == "snapshot" {
			h.sendLastSnapshot()
		}
	case "touch":
		h.handleTouch(message)
	case "text":
		applyText(strVal(message["text"]))
	case "scroll2":
		dy := floatVal(message["dy"])
		if dy > 2000 {
			dy = 2000
		}
		if dy < -2000 {
			dy = -2000
		}
		if dy != 0 {
			_ = native.Apply(map[string]any{"action": "wheel", "deltaY": dy, "deltaX": 0.0})
		}
	case "key":
		applyKey(strVal(message["k"]))
	}
}

func (h *Host) handleTouch(message map[string]any) {
	phase := strVal(message["a"])
	if phase != "down" && phase != "move" && phase != "up" && phase != "cancel" {
		return
	}
	_ = native.Apply(map[string]any{
		"action": "pointer", "phase": phase,
		"x": floatVal(message["x"]), "y": floatVal(message["y"]), "button": 0,
	})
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

func tapKey(key string) {
	_ = native.Apply(map[string]any{"action": "key", "phase": "down", "key": key, "down": true})
	_ = native.Apply(map[string]any{"action": "key", "phase": "up", "key": key, "down": false})
}

func applyKey(key string) {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "back":
		tapKey("escape")
		return
	case "home":
		tapKey("win")
		return
	case "recents":
		_ = native.Apply(map[string]any{"action": "key", "phase": "down", "key": "alt", "down": true})
		tapKey("tab")
		_ = native.Apply(map[string]any{"action": "key", "phase": "up", "key": "alt", "down": false})
		return
	case "power":
		// Never let an old control button put the Windows host to sleep.
		return
	case "esc":
		tapKey("escape")
		return
	case "enter", "escape", "tab", "backspace", "delete", "space",
		"arrowleft", "arrowright", "arrowup", "arrowdown", "end", "pageup", "pagedown":
		tapKey(strings.ToLower(strings.TrimSpace(key)))
	}
}

func (h *Host) close() {
	h.closeOnce.Do(func() {
		h.mu.Lock()
		h.closed = true
		h.mu.Unlock()
		_ = h.conn.Close()
		_ = native.Release()
	})
}

// Stop closes the device channel and releases any held native input.
func (h *Host) Stop() error {
	h.close()
	return nil
}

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
