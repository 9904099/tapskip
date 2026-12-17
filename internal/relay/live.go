package relay

import (
	"encoding/json"
	"net/http"
	"sort"
	"time"

	"github.com/gorilla/websocket"
)

const (
	maxMedia      = 2 << 20
	frameHeader   = 17
	maxDevices    = 32
	helloWait     = 10 * time.Second
	heartbeatWait = 5 * time.Second
)

type device struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	CanShare bool   `json:"canShare"`
	CanInput bool   `json:"canInput"`
	JPEGOnly bool   `json:"jpegOnly"`
	Busy     bool   `json:"busy"`
}

type client struct {
	device
	login       *login
	conn        *websocket.Conn
	queue       chan outgoing
	done        chan struct{}
	sharing     *session
	local       bool // workbench directly on this Hub machine
	queuedMedia int
}

type outgoing struct {
	kind int
	data []byte
	// Invalidate queued media on stop and annotations on revoke, even if
	// the same two tabs immediately start sharing or granting again.
	sharing *session
	grant   uint64
	system  bool
}

func (s *server) live(w http.ResponseWriter, r *http.Request, token string, l *login) {
	up := websocket.Upgrader{
		CheckOrigin: sameOrigin, HandshakeTimeout: 5 * time.Second,
		Error: func(w http.ResponseWriter, r *http.Request, status int, err error) {
			respond(w, status, "error", "建立实时连接失败")
		},
	}
	conn, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	c := &client{login: l, conn: conn, queue: make(chan outgoing, 64), done: make(chan struct{})}
	// The browser workbench runs on the controlled workstation when it reaches
	// this Hub over loopback. Android declares its own WebView bridge instead.
	c.CanInput = nativeInputEnabled() && inputLoopback(r.RemoteAddr)
	c.local = c.CanInput
	s.mu.Lock()
	group := s.devices[l.username]
	// The cookie may have expired or been revoked during the upgrade.
	if s.logins[token] != l || !time.Now().Before(l.expires) || len(group) >= maxDevices {
		s.mu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
		_ = conn.WriteJSON(map[string]string{"type": "error", "error": "登录失效或在线设备已达上限"})
		return
	}
	if group == nil {
		group = make(map[string]*client)
		s.devices[l.username] = group
	}
	for c.ID == "" || group[c.ID] != nil {
		c.ID = randomID(6)
	}
	group[c.ID] = c
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.remove(c, "对方连接已断开")
	}()
	go s.writeLoop(c)
	conn.SetReadLimit(frameHeader + maxMedia)
	_ = conn.SetReadDeadline(time.Now().Add(helloWait))
	window := time.Now()
	count, size := 0, 0
	for {
		kind, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if time.Since(window) >= time.Second {
			window, count, size = time.Now(), 0, 0
		}
		count++
		size += len(data)
		if count > 180 || size > 24<<20 {
			return
		}
		var m message
		valid := kind == websocket.TextMessage && len(data) <= 4096 && decode(data, &m)
		s.mu.Lock()
		if group[c.ID] != c || !time.Now().Before(l.expires) {
			s.mu.Unlock()
			return
		}
		var problem string
		switch {
		case kind == websocket.BinaryMessage:
			problem = c.frame(data)
		case !valid:
			problem = "消息格式错误"
		default:
			problem = s.handle(c, m)
		}
		if problem != "" {
			c.send(map[string]string{"type": "error", "error": problem})
		}
		s.mu.Unlock()
		if valid && problem == "" && (m.Type == "hello" || m.Type == "ping") {
			_ = conn.SetReadDeadline(time.Now().Add(heartbeatWait))
		}
	}
}

// All mutations and enqueue operations hold mu. Socket writes never do.
func (s *server) writeLoop(c *client) {
	defer c.conn.Close()
	for {
		select {
		case <-c.done:
			return
		case out := <-c.queue:
			select {
			case <-c.done:
				return
			default:
			}
			if out.sharing != nil {
				s.mu.Lock()
				valid := c.sharing == out.sharing
				if out.kind == websocket.BinaryMessage {
					c.queuedMedia--
				} else if out.system {
					valid = valid && c.sharing.system == "allowed" && c.sharing.sysGen == out.grant
				} else {
					valid = valid && c.sharing.phase == "control" && c.sharing.grant == out.grant
				}
				s.mu.Unlock()
				if !valid {
					continue
				}
			}
			_ = c.conn.SetWriteDeadline(time.Now().Add(4 * time.Second))
			if c.conn.WriteMessage(out.kind, out.data) != nil {
				return
			}
		}
	}
}

func (c *client) send(v any) {
	data, _ := json.Marshal(v)
	c.enqueue(outgoing{kind: websocket.TextMessage, data: data})
}

func (c *client) enqueue(out outgoing) {
	select {
	case <-c.done:
		return
	default:
	}
	select {
	case c.queue <- out:
	default:
		// A client that cannot keep up with state changes must reconnect.
		close(c.done)
	}
}

func (s *server) remove(c *client, reason string) {
	name := c.login.username
	group := s.devices[name]
	if group[c.ID] != c {
		return
	}
	delete(group, c.ID)
	if len(group) == 0 {
		delete(s.devices, name)
	}
	select {
	case <-c.done:
	default:
		close(c.done)
	}
	if c.sharing != nil {
		s.end(c.sharing, reason)
	} else if c.Name != "" {
		s.broadcast(name)
	}
}

func (s *server) broadcast(name string) {
	group := s.devices[name]
	list := make([]device, 0, len(group))
	for _, c := range group {
		if c.Name != "" {
			list = append(list, c.device)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	for _, d := range list {
		group[d.ID].send(map[string]any{"type": "devices", "self": d.ID, "devices": list})
	}
}
