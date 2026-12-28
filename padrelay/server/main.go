// PadRelay - 账号注册 + 同账号设备清单 + WebSocket 中继 + 多控制端入口
//
// 零第三方依赖：账号存储、WebSocket 帧、会话签名、静态托管全部用标准库实现，
// 便于交叉编译成单个二进制丢到 NAS 上由 systemd 托管。
//
// 一个账号既是控制端身份，也是被控设备的归属：设备注册时携带账号凭据，
// 之后该账号登录的任何控制端（Web / App / 小程序）只能看到自己名下的设备。
//
// 协议（文本帧 = JSON 控制消息，二进制帧 = H.264 Annex-B，服务端按完整画面转发）：
//
//	设备 -> 服务端: register / heartbeat / meta / snapshot / event
//	控制 -> 服务端: attach / detach / touch / key / cmd / snapshot / devices
//	服务端 -> 控制: devices / attached / snapshot / binary 视频帧 / error / event
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image/jpeg"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// 登录会话长期有效：控制端（Web / 小程序 / App）登录一次即持续可用，
// 不再每 24 小时被强制踢回登录页。secret 持久化在 config.json，服务端重启不掉线。
// 取 10 年而不是「永不过期」，保留一个边界：轮换 secret 即可让全部旧会话失效。
const sessionTTL = 10 * 365 * 24 * time.Hour

type Config struct {
	Addr         string `json:"addr"`
	DeviceToken  string `json:"device_token"`  // 兼容旧版 App 的服务级令牌（需配合 legacy_owner）
	ControlToken string `json:"control_token"` // 运维管理员凭据，仅用于部署 / 自检
	Secret       string `json:"secret"`
	WebDir       string `json:"web_dir"`

	AccountsPath string `json:"accounts_path"` // 账号库，默认 accounts.json
	InviteCode   string `json:"invite_code"`   // 为空则不校验邀请码
	AllowSignup  *bool  `json:"allow_signup"`  // 默认 true
	LegacyOwner  string `json:"legacy_owner"`  // device_token 注册的设备归属账号，为空则关闭该通道

	// WebRTC 的 ICE 配置：优先 STUN 打洞，打不通才走 TURN 中继。
	// 放配置里是为了换 TURN 地址/凭据不用重编客户端。
	RTC []map[string]any `json:"rtc"`

	// P2P 总开关，默认关闭。原因：被控端把同一个 MediaProjection 交给 WebRTC 后，
	// 打洞失败回落中继时该投屏对象已被用废，采集无法重建，表现就是「接了设备但一直没画面」。
	// 关掉后控制端只走中继，稳定可用；等设备端做到能重建投射再打开。
	RTCOff *bool `json:"rtc_off"`
}

// rtcEnabled 默认 false（关闭 P2P），只有显式写 "rtc_off": false 才启用。
func (c Config) rtcEnabled() bool { return c.RTCOff != nil && !*c.RTCOff }

func (c Config) signupOpen() bool { return c.AllowSignup == nil || *c.AllowSignup }

func loadConfig(path string) Config {
	c := Config{Addr: ":8095", WebDir: "web", AccountsPath: "accounts.json"}
	if b, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(b, &c); err != nil {
			log.Fatalf("config parse: %v", err)
		}
	}
	if v := os.Getenv("PADRELAY_ADDR"); v != "" {
		c.Addr = v
	}
	if v := os.Getenv("PADRELAY_DEVICE_TOKEN"); v != "" {
		c.DeviceToken = v
	}
	if v := os.Getenv("PADRELAY_CONTROL_TOKEN"); v != "" {
		c.ControlToken = v
	}
	if v := os.Getenv("PADRELAY_SECRET"); v != "" {
		c.Secret = v
	}
	if v := os.Getenv("PADRELAY_WEB_DIR"); v != "" {
		c.WebDir = v
	}
	if v := os.Getenv("PADRELAY_ACCOUNTS"); v != "" {
		c.AccountsPath = v
	}
	if v := os.Getenv("PADRELAY_INVITE_CODE"); v != "" {
		c.InviteCode = v
	}
	if v := os.Getenv("PADRELAY_LEGACY_OWNER"); v != "" {
		c.LegacyOwner = v
	}
	if c.Secret == "" {
		b := make([]byte, 32)
		_, _ = rand.Read(b)
		c.Secret = hex.EncodeToString(b)
		log.Println("[warn] secret not configured; generated an ephemeral one (sessions die on restart)")
	}
	if c.AccountsPath == "" {
		c.AccountsPath = "accounts.json"
	}
	if c.ControlToken == "" {
		log.Println("[warn] control_token empty; admin login disabled")
	}
	return c
}

func sha1sum(b []byte) []byte {
	h := sha1.New()
	_, _ = h.Write(b)
	return h.Sum(nil)
}

// ---------------------------------------------------------------- WebSocket

// 出站全部异步化：视频帧走可丢弃队列，控制帧走优先队列。
// 旧版 fanoutVideo 在设备读循环里同步 conn.Write，一个慢控制端能把整台设备
// 的读循环卡住最多 10 秒，所有观看端一起停帧；TCP 大包排队时触控也被堵。
type WSConn struct {
	conn      net.Conn
	br        *bufio.Reader
	ctlQ      chan []byte
	video     videoQueue
	done      chan struct{}
	closeOnce sync.Once
}

func newWSConn(conn net.Conn, br *bufio.Reader) *WSConn {
	w := &WSConn{
		conn: conn, br: br,
		ctlQ:  make(chan []byte, 256),
		video: videoQueue{wake: make(chan struct{}, 1), needKey: true},
		done:  make(chan struct{}),
	}
	go w.writeLoop()
	return w
}

func (w *WSConn) Close() {
	w.closeOnce.Do(func() {
		close(w.done)
		_ = w.conn.Close()
	})
}

func (w *WSConn) isClosed() bool {
	select {
	case <-w.done:
		return true
	default:
		return false
	}
}

func upgrade(w http.ResponseWriter, r *http.Request) (*WSConn, error) {
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		return nil, errors.New("not a websocket request")
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		return nil, errors.New("hijack unsupported")
	}
	conn, rw, err := hj.Hijack()
	if err != nil {
		return nil, err
	}
	// 低延迟：关 Nagle + 放大缓冲。视频和触控都是小包高频，Nagle 会白白攒 40ms。
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.SetNoDelay(true)
		_ = tcp.SetKeepAlive(true)
		_ = tcp.SetReadBuffer(512 * 1024)
		_ = tcp.SetWriteBuffer(512 * 1024)
	}
	accept := base64.StdEncoding.EncodeToString(sha1sum([]byte(r.Header.Get("Sec-WebSocket-Key") + wsGUID)))
	_, err = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\n" +
		"Upgrade: websocket\r\nConnection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + accept + "\r\n\r\n")
	if err == nil {
		err = rw.Flush()
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return newWSConn(conn, rw.Reader), nil
}

// buildFrame 拼一个完整的服务端 WebSocket 帧（服务端帧不需要掩码）。
func buildFrame(op byte, p []byte) []byte {
	hdr := make([]byte, 0, 10)
	hdr = append(hdr, 0x80|op)
	n := uint64(len(p))
	switch {
	case n < 126:
		hdr = append(hdr, byte(n))
	case n <= 65535:
		hdr = append(hdr, 126, byte(n>>8), byte(n))
	default:
		hdr = append(hdr, 127)
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], n)
		hdr = append(hdr, b[:]...)
	}
	return append(hdr, p...)
}

// writeLoop 是 conn 的唯一写者；每轮先把控制帧排空，触控/心跳/信令不排队等视频。
func (w *WSConn) writeLoop() {
	for {
		select {
		case f := <-w.ctlQ:
			if !w.writeRaw(f) {
				return
			}
			continue
		default:
		}
		select {
		case f := <-w.ctlQ:
			if !w.writeRaw(f) {
				return
			}
		case <-w.video.wake:
			// If control and video both woke the writer, send control first.
			select {
			case f := <-w.ctlQ:
				if !w.writeRaw(f) {
					return
				}
				w.video.signal()
				continue
			default:
			}
			if f := w.video.pop(time.Now()); len(f) > 0 && !w.writeRaw(f) {
				return
			}
		case <-w.done:
			return
		}
	}
}

func (w *WSConn) writeRaw(f []byte) bool {
	// 3 秒写不出去就判定对端僵死：断开让它重连，好过一直堵着队列。
	_ = w.conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
	if _, err := w.conn.Write(f); err != nil {
		w.Close()
		return false
	}
	_ = w.conn.SetWriteDeadline(time.Time{})
	return true
}

func (w *WSConn) enqueueCtl(f []byte) error {
	if w.isClosed() {
		return errors.New("connection closed")
	}
	select {
	case w.ctlQ <- f:
		return nil
	case <-w.done:
		return errors.New("connection closed")
	default:
		// 控制队列都满了说明对端彻底僵死，断开重连比静默丢心跳/信令安全。
		w.Close()
		return errors.New("control queue full")
	}
}

func (w *WSConn) SendJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return w.enqueueCtl(buildFrame(1, b))
}

func (w *WSConn) SendPing() error { return w.enqueueCtl(buildFrame(0x9, nil)) }

func (w *WSConn) readFrame() (byte, []byte, error) {
	var first byte
	var acc []byte
	for {
		h := make([]byte, 2)
		if _, err := io.ReadFull(w.br, h); err != nil {
			return 0, nil, err
		}
		fin := h[0]&0x80 != 0
		op := h[0] & 0x0f
		masked := h[1]&0x80 != 0
		n := uint64(h[1] & 0x7f)
		switch n {
		case 126:
			var v uint16
			if err := binary.Read(w.br, binary.BigEndian, &v); err != nil {
				return 0, nil, err
			}
			n = uint64(v)
		case 127:
			if err := binary.Read(w.br, binary.BigEndian, &n); err != nil {
				return 0, nil, err
			}
		}
		if n > 32<<20 {
			return 0, nil, errors.New("frame too large")
		}
		var mask [4]byte
		if masked {
			if _, err := io.ReadFull(w.br, mask[:]); err != nil {
				return 0, nil, err
			}
		}
		p := make([]byte, n)
		if _, err := io.ReadFull(w.br, p); err != nil {
			return 0, nil, err
		}
		if masked {
			for i := range p {
				p[i] ^= mask[i%4]
			}
		}
		switch op {
		case 0x9:
			_ = w.enqueueCtl(buildFrame(0xA, p))
			continue
		case 0xA:
			continue
		case 0x8:
			return 0, nil, io.EOF
		}
		if first == 0 {
			first = op
		}
		acc = append(acc, p...)
		if fin {
			return first, acc, nil
		}
	}
}

// ---------------------------------------------------------------- Hub

type Device struct {
	ID        string
	Owner     string // 归属账号；同一账号下 ID 唯一
	Name      string
	Caps      []string
	Width     int
	Height    int
	Rooted    bool
	LAN       string // 设备自报的内网地址，控制端同网段时直连它
	conn      *WSConn
	seen      time.Time
	snap      []byte // 设备主动上传的 JPEG
	snapAt    time.Time
	snapAsk   time.Time // 上次向设备索要截图的时刻，用于节流（列表页缩略图轮询）
	snapReady chan struct{}

	// SPS/PPS 必须分开保存再按 SPS→PPS 拼：以前用一个 params 累加，
	// 每来一组就 append 一遍，超 2048 字节整体清空时正好把刚来的 SPS 丢掉，
	// 缓存里只剩 PPS → 新观众首帧 NAL=8，解码器无法初始化，表现就是永久黑屏。
	sps         []byte       // 最近一个 SPS（不含起始码）
	pps         []byte       // 最近一个 PPS（不含起始码）
	params      []byte       // SPS/PPS for the current encoder
	keyframe    []byte       // complete IDR access unit, including its SPS/PPS
	videoInput  annexBStream // legacy screenrecord reads
	accessUnits bool         // MediaCodec output already delimits each picture
	gop         []byte       // 从最近一个 IDR 起的 H.264 数据，供服务端解码快照
	genSnap     []byte       // 服务端 ffmpeg 生成的 JPEG 缓存
	genAt       time.Time
	genFailKey  time.Time // 上次解码失败对应的 lastKey，避免残片帧反复拉起 ffmpeg

	// 帧级统计：黑屏排查时用来区分「没帧」「只有 P 帧」「帧在但解不出来」
	frames    uint64
	keyfr     uint64
	bytesIn   uint64
	lastAt    time.Time
	lastKey   time.Time
	coldStart time.Time // newest cold start; invalidates a timer from an earlier attach
	idleSince time.Time // nonzero during the brief reconnect grace period
}

type controlState struct {
	owner    string // "*" = 运维管理员，可见全部账号的设备
	device   string // 当前 attach 的设备内部 key
	awaitKey bool   // cached preview needs a fresh IDR before live deltas
}

type deviceMemo struct {
	width  int
	height int
	snap   []byte
	snapAt time.Time
}

type Hub struct {
	mu       sync.Mutex
	devices  map[string]*Device    // key = owner + "\x00" + id
	memo     map[string]deviceMemo // 短暂重连期间保留已知分辨率与最近缩略图
	controls map[*WSConn]*controlState
	cfg      Config
	accounts *AccountStore

	// 安装包摘要缓存（按 mtime+size 失效，换 APK 后自动重算）
	appMu   sync.Mutex
	appKey  string
	appSHA  string
	appSize int64
}

func (h *Hub) saveMemoLocked(key string, d *Device) {
	if d == nil || key == "" {
		return
	}
	if h.memo == nil {
		h.memo = make(map[string]deviceMemo)
	} else if _, exists := h.memo[key]; !exists && len(h.memo) >= 512 {
		var oldestKey string
		var oldestAt time.Time
		for k, v := range h.memo {
			if oldestKey == "" || v.snapAt.Before(oldestAt) {
				oldestKey, oldestAt = k, v.snapAt
			}
		}
		if oldestKey != "" {
			delete(h.memo, oldestKey)
		}
	}
	m := h.memo[key]
	if d.Width > 0 && d.Height > 0 {
		m.width = d.Width
		m.height = d.Height
	}
	if len(d.snap) > 0 {
		m.snap = d.snap
		m.snapAt = d.snapAt
	}
	if m.width > 0 || len(m.snap) > 0 {
		h.memo[key] = m
	}
}

// devKey 让不同账号可以使用相同的设备 ID 而互不干扰。
func devKey(owner, id string) string { return owner + "\x00" + id }

func (h *Hub) signUser(user string, d time.Duration) string {
	exp := strconv.FormatInt(time.Now().Add(d).Unix(), 10)
	mac := hmac.New(sha256.New, []byte(h.cfg.Secret))
	_, _ = mac.Write([]byte(user + "|" + exp))
	uid := base64.RawURLEncoding.EncodeToString([]byte(user))
	return uid + "." + exp + "." + hex.EncodeToString(mac.Sum(nil)[:16])
}

// verifyUser 返回会话绑定的账号。校验失败返回空字符串。
func (h *Hub) verifyUser(s string) string {
	p := strings.SplitN(s, ".", 3)
	if len(p) != 3 {
		return ""
	}
	exp, err := strconv.ParseInt(p[1], 10, 64)
	if err != nil || exp < time.Now().Unix() {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(p[0])
	if err != nil {
		return ""
	}
	user := string(raw)
	mac := hmac.New(sha256.New, []byte(h.cfg.Secret))
	_, _ = mac.Write([]byte(user + "|" + p[1]))
	want := hex.EncodeToString(mac.Sum(nil)[:16])
	if !hmac.Equal([]byte(p[2]), []byte(want)) {
		return ""
	}
	return user
}

func (h *Hub) owns(owner string, d *Device) bool {
	return owner == "*" || (d != nil && d.Owner == owner)
}

// startPing 每 20 秒发一个 WebSocket ping。自建 WsClient 的 socket 读超时是
// 45 秒，只靠设备端 heartbeat（写方向）不会刷新读超时，会导致每 45 秒
// 掉线重连一次；服务端主动 ping 让读循环持续有数据，长连接才真正稳。
func startPing(c *WSConn, done <-chan struct{}) {
	go func() {
		t := time.NewTicker(20 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				if err := c.SendPing(); err != nil {
					return
				}
			}
		}
	}()
}

func (h *Hub) setSessionCookie(w http.ResponseWriter, r *http.Request, s string) {
	// 反向代理（1Panel / ESA）终结 TLS，这里靠 X-Forwarded-Proto 判断是否加 Secure，
	// 直接用 r.TLS 会在反代后一直是 nil，导致 cookie 降级成明文传输。
	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name: "padrelay_session", Value: s, Path: "/",
		HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode,
		MaxAge: int(sessionTTL / time.Second),
	})
}

// clientIP 取反代后的真实来源，仅用于日志。
func clientIP(r *http.Request) string {
	if v := r.Header.Get("X-Real-IP"); v != "" {
		return v
	}
	if v := r.Header.Get("X-Forwarded-For"); v != "" {
		if i := strings.IndexByte(v, ','); i > 0 {
			return strings.TrimSpace(v[:i])
		}
		return strings.TrimSpace(v)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func sessionFrom(r *http.Request) string {
	if s := r.URL.Query().Get("s"); s != "" {
		return s
	}
	if c, err := r.Cookie("padrelay_session"); err == nil {
		return c.Value
	}
	if v := r.Header.Get("Authorization"); strings.HasPrefix(v, "Bearer ") {
		return strings.TrimPrefix(v, "Bearer ")
	}
	return ""
}

// list 只返回该账号名下的设备；owner="*" 是运维管理员，返回全部。
// localIPs 列出本机内网 IPv4，前端用它判断「我是不是和服务器同网段」。
func localIPs() []string {
	lan := []string{}
	other := []string{}
	ifs, err := net.Interfaces()
	if err != nil {
		return lan
	}
	for _, ni := range ifs {
		if ni.Flags&net.FlagUp == 0 || ni.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ni.Addrs()
		if err != nil {
			continue
		}
		name := ni.Name
		// 跳过容器/覆盖网接口，只留真正的局域网口
		if strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "br-") ||
			strings.HasPrefix(name, "veth") || strings.HasPrefix(name, "flannel") ||
			strings.HasPrefix(name, "nebula") || strings.HasPrefix(name, "tun") ||
			strings.HasPrefix(name, "et_") || strings.HasPrefix(name, "cni") {
			continue
		}
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok {
				ip4 := ipn.IP.To4()
				if ip4 == nil || !ip4.IsPrivate() {
					continue
				}
				if strings.HasPrefix(ip4.String(), "192.0.2.") {
					lan = append(lan, ip4.String())
				} else {
					other = append(other, ip4.String())
				}
			}
		}
	}
	if len(lan) > 0 {
		return lan
	}
	if len(other) > 3 {
		return other[:3]
	}
	return other
}

func (d *Device) summary(age time.Duration) map[string]any {
	return map[string]any{
		"id": d.ID, "name": d.Name, "caps": slices.Clone(d.Caps),
		"width": d.Width, "height": d.Height, "rooted": d.Rooted,
		"online": age < 45*time.Second, "age": int(age.Seconds()),
	}
}

func deviceSortRank(item map[string]any) int {
	id, _ := item["id"].(string)
	if strings.HasPrefix(id, "pc-") {
		return 0
	}
	w, _ := item["width"].(int)
	h, _ := item["height"].(int)
	if w > h && h > 0 {
		return 1
	}
	if w > 0 && h > 0 {
		longSide, shortSide := max(w, h), min(w, h)
		if float64(longSide)/float64(shortSide) <= 1.72 {
			return 2 // 竖屏平板（4:3 / 3:2 / 16:10）排在手机前
		}
	}
	return 3
}

func sortDeviceSummaries(items []map[string]any) {
	slices.SortFunc(items, func(a, b map[string]any) int {
		ra, rb := deviceSortRank(a), deviceSortRank(b)
		if ra != rb {
			return ra - rb
		}
		na, _ := a["name"].(string)
		nb, _ := b["name"].(string)
		if c := strings.Compare(strings.ToLower(na), strings.ToLower(nb)); c != 0 {
			return c
		}
		ia, _ := a["id"].(string)
		ib, _ := b["id"].(string)
		return strings.Compare(ia, ib)
	})
}

func (h *Hub) list(owner string) []map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]map[string]any, 0, len(h.devices))
	for _, d := range h.devices {
		if !h.owns(owner, d) {
			continue
		}
		item := d.summary(time.Since(d.seen))
		item["lan"] = d.LAN
		out = append(out, item)
	}
	sortDeviceSummaries(out)
	return out
}

// broadcastDevices 给每个控制端推送「它自己账号」的设备清单。
func (h *Hub) broadcastDevices() {
	h.mu.Lock()
	type target struct {
		c   *WSConn
		own string
	}
	targets := make([]target, 0, len(h.controls))
	byOwner := map[string][]map[string]any{}
	all := make([]map[string]any, 0, len(h.devices))
	for _, d := range h.devices {
		item := d.summary(time.Since(d.seen))
		byOwner[d.Owner] = append(byOwner[d.Owner], item)
		all = append(all, item)
	}
	for c, st := range h.controls {
		targets = append(targets, target{c, st.owner})
	}
	h.mu.Unlock()
	sortDeviceSummaries(all)
	for _, list := range byOwner {
		sortDeviceSummaries(list)
	}
	for _, t := range targets {
		l := all
		if t.own != "*" {
			l = byOwner[t.own]
			if l == nil {
				l = []map[string]any{}
			}
		}
		_ = t.c.SendJSON(map[string]any{"t": "devices", "list": l})
	}
}

// key 是 devKey(owner,id)；视频/控制帧都用它，天然做到跨账号不可达。
func (h *Hub) sendToDevice(key string, v any) bool {
	h.mu.Lock()
	var c *WSConn
	if d := h.devices[key]; d != nil {
		c = d.conn
	}
	h.mu.Unlock()
	if c == nil {
		return false
	}
	return c.SendJSON(v) == nil
}

// A fresh encoder emits an IDR on its own. On older root agents asking for another
// IDR kills screenrecord, which can interrupt that very first frame. Keep recovery
// for devices that really are silent, and never kick a replacement device.
func (h *Hub) checkColdStart(key string, d *Device, started time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.devices[key] == d && d.coldStart == started && d.lastKey.Before(started) && h.watchedLocked(key) {
		_ = d.conn.SendJSON(map[string]any{"t": "keyframe"})
	}
}

const (
	coldStartGrace = 1200 * time.Millisecond
	reconnectGrace = 2 * time.Second
)

func (h *Hub) watchedLocked(key string) bool {
	for _, st := range h.controls {
		if st.device == key {
			return true
		}
	}
	return false
}

// detachViewerLocked serializes stop/start with attaches and device replacement.
// A tab reload drops the socket, so keep its encoder briefly for a reattach.
func (h *Hub) detachViewerLocked(st *controlState, linger bool) {
	key := st.device
	st.device, st.awaitKey = "", false
	d := h.devices[key]
	if d == nil || h.watchedLocked(key) {
		return
	}
	if !linger {
		d.idleSince = time.Time{}
		_ = d.conn.SendJSON(map[string]any{"t": "stop"})
		return
	}
	idle := time.Now()
	d.idleSince = idle
	time.AfterFunc(reconnectGrace, func() {
		h.stopIdleCapture(key, d, idle)
	})
}

func (h *Hub) stopIdleCapture(key string, d *Device, idle time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.devices[key] == d && d.idleSince == idle && !h.watchedLocked(key) {
		d.idleSince = time.Time{}
		_ = d.conn.SendJSON(map[string]any{"t": "stop"})
	}
}

// Only accept presets offered by the console. Old clients omit these fields.
func initialQuality(m map[string]any) map[string]any {
	level, _ := m["level"].(string)
	if level != "low" && level != "mid" && level != "high" {
		return nil
	}
	switch max := m["max"].(type) {
	case float64: // JSON number
		switch max {
		case 540, 720, 1080, 1280:
			return map[string]any{"t": "quality", "level": level, "max": int(max)}
		}
	}
	return nil
}

func (h *Hub) touch(key string) {
	h.mu.Lock()
	if d := h.devices[key]; d != nil {
		d.seen = time.Now()
	}
	h.mu.Unlock()
}

func (h *Hub) setSnap(key string, conn *WSConn, b []byte) {
	var jpgW, jpgH int
	if cfg, err := jpeg.DecodeConfig(bytes.NewReader(b)); err == nil && cfg.Width > 0 && cfg.Height > 0 {
		jpgW, jpgH = cfg.Width, cfg.Height
	}
	needBroadcast := false
	h.mu.Lock()
	if d := h.devices[key]; d != nil && d.conn == conn {
		d.snap = bytes.Clone(b)
		d.snapAt = time.Now()
		if jpgW > 0 && jpgH > 0 && (d.Width <= 0 || d.Height <= 0) {
			d.Width, d.Height = jpgW, jpgH
			needBroadcast = true
		}
		h.saveMemoLocked(key, d)
		if d.snapReady != nil {
			close(d.snapReady)
			d.snapReady = nil
		}
	}
	h.mu.Unlock()
	if needBroadcast {
		go h.broadcastDevices()
	}
}

// findDevice 按账号 + 设备 ID 找内部 key；管理员可用任意账号的 ID。
func (h *Hub) findDevice(owner, id string) (string, *Device) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if owner != "*" {
		k := devKey(owner, id)
		if d := h.devices[k]; d != nil {
			return k, d
		}
		return "", nil
	}
	for k, d := range h.devices {
		if d.ID == id {
			return k, d
		}
	}
	return "", nil
}

func (d *Device) resetVideo() {
	d.sps, d.pps, d.params, d.keyframe, d.gop, d.genSnap = nil, nil, nil, nil, nil, nil
	d.lastKey, d.genFailKey = time.Time{}, time.Time{}
	d.videoInput = annexBStream{}
}

func (h *Hub) resetViewers(key string) {
	for c, st := range h.controls {
		if st.device == key {
			c.video.reset()
			st.awaitKey = false
		}
	}
}

// pushVideo parses legacy chunks across reads. Only confirmed access units go
// into the keyframe cache and the viewer queues. The hub lock orders delivery
// against detach, attach, resolution changes, and device replacement.
func (h *Hub) pushVideo(key string, conn *WSConn, p []byte) {
	now := time.Now()
	h.mu.Lock()
	defer h.mu.Unlock()
	d := h.devices[key]
	if d == nil || d.conn != conn || len(p) == 0 {
		return
	}
	d.bytesIn += uint64(len(p))
	d.lastAt = now
	units := [][]byte{p}
	if !d.accessUnits {
		var overflow bool
		units, overflow = d.videoInput.feed(p)
		if overflow {
			d.resetVideo()
			h.resetViewers(key)
			return
		}
	}
	for _, unit := range units {
		if len(unit) > maxAccessUnit {
			d.resetVideo()
			h.resetViewers(key)
			continue
		}
		data, idr, changed := d.acceptVideo(unit, now)
		if changed {
			h.resetViewers(key)
		}
		if len(data) == 0 {
			continue
		}
		for i, cap := range d.Caps {
			if cap == "need_auth" {
				d.Caps = append(d.Caps[:i], d.Caps[i+1:]...)
				go h.broadcastDevices()
				break
			}
		}
		var wire []byte
		for c, st := range h.controls {
			if st.device == key && (!st.awaitKey || idr) {
				if wire == nil {
					wire = buildFrame(2, data)
				}
				st.awaitKey = false
				_ = c.sendVideo(wire, idr, now)
			}
		}
	}
}

// acceptVideo caches complete, independently decodable IDRs. Standalone
// parameter updates invalidate any picture encoded with the previous settings.
func (d *Device) acceptVideo(unit []byte, now time.Time) (data []byte, key, changed bool) {
	var sps, pps []byte
	var vcl, idr bool
	nals := splitAnnexB(unit)
	for _, nal := range nals {
		switch nal[0] & 31 {
		case 7:
			if len(nal) <= 1024 {
				sps = nal
			}
		case 8:
			if len(nal) <= 1024 {
				pps = nal
			}
		case 5:
			vcl, idr = true, true
		case 1, 2, 3, 4:
			vcl = true
		}
	}
	spsChanged := len(sps) > 0 && len(d.sps) > 0 && !bytes.Equal(sps, d.sps)
	changed = spsChanged || len(pps) > 0 && len(d.pps) > 0 && !bytes.Equal(pps, d.pps)
	if changed {
		d.keyframe, d.gop, d.genSnap = nil, nil, nil
		d.lastKey = time.Time{}
		if spsChanged && len(pps) == 0 {
			d.pps = nil
		}
	}
	if len(sps) > 0 {
		d.sps = append(d.sps[:0], sps...)
	}
	if len(pps) > 0 {
		d.pps = append(d.pps[:0], pps...)
	}
	if len(sps) > 0 || len(pps) > 0 {
		d.params = nil
		if len(d.sps) > 0 && len(d.pps) > 0 {
			d.params = append(append(append(append([]byte(nil), annexBStart...), d.sps...), annexBStart...), d.pps...)
		}
	}
	if !vcl {
		return nil, false, changed
	}
	d.frames++
	if idr {
		if len(d.params) == 0 {
			return nil, false, changed
		}
		// Retain every slice while ensuring a newly attached decoder gets SPS/PPS first.
		data = append([]byte(nil), d.params...)
		for _, nal := range nals {
			if nal[0]&31 != 7 && nal[0]&31 != 8 {
				data = append(data, annexBStart...)
				data = append(data, nal...)
			}
		}
		d.keyframe = data
		d.gop = append([]byte(nil), data...)
		d.genSnap = nil
		d.keyfr++
		d.lastKey = now
		return data, true, changed
	}
	if len(d.gop) > 0 {
		if len(d.gop)+len(unit) <= maxAccessUnit {
			d.gop = append(d.gop, unit...)
		} else {
			d.gop = nil
		}
	}
	return unit, false, changed
}

// ageStr 把一个时间点渲染成「多久以前」，零值表示从未发生。
func ageStr(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	d := time.Since(t)
	if d < time.Second {
		return "now"
	}
	return d.Truncate(time.Second).String() + " ago"
}

// decodeJPEG 用 ffmpeg 从一段 Annex-B H.264 里解出第一帧并缩到 480 宽。
func decodeJPEG(h264 []byte) []byte {
	if len(h264) == 0 {
		return nil
	}
	// 追加 End-of-Sequence NAL (00 00 00 01 0a)，确保单帧 IDR 在 FFmpeg 8.x 下无需等待下一帧起始码即刻冲刷输出
	in := make([]byte, 0, len(h264)+5)
	in = append(in, h264...)
	in = append(in, 0x00, 0x00, 0x00, 0x01, 0x0a)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ffmpeg",
		"-hide_banner", "-loglevel", "error",
		"-f", "h264", "-i", "pipe:0",
		"-frames:v", "1", "-vf", "scale=480:-2",
		"-q:v", "5", "-f", "image2pipe", "-vcodec", "mjpeg", "pipe:1")
	cmd.Stdin = bytes.NewReader(in)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		log.Println("[snapshot] ffmpeg:", err, strings.TrimSpace(errb.String()))
		return nil
	}
	return out.Bytes()
}

func (h *Hub) snapshot(id string) ([]byte, time.Time) {
	h.mu.Lock()
	d := h.devices[id]
	if d == nil {
		if m, ok := h.memo[id]; ok && len(m.snap) > 0 {
			b, at := bytes.Clone(m.snap), m.snapAt
			h.mu.Unlock()
			return b, at
		}
		h.mu.Unlock()
		return nil, time.Time{}
	}
	// 设备主动上传的 JPEG 优先（更清晰、开销更低）
	if len(d.snap) > 0 && time.Since(d.snapAt) < 10*time.Second {
		b, at := d.snap, d.snapAt
		h.mu.Unlock()
		return append([]byte(nil), b...), at
	}
	// 服务端生成结果缓存 6s，避免多端设备墙轮询频繁拉起 ffmpeg
	if len(d.genSnap) > 0 && time.Since(d.genAt) < 6*time.Second {
		b, at := d.genSnap, d.genAt
		h.mu.Unlock()
		return append([]byte(nil), b...), at
	}
	// acceptVideo 已将所有分片重组为完整 SPS+PPS+IDR 的 d.keyframe（几十 KB），优先解码单帧 IDR 而非数 MB 的整段 GOP
	src := d.keyframe
	if len(src) == 0 {
		src = d.gop
	}
	keyAt := d.lastKey
	if len(src) > 0 && !keyAt.IsZero() && keyAt.Equal(d.genFailKey) {
		src = nil
	}
	gop := append([]byte(nil), src...)
	fallbackSnap, fallbackAt := bytes.Clone(d.snap), d.snapAt
	h.mu.Unlock()

	if len(gop) == 0 {
		return fallbackSnap, fallbackAt
	}
	jpg := decodeJPEG(gop)
	if len(jpg) == 0 {
		if !keyAt.IsZero() {
			h.mu.Lock()
			if cur := h.devices[id]; cur != nil && cur.lastKey.Equal(keyAt) {
				cur.genFailKey = keyAt
			}
			h.mu.Unlock()
		}
		return fallbackSnap, fallbackAt
	}
	now := time.Now()
	h.mu.Lock()
	if d := h.devices[id]; d != nil {
		d.genSnap = append([]byte(nil), jpg...)
		d.genAt = now
	}
	h.mu.Unlock()
	return jpg, now
}

// snapshotFresh 给设备列表页用的「按需抓图」。
//
// 设备只有在被 attach（有人在看画面）时才跑 screenrecord，空闲时 gop 是空的，
// 所以空闲设备直接用 root screencap / 无障碍截图拍一张 JPEG 回传；
// 但若当前设备正在被远控实时推流（例如正在打 60fps 游戏），绝不能下发 screencap 锁住
// Android SurfaceFlinger 抢帧导致游戏周期性掉帧，此时直接复用服务端缓存的关键帧解码缩略图。
func (h *Hub) snapshotFresh(ctx context.Context, key string, wait time.Duration) ([]byte, time.Time) {
	const freshness = 6 * time.Second
	h.mu.Lock()
	d := h.devices[key]
	if d == nil {
		if m, ok := h.memo[key]; ok && len(m.snap) > 0 {
			b, at := bytes.Clone(m.snap), m.snapAt
			h.mu.Unlock()
			return b, at
		}
		h.mu.Unlock()
		return nil, time.Time{}
	}
	old, oldAt := d.snap, d.snapAt
	now := time.Now()
	liveStreaming := h.watchedLocked(key) && now.Sub(d.lastAt) < 5*time.Second && (len(d.keyframe) > 0 || len(d.gop) > 0)
	if liveStreaming {
		h.mu.Unlock()
		if b, at := h.snapshot(key); len(b) > 0 {
			return b, at
		}
		return bytes.Clone(old), oldAt
	}
	online := d.conn != nil && now.Sub(d.seen) < 45*time.Second
	if ctx.Err() == nil && wait > 0 && online && slices.Contains(d.Caps, "snapshot") && now.Sub(oldAt) >= freshness &&
		now.Sub(d.snapAsk) >= freshness && d.conn.SendJSON(map[string]any{"t": "cmd", "c": "snapshot"}) == nil {
		d.snapAsk = now
		d.snapReady = make(chan struct{})
	}
	ready, remaining := d.snapReady, time.Until(d.snapAsk.Add(wait))
	h.mu.Unlock()

	if ready != nil && remaining > 0 {
		timer := time.NewTimer(remaining)
		defer timer.Stop()
		select {
		case <-ready:
		case <-timer.C:
		case <-ctx.Done():
		}
		h.mu.Lock()
		if h.devices[key] == d {
			old, oldAt = d.snap, d.snapAt
		}
		h.mu.Unlock()
	}
	return bytes.Clone(old), oldAt
}

func (h *Hub) fanoutEvent(key string, m map[string]any) {
	h.mu.Lock()
	targets := make([]*WSConn, 0)
	for c, st := range h.controls {
		if st.device == key {
			targets = append(targets, c)
		}
	}
	h.mu.Unlock()
	for _, c := range targets {
		_ = c.SendJSON(m)
	}
}

// ---------------------------------------------------------------- 设备通道

// ownerForRegister 解析被控端的账号凭据，支持三种入口：
//  1. 新版 App：register 帧带 username + password
//  2. WS URL 带 ?s=<登录会话>（Web 化的被控端）
//  3. 兼容旧版 1.0.x App：token 字段填 "账号:密码"；
//     或配置 legacy_owner 后继续使用旧的 device_token
func (h *Hub) ownerForRegister(m map[string]any, r *http.Request) (string, string) {
	if s := r.URL.Query().Get("s"); s != "" {
		if u := h.verifyUser(s); u != "" && u != "*" {
			return u, ""
		}
	}
	if u, _ := m["username"].(string); u != "" {
		p, _ := m["password"].(string)
		if h.accounts.Verify(u, p) {
			return u, ""
		}
		return "", "账号或密码错误"
	}
	if tok, _ := m["token"].(string); tok != "" {
		if i := strings.IndexByte(tok, ':'); i > 0 {
			u, p := tok[:i], tok[i+1:]
			if h.accounts.Verify(u, p) {
				return u, ""
			}
			return "", "账号或密码错误"
		}
		if h.cfg.DeviceToken != "" && h.cfg.LegacyOwner != "" &&
			hmac.Equal([]byte(tok), []byte(h.cfg.DeviceToken)) {
			return h.cfg.LegacyOwner, ""
		}
	}
	return "", "缺少账号凭据：请填写账号和密码"
}

func (h *Hub) handleDevice(w http.ResponseWriter, r *http.Request) {
	c, err := upgrade(w, r)
	if err != nil {
		log.Println("[device] upgrade:", err)
		return
	}
	defer c.Close()
	done := make(chan struct{})
	defer close(done)
	startPing(c, done)
	var key string
	registered := false
	for {
		op, p, err := c.readFrame()
		if err != nil {
			log.Printf("[device] read end key=%q err=%v", key, err)
			break
		}
		if op == 1 {
			var m map[string]any
			if json.Unmarshal(p, &m) != nil {
				continue
			}
			t, _ := m["t"].(string)
			switch t {
			case "register":
				owner, why := h.ownerForRegister(m, r)
				if owner == "" {
					_ = c.SendJSON(map[string]any{"t": "error", "msg": why})
					log.Printf("[device] register rejected: %s", why)
					return
				}
				id, _ := m["id"].(string)
				if id == "" {
					_ = c.SendJSON(map[string]any{"t": "error", "msg": "missing id"})
					return
				}
				name, _ := m["name"].(string)
				if name == "" {
					name = id
				}
				caps := []string{}
				if xs, ok := m["caps"].([]any); ok {
					for _, x := range xs {
						if s, ok := x.(string); ok {
							caps = append(caps, s)
						}
					}
				}
				wd, _ := m["width"].(float64)
				ht, _ := m["height"].(float64)
				rooted, _ := m["rooted"].(bool)
				key = devKey(owner, id)
				h.mu.Lock()
				if old := h.devices[key]; old != nil {
					h.saveMemoLocked(key, old)
					if old.conn != c {
						old.conn.Close()
					}
				}
				memo := h.memo[key]
				regW, regH := int(wd), int(ht)
				if regW <= 0 || regH <= 0 {
					regW, regH = memo.width, memo.height
				}
				dev := &Device{
					ID: id, Owner: owner, Name: name, Caps: caps,
					Width: regW, Height: regH, Rooted: rooted,
					conn: c, seen: time.Now(),
					snap: memo.snap, snapAt: memo.snapAt,
					accessUnits: !rooted && slices.Contains(caps, "h264-au"),
				}
				h.devices[key] = dev
				h.saveMemoLocked(key, dev)
				h.mu.Unlock()
				registered = true
				_ = c.SendJSON(map[string]any{"t": "registered", "id": id, "owner": owner})
				if lan, ok := m["lan_ip"].(string); ok && lan != "" {
					h.mu.Lock()
					if d := h.devices[key]; d != nil {
						d.LAN = lan
					}
					h.mu.Unlock()
				}
				log.Printf("[device] registered owner=%s id=%s name=%s caps=%v lan=%v",
					owner, id, name, caps, m["lan_ip"])
				h.broadcastDevices()
				// 设备重连（网络抖动/进程被冻结后恢复）时，若还有控制端挂在这台设备上，
				// 要立刻补一条 start，否则采集不会重启，用户看到的就是「重连了但画面是黑的」。
				started := time.Now()
				h.mu.Lock()
				reconnected := h.devices[key]
				stillWatched := false
				for _, st := range h.controls {
					if st.device == key {
						stillWatched = true
						break
					}
				}
				if stillWatched && reconnected != nil && reconnected.conn == c {
					h.resetViewers(key)
					reconnected.coldStart = started
				}
				h.mu.Unlock()
				if stillWatched && reconnected != nil && reconnected.conn == c {
					_ = h.sendToDevice(key, map[string]any{"t": "start"})
					time.AfterFunc(coldStartGrace, func() { h.checkColdStart(devKey(owner, id), reconnected, started) })
					log.Printf("[device] re-attached controls, resent start key=%q", key)
				}
			case "heartbeat":
				if registered {
					h.touch(key)
				}
			case "video-source":
				if registered {
					h.mu.Lock()
					if d := h.devices[key]; d != nil && d.conn == c {
						complete, _ := m["complete"].(bool)
						d.resetVideo()
						d.accessUnits = complete
						h.resetViewers(key)
					}
					h.mu.Unlock()
				}
			case "meta":
				if registered {
					wd, _ := m["width"].(float64)
					ht, _ := m["height"].(float64)
					metaChanged := false
					h.mu.Lock()
					if d := h.devices[key]; d != nil && d.conn == c {
						nw, nh := int(wd), int(ht)
						if nw > 0 && nh > 0 && (nw != d.Width || nh != d.Height) {
							d.resetVideo()
							h.resetViewers(key)
							if d.Width <= 0 || d.Height <= 0 || (d.Width > d.Height) != (nw > nh) {
								metaChanged = true
							}
							d.Width, d.Height = nw, nh
						}
						d.seen = time.Now()
						h.saveMemoLocked(key, d)
					}
					h.mu.Unlock()
					if metaChanged {
						go h.broadcastDevices()
					}
				}
			case "snapshot":
				if registered {
					s, _ := m["jpg"].(string)
					if b, err := base64.StdEncoding.DecodeString(s); err == nil && len(b) > 0 {
						h.setSnap(key, c, b)
					}
				}
			case "event":
				if registered {
					h.fanoutEvent(key, m)
				}
			case "rtc":
				// WebRTC 信令：answer / ICE candidate 由设备回给所有在看的控制端
				if registered {
					h.fanoutEvent(key, m)
				}
			case "clip":
				// 设备回传的剪贴板内容
				if registered {
					h.fanoutEvent(key, m)
				}
			case "file":
				// 设备回传的文件分片流控确认 (ack) 与落盘目标回执 (saved / error)
				if registered {
					h.fanoutEvent(key, m)
				}
			case "stat":
				// 设备每 15s 上报一次运行状态，直接进日志，远程就能看出是不是卡了
				if registered {
					log.Printf("[stat] key=%q frames=%v capturing=%v quality=%v max=%v idle=%vms rtc=%v inject=%v",
						key, m["frames"], m["capturing"], m["quality"], m["max"],
						m["idleMs"], m["rtc"], m["inject"])
				}
			case "log":
				if registered {
					log.Printf("[devlog] key=%q %v", key, m["msg"])
				}
			}
		} else if op == 2 && registered {
			h.pushVideo(key, c, p)
		}
		if registered {
			h.touch(key)
		}
	}
	if registered {
		h.mu.Lock()
		if d := h.devices[key]; d != nil && d.conn == c {
			h.saveMemoLocked(key, d)
			delete(h.devices, key)
		}
		h.mu.Unlock()
		log.Printf("[device] offline key=%q", key)
		h.broadcastDevices()
	}
}

// ---------------------------------------------------------------- 控制通道

func (h *Hub) handleControl(w http.ResponseWriter, r *http.Request) {
	owner := h.verifyUser(sessionFrom(r))
	if owner == "" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	c, err := upgrade(w, r)
	if err != nil {
		log.Println("[control] upgrade:", err)
		return
	}
	defer c.Close()
	done := make(chan struct{})
	defer close(done)
	startPing(c, done)
	st := &controlState{owner: owner}
	h.mu.Lock()
	h.controls[c] = st
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.controls, c)
		h.detachViewerLocked(st, true)
		h.mu.Unlock()
	}()
	_ = c.SendJSON(map[string]any{"t": "devices", "list": h.list(owner), "account": owner})
	for {
		op, p, err := c.readFrame()
		if err != nil {
			log.Printf("[control] read end owner=%s ip=%s err=%v", owner, clientIP(r), err)
			break
		}
		if op != 1 {
			continue
		}
		var m map[string]any
		if json.Unmarshal(p, &m) != nil {
			continue
		}
		t, _ := m["t"].(string)
		switch t {
		case "devices":
			_ = c.SendJSON(map[string]any{"t": "devices", "list": h.list(owner), "account": owner})
		case "attach":
			id, _ := m["device"].(string)
			key, d := h.findDevice(owner, id)
			if d == nil {
				_ = c.SendJSON(map[string]any{"t": "error", "msg": "设备不在线或不属于当前账号"})
				continue
			}
			started := time.Now()
			h.mu.Lock()
			if h.devices[key] != d {
				h.mu.Unlock()
				_ = c.SendJSON(map[string]any{"t": "error", "msg": "设备正在重连，请重试"})
				continue
			}
			if st.device != "" && st.device != key {
				h.detachViewerLocked(st, false)
			}
			fromGrace := !d.idleSince.IsZero()
			alreadyWatched := h.watchedLocked(key)
			warm := fromGrace || alreadyWatched
			d.idleSince = time.Time{}
			if !warm {
				d.resetVideo()
			}
			checkStartup := !warm || (fromGrace && len(d.keyframe) == 0)
			if checkStartup {
				d.coldStart = started
			}
			c.video.reset()
			st.device, st.awaitKey = key, false
			q := initialQuality(m)
			// The first (or sole grace-reattaching) viewer picks initial quality. A second concurrent viewer shouldn't restart capture.
			qualityQueued := q != nil
			if !alreadyWatched && q != nil {
				qualityQueued = d.conn.SendJSON(q) == nil
			}
			_ = c.SendJSON(map[string]any{
				"t": "attached", "device": id, "videoFrames": true,
				"width": d.Width, "height": d.Height,
				"caps": d.Caps, "rooted": d.Rooted, "qualityQueued": qualityQueued,
			})
			if warm && len(d.keyframe) > 0 {
				_ = c.sendVideo(buildFrame(2, d.keyframe), true, started)
				st.awaitKey = true
			}
			if !warm {
				_ = d.conn.SendJSON(map[string]any{"t": "start"})
			}
			h.mu.Unlock()
			if checkStartup {
				time.AfterFunc(coldStartGrace, func() { h.checkColdStart(key, d, started) })
			}
		case "detach":
			h.mu.Lock()
			h.detachViewerLocked(st, false)
			c.video.reset()
			h.mu.Unlock()
		case "ping":
			// 控制端算 RTT 用：原样回声，不落库不广播
			_ = c.SendJSON(map[string]any{"t": "pong", "ts": m["ts"]})
		case "touch", "key", "cmd", "rtc", "relay", "quality", "pinch", "clip", "text", "file", "scroll2":
			h.mu.Lock()
			key := st.device
			h.mu.Unlock()
			if key != "" {
				_ = h.sendToDevice(key, m)
			}
		case "snapshot":
			id, _ := m["device"].(string)
			if id == "" {
				h.mu.Lock()
				k := st.device
				h.mu.Unlock()
				if i := strings.IndexByte(k, 0); i >= 0 {
					id = k[i+1:]
				}
			}
			key, _ := h.findDevice(owner, id)
			if key == "" {
				_ = c.SendJSON(map[string]any{"t": "snapshot", "device": id, "jpg": ""})
				continue
			}
			b, at := h.snapshot(key)
			msg := map[string]any{"t": "snapshot", "device": id, "jpg": ""}
			if len(b) > 0 {
				msg["jpg"] = base64.StdEncoding.EncodeToString(b)
				msg["age"] = int(time.Since(at).Seconds())
			}
			_ = c.SendJSON(msg)
		}
	}
}

// ---------------------------------------------------------------- HTTP

func (h *Hub) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		h.mu.Lock()
		n := len(h.devices)
		h.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true, "devices": n, "accounts": h.accounts.Count(),
			"signup": h.cfg.signupOpen(), "ts": time.Now().Unix(),
		})
	})
	// 仅限本机（NAS 上 curl 127.0.0.1）的排障接口：黑屏时用来确认「流本身能不能解码」。
	// 不做鉴权，因此必须挡掉所有外部来源。
	mux.HandleFunc("/api/diag/device", func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		if host != "127.0.0.1" && host != "::1" {
			http.NotFound(w, r)
			return
		}
		id := r.URL.Query().Get("id")
		h.mu.Lock()
		var d *Device
		var key string
		for k, v := range h.devices {
			if v.ID == id {
				d, key = v, k
				break
			}
		}
		if d == nil {
			h.mu.Unlock()
			http.Error(w, "no such device", http.StatusNotFound)
			return
		}
		gop := append([]byte(nil), d.gop...)
		params := append([]byte(nil), d.params...)
		out := map[string]any{
			"id": d.ID, "key": strings.ReplaceAll(key, "\x00", "/"),
			"name": d.Name, "width": d.Width, "height": d.Height, "rooted": d.Rooted,
			"frames": d.frames, "keys": d.keyfr, "bytes": d.bytesIn,
			"gopBytes": len(gop), "paramsBytes": len(params),
			"lastFrameAge": ageStr(d.lastAt), "lastKeyAge": ageStr(d.lastKey),
			"cachedSnap": len(d.snap),
		}
		h.mu.Unlock()
		if jpg := decodeJPEG(gop); len(jpg) > 0 {
			out["jpeg"] = base64.StdEncoding.EncodeToString(jpg)
			out["jpegBytes"] = len(jpg)
		}
		if r.URL.Query().Get("raw") == "1" && len(gop) > 0 {
			out["h264"] = base64.StdEncoding.EncodeToString(gop)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("/api/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"signup": h.cfg.signupOpen(), "invite": h.cfg.InviteCode != "",
			"accounts": h.accounts.Count(),
			"rtc":      len(h.cfg.RTC) > 0,
			"rtcOn":    h.cfg.rtcEnabled(),
			"lan":      localIPs(),
		})
	})
	// ICE 配置：控制端/被控端建连前先取这里，STUN 在前、TURN 在最后兜底。
	// 只有登录后的会话能取，避免 TURN 凭据被白嫖。
	mux.HandleFunc("/api/rtc", func(w http.ResponseWriter, r *http.Request) {
		if h.verifyUser(sessionFrom(r)) == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		ice := h.cfg.RTC
		if len(ice) == 0 {
			ice = []map[string]any{{"urls": []string{
				"stun:stun.l.google.com:19302", "stun:stun.qq.com:3478",
			}}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"iceServers": ice})
	})
	mux.HandleFunc("/api/register", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Username string `json:"username"`
			Password string `json:"password"`
			Invite   string `json:"invite"`
		}
		if json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req) != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if err := h.accounts.Register(req.Username, req.Password, req.Invite,
			h.cfg.InviteCode, h.cfg.signupOpen()); err != nil {
			code := http.StatusBadRequest
			if err == errSignupOff {
				code = http.StatusForbidden
			}
			http.Error(w, err.Error(), code)
			return
		}
		s := h.signUser(req.Username, sessionTTL)
		h.setSessionCookie(w, r, s)
		log.Printf("[account] registered user=%s ip=%s total=%d", req.Username, clientIP(r), h.accounts.Count())
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true, "session": s, "username": req.Username,
		})
	})
	mux.HandleFunc("/api/login", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Username string `json:"username"`
			Password string `json:"password"`
			Token    string `json:"token"` // 兼容运维管理员 / 旧脚本
		}
		if json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req) != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		user := ""
		switch {
		case req.Username != "":
			if h.accounts.Verify(req.Username, req.Password) {
				user = req.Username
			}
		case req.Token != "" && h.cfg.ControlToken != "":
			if hmac.Equal([]byte(req.Token), []byte(h.cfg.ControlToken)) {
				user = "*" // 运维管理员，可见全部账号设备，仅用于部署/自检
			}
		}
		if user == "" {
			http.Error(w, "账号或密码错误", http.StatusUnauthorized)
			return
		}
		s := h.signUser(user, sessionTTL)
		h.setSessionCookie(w, r, s)
		log.Printf("[account] login user=%s ip=%s", user, clientIP(r))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true, "session": s, "username": user, "admin": user == "*",
		})
	})
	mux.HandleFunc("/api/me", func(w http.ResponseWriter, r *http.Request) {
		u := h.verifyUser(sessionFrom(r))
		if u == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"username": u, "admin": u == "*", "signup": h.cfg.signupOpen(),
		})
	})
	mux.HandleFunc("/api/devices", func(w http.ResponseWriter, r *http.Request) {
		owner := h.verifyUser(sessionFrom(r))
		if owner == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"devices": h.list(owner), "account": owner,
		})
	})
	mux.HandleFunc("/api/snapshot", func(w http.ResponseWriter, r *http.Request) {
		owner := h.verifyUser(sessionFrom(r))
		if owner == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		id := r.URL.Query().Get("id")
		key, _ := h.findDevice(owner, id)
		if key == "" && owner != "*" && id != "" {
			cand := devKey(owner, id)
			h.mu.Lock()
			if _, ok := h.memo[cand]; ok {
				key = cand
			}
			h.mu.Unlock()
		}
		if key == "" {
			http.Error(w, "no such device", http.StatusNotFound)
			return
		}
		// r=1：列表页缩略图。设备没在跑采集时主动让它拍一张，最多等 1.8s。
		q := r.URL.Query()
		refresh := q.Get("r") == "1" || q.Get("refresh") == "1"
		var b []byte
		var at time.Time
		if refresh {
			b, at = h.snapshotFresh(r.Context(), key, 1800*time.Millisecond)
			if len(b) == 0 {
				// 设备来不及拍（离线 / 不支持）时，退回落已有缓存，别让卡片空着
				b, at = h.snapshot(key)
			}
		} else {
			b, at = h.snapshot(key)
		}
		if len(b) == 0 {
			http.Error(w, "no snapshot", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "no-store")
		if !at.IsZero() {
			w.Header().Set("X-Snapshot-Age", strconv.Itoa(int(time.Since(at).Seconds())))
		}
		_, _ = w.Write(b)
	})
	mux.HandleFunc("/api/logout", func(w http.ResponseWriter, r *http.Request) {
		secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
		http.SetCookie(w, &http.Cookie{Name: "padrelay_session", Value: "", Path: "/",
			HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode, MaxAge: -1})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	mux.HandleFunc("/api/hls/", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "HLS egress requires an ffmpeg transmux sidecar; see README", http.StatusNotImplemented)
	})
	// 官网展示的安装包信息：版本号来自 download/version.json，大小与摘要按文件实时算。
	mux.HandleFunc("/api/app", func(w http.ResponseWriter, r *http.Request) {
		m := h.appMeta()
		if m == nil {
			http.Error(w, "apk not published", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, max-age=60")
		_ = json.NewEncoder(w).Encode(m)
	})
	// 安装包下载：唯一的公开二进制，其余控制能力一律要求登录。
	mux.HandleFunc("/download/padrelay.apk", func(w http.ResponseWriter, r *http.Request) {
		p := filepath.Join(h.cfg.WebDir, "download", "PadRelay.apk")
		st, err := os.Stat(p)
		if err != nil || st.IsDir() {
			http.NotFound(w, r)
			return
		}
		name := "PadRelay-" + h.appVersion() + ".apk"
		w.Header().Set("Content-Type", "application/vnd.android.package-archive")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		w.Header().Set("Cache-Control", "public, max-age=300")
		http.ServeFile(w, r, p)
	})
	// 控制台入口：登录门禁在这里，未登录直接回官网登录框。
	mux.HandleFunc("/console", func(w http.ResponseWriter, r *http.Request) {
		sess := sessionFrom(r)
		if sess == "" || h.verifyUser(sess) == "" {
			http.Redirect(w, r, "/?login=1&next=%2Fconsole", http.StatusFound)
			return
		}
		// App 的 WebView 是独立 Cookie 仓库，登录态只存在原生侧（okhttp），
		// 这里把 URL 上的 ?s= 落成 Cookie，页面里的 /api/me、/api/snapshot 才带得上身份。
		if c, err := r.Cookie("padrelay_session"); err != nil || c.Value != sess {
			h.setSessionCookie(w, r, sess)
		}
		w.Header().Set("Cache-Control", "no-store")
		http.ServeFile(w, r, filepath.Join(h.cfg.WebDir, "console.html"))
	})
	mux.HandleFunc("/ws/device", h.handleDevice)
	mux.HandleFunc("/ws/control", h.handleControl)
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 兼容旧版 App：控制页入口曾经是 /?s=<会话>&device=<id>，
		// 官网化之后 / 是产品介绍页，必须转回 /console，否则点设备就落到官网上。
		if r.URL.Path == "/" {
			if qs := r.URL.Query().Get("s"); qs != "" {
				if h.verifyUser(qs) == "" {
					// 会话过期：给官网登录框，而不是让用户停在一个「点了没反应」的页面上
					http.Redirect(w, r, "/?login=1&next=%2Fconsole", http.StatusFound)
					return
				}
				http.Redirect(w, r, "/console?"+r.URL.RawQuery, http.StatusFound)
				return
			}
		}
		if r.URL.Path != "/" {
			rel := strings.TrimPrefix(filepath.Clean("/"+r.URL.Path), "/")
			// 不允许跳出 web 根目录
			if rel != "" && !strings.HasPrefix(rel, "..") {
				p := filepath.Join(h.cfg.WebDir, rel)
				if st, err := os.Stat(p); err == nil && !st.IsDir() {
					http.ServeFile(w, r, p)
					return
				}
			}
			// 带扩展名的按 404 处理，避免把 .js/.png 的拼写错误也喂成 HTML
			if strings.Contains(path.Base(rel), ".") {
				http.NotFound(w, r)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, filepath.Join(h.cfg.WebDir, "index.html"))
	}))
	return mux
}

// appVersion / appMeta 把「发布物」和「服务端二进制」解耦：
// 换 APK 只需要替换 web/download 下的文件 + version.json，不必重新编译服务端。
func (h *Hub) appVersion() string {
	b, err := os.ReadFile(filepath.Join(h.cfg.WebDir, "download", "version.json"))
	if err != nil {
		return "1.1.3"
	}
	var v struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(b, &v) != nil || v.Version == "" {
		return "1.1.3"
	}
	return v.Version
}

func (h *Hub) appMeta() map[string]any {
	dir := filepath.Join(h.cfg.WebDir, "download")
	p := filepath.Join(dir, "PadRelay.apk")
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return nil
	}
	out := map[string]any{
		"version": h.appVersion(),
		"size":    st.Size(),
		"url":     "/download/padrelay.apk",
		"updated": st.ModTime().Format("2006-01-02"),
	}
	if b, err := os.ReadFile(filepath.Join(dir, "version.json")); err == nil {
		var v map[string]any
		if json.Unmarshal(b, &v) == nil {
			for k, val := range v {
				if k != "version" {
					out[k] = val
				}
			}
		}
	}
	// 摘要按文件指纹缓存：换 APK 只替换 web/download 下的文件即可，服务端不用重启
	key := st.ModTime().String() + ":" + strconv.FormatInt(st.Size(), 10)
	h.appMu.Lock()
	if h.appKey != key {
		if sum, err := fileSHA256(p); err == nil {
			h.appKey, h.appSHA, h.appSize = key, sum, st.Size()
		}
	}
	sha, size := h.appSHA, h.appSize
	h.appMu.Unlock()
	if sha != "" && size == st.Size() {
		out["sha256"] = sha
	}
	return out
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	hh := sha256.New()
	if _, err := io.Copy(hh, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(hh.Sum(nil)), nil
}

func main() {
	cfgPath := "config.json"
	if v := os.Getenv("PADRELAY_CONFIG"); v != "" {
		cfgPath = v
	}
	cfg := loadConfig(cfgPath)
	accounts, err := openAccounts(cfg.AccountsPath)
	if err != nil {
		log.Fatalf("open accounts: %v", err)
	}
	log.Printf("[padrelay] accounts=%d signup=%v invite=%v file=%s",
		accounts.Count(), cfg.signupOpen(), cfg.InviteCode != "", cfg.AccountsPath)
	h := &Hub{
		devices:  make(map[string]*Device),
		controls: make(map[*WSConn]*controlState),
		cfg:      cfg,
		accounts: accounts,
	}
	go func() {
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for range t.C {
			now := time.Now()
			changed := false
			h.mu.Lock()
			for id, d := range h.devices {
				if now.Sub(d.seen) > 90*time.Second {
					d.conn.Close()
					delete(h.devices, id)
					changed = true
					log.Printf("[device] expired id=%s", id)
				}
			}
			h.mu.Unlock()
			if changed {
				h.broadcastDevices()
			}
		}
	}()
	log.Printf("[padrelay] listening %s (web=%s)", cfg.Addr, cfg.WebDir)
	// 有控制端在 attach 时，每 5 秒打一行帧统计：
	// 黑屏排查时这行日志能直接区分「设备没出帧」「只出 P 帧」「帧来了但解不了」。
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		prev := map[string]struct {
			f, k, b uint64
			at      time.Time
		}{}
		for range t.C {
			h.mu.Lock()
			type row struct {
				key string
				f   uint64
				k   uint64
				b   uint64
				gop int
				at  time.Time
			}
			rows := make([]row, 0, 4)
			watched := map[string]bool{}
			for _, st := range h.controls {
				if st.device == "" {
					continue
				}
				watched[st.device] = true
				if d := h.devices[st.device]; d != nil {
					rows = append(rows, row{st.device, d.frames, d.keyfr, d.bytesIn, len(d.gop), d.lastAt})
				}
			}
			h.mu.Unlock()
			now := time.Now()
			for k := range prev {
				if !watched[k] {
					delete(prev, k)
				}
			}
			for _, r := range rows {
				p, ok := prev[r.key]
				prev[r.key] = struct {
					f, k, b uint64
					at      time.Time
				}{r.f, r.k, r.b, now}
				if !ok {
					continue
				}
				secs := now.Sub(p.at).Seconds()
				if secs <= 0 {
					continue
				}
				log.Printf("[frame] dev=%s fps=%.1f kbps=%.0f keys=%d gop=%dB idle=%s",
					strings.ReplaceAll(r.key, "\x00", "/"), float64(r.f-p.f)/secs,
					float64(r.b-p.b)/secs/1024, r.k-p.k, r.gop, ageStr(r.at))
			}
		}
	}()
	srv := &http.Server{
		Addr: cfg.Addr, Handler: h.routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Fatal(srv.ListenAndServe())
}
