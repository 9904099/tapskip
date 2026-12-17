// Package deskbridge serves the trustworthy local workbench for a Windows
// controlled workstation. It reverse-proxies a remote TapSkip Hub and executes
// only explicitly granted system input on this local machine.
package deskbridge

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"tapskip.local/client/internal/native"
)

// Bridge is a loopback-only workbench for one remote Hub origin.
type Bridge struct {
	URL      string
	http     *http.Server
	listener net.Listener
	base     *url.URL
	proxy    *httputil.ReverseProxy
	assets   fs.FS
	secret   string
	client   *http.Client
}

// Start opens a loopback server serving the embedded workspace and proxying
// /api/ (including WebSocket /api/live) to upstream. System input never crosses
// to the remote Hub: /api/native-input is bound to the per-launch secret and
// applied through this machine's native backend.
func Start(upstream string, assets fs.FS) (*Bridge, error) {
	u, err := url.Parse(strings.TrimSuffix(strings.TrimSpace(upstream), "/"))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil ||
		u.Path != "" || u.RawQuery != "" {
		return nil, errors.New("远端 Hub 地址须为 HTTPS 根地址")
	}
	if u.Scheme == "http" && !isLoopbackHost(u.Hostname()) {
		return nil, errors.New("非回环 Hub 必须使用 HTTPS")
	}
	key := make([]byte, 24)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	b := &Bridge{base: u, assets: assets, secret: hex.EncodeToString(key)}
	target := *u
	b.proxy = httputil.NewSingleHostReverseProxy(&target)
	orig := b.proxy.Transport
	tr, ok := orig.(*http.Transport)
	if !ok {
		tr = http.DefaultTransport.(*http.Transport).Clone()
	}
	tr = tr.Clone()
	b.proxy.Transport = tr
	b.client = &http.Client{Transport: tr, Timeout: 4 * time.Second}
	b.proxy.ModifyResponse = func(res *http.Response) error {
		// The local browser uses HTTP loopback; upstream Secure cookies must
		// still be stored and replayed through this proxy.
		if set := res.Header.Values("Set-Cookie"); len(set) > 0 {
			res.Header.Del("Set-Cookie")
			for _, c := range set {
				res.Header.Add("Set-Cookie", strings.ReplaceAll(c, "; Secure", ""))
			}
		}
		return nil
	}
	b.proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "远端 Hub 连接失败"})
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	b.listener = ln
	b.URL = "http://" + ln.Addr().String()
	b.http = &http.Server{Handler: b, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 90 * time.Second}
	go func() { _ = b.http.Serve(ln) }()
	return b, nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func (b *Bridge) Close() error {
	if b == nil || b.http == nil {
		return nil
	}
	err := b.http.Close()
	_ = native.Release()
	return err
}

func (b *Bridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	localHost := b.listener.Addr().String()
	if r.Host != localHost && r.Host != "localhost:"+portOnly(localHost) {
		http.Error(w, "Invalid Host", http.StatusMisdirectedRequest)
		return
	}
	if r.URL.Path == "/__tapskip_bridge.js" {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method", http.StatusMethodNotAllowed)
			return
		}
		if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
			http.Error(w, "cross-site bridge script", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		server := b.base.Scheme + "://" + b.base.Host
		_, _ = io.WriteString(w, "window.__TAPSKIP_BRIDGE__=Object.freeze({secret:"+jsonString(b.secret)+",server:"+jsonString(server)+"});\n")
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		if r.URL.Path == "/api/native-input" {
			b.nativeInput(w, r)
			return
		}
		b.forward(w, r)
		return
	}
	b.static(w, r)
}

func portOnly(addr string) string {
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return ""
	}
	return p
}

func jsonString(v string) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

func (b *Bridge) static(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" {
		name = "index.html"
	}
	if name != "index.html" && !(strings.HasPrefix(name, "assets/") && fs.ValidPath(name)) {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(b.assets, "webdist/"+name)
	if err != nil {
		// Standalone bridge tests can point directly at the Vite output
		// directory; the desktop launcher embeds it under webdist/.
		data, err = fs.ReadFile(b.assets, name)
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'; script-src 'self'; style-src 'self'; img-src 'self' blob: data:; media-src 'self' blob:; worker-src 'self' blob:; connect-src 'self' blob: ws://"+r.Host+" wss://"+r.Host)
	h.Set("Permissions-Policy", "display-capture=(self), camera=(), microphone=(), geolocation=(), payment=(), usb=(), serial=(), hid=(), bluetooth=(), clipboard-read=()")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	if name == "index.html" {
		h.Set("Content-Type", "text/html; charset=utf-8")
		html := strings.Replace(string(data), "<head>", `<head><script src="/__tapskip_bridge.js"></script>`, 1)
		_, _ = io.WriteString(w, html)
		return
	}
	if strings.HasSuffix(name, ".js") {
		h.Set("Content-Type", "text/javascript; charset=utf-8")
	} else if strings.HasSuffix(name, ".css") {
		h.Set("Content-Type", "text/css; charset=utf-8")
	}
	_, _ = w.Write(data)
}

func (b *Bridge) forward(w http.ResponseWriter, r *http.Request) {
	if origin := r.Header.Get("Origin"); origin != "" {
		if origin != "http://"+r.Host && origin != "https://"+r.Host {
			http.Error(w, "Invalid Origin", http.StatusForbidden)
			return
		}
	}
	// The upstream Hub verifies that API/WS requests originate from its own
	// origin. Present the proxied request as the upstream origin while the
	// local browser keeps a same-origin, loopback-only session.
	clone := r.Clone(r.Context())
	clone.Header = r.Header.Clone()
	clone.Header.Set("Origin", b.base.Scheme+"://"+b.base.Host)
	clone.Header.Set("Referer", b.base.Scheme+"://"+b.base.Host+"/")
	clone.Host = b.base.Host
	b.proxy.ServeHTTP(w, clone)
}

func (b *Bridge) nativeInput(w http.ResponseWriter, r *http.Request) {
	fail := func(code int, msg string) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		fail(http.StatusMethodNotAllowed, "系统输入请求方式错误")
		return
	}
	if origin := r.Header.Get("Origin"); origin != "http://"+r.Host && origin != "https://"+r.Host {
		fail(http.StatusForbidden, "请从本机页面发起系统输入")
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-TapSkip-Bridge")), []byte(b.secret)) != 1 {
		fail(http.StatusForbidden, "本机系统输入桥未授权")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
	if err != nil {
		fail(http.StatusBadRequest, "系统输入请求过大")
		return
	}
	var req struct {
		ID    string          `json:"id"`
		Token string          `json:"token"`
		Event json.RawMessage `json:"event"`
	}
	if json.Unmarshal(body, &req) != nil || len(req.Event) > 4096 || req.ID == "" {
		fail(http.StatusBadRequest, "系统输入请求格式错误")
		return
	}
	var event map[string]any
	if json.Unmarshal(req.Event, &event) != nil || event["type"] != "sys" || event["id"] != req.ID {
		fail(http.StatusBadRequest, "系统输入事件错误")
		return
	}
	if event["action"] == "release" {
		if err := native.Release(); err != nil {
			fail(http.StatusBadRequest, err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = io.WriteString(w, `{"ok":"true"}`)
		return
	}
	if req.Token == "" {
		fail(http.StatusBadRequest, "系统输入请求格式错误")
		return
	}
	// The remote Hub still owns the session and token rotation. Recheck before
	// every local injection so a bridge cannot execute after revocation.
	check, _ := json.Marshal(map[string]string{"id": req.ID, "token": req.Token})
	verify, err := http.NewRequestWithContext(r.Context(), http.MethodPost,
		b.base.Scheme+"://"+b.base.Host+"/api/native-input-check", bytes.NewReader(check))
	if err != nil {
		fail(http.StatusBadGateway, "远端 Hub 授权校验失败")
		return
	}
	verify.Host = b.base.Host
	verify.Header.Set("Origin", b.base.Scheme+"://"+b.base.Host)
	verify.Header.Set("Content-Type", "application/json")
	if cookie := r.Header.Get("Cookie"); cookie != "" {
		verify.Header.Set("Cookie", cookie)
	}
	resp, err := b.client.Do(verify)
	if err != nil {
		fail(http.StatusBadGateway, "远端 Hub 连接失败")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized {
			fail(http.StatusForbidden, "系统控制许可已撤销")
		} else {
			fail(http.StatusBadGateway, "远端 Hub 授权校验失败")
		}
		return
	}
	if err := native.Apply(event); err != nil {
		fail(http.StatusBadRequest, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = io.WriteString(w, `{"ok":"true"}`)
}
