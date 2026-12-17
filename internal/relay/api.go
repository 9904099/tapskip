// Package relay provides same-account, attended sharing and in-app annotations.
package relay

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

const (
	cookieName    = "tapskip_session"
	loginLifetime = 24 * time.Hour
)

var usernamePattern = regexp.MustCompile(`^[\p{L}\p{N}_.@-]{1,32}$`)

type server struct {
	directory  Directory
	signup     bool
	file       string
	accountsMu sync.Mutex // Disk I/O never holds the live relay lock.
	accounts   map[string]string
	hashing    chan struct{}

	mu         sync.Mutex
	closed     bool
	logins     map[string]*login
	devices    map[string]map[string]*client // username -> connection ID -> client
	authWindow time.Time
	attempts   map[string]int
}

type login struct {
	username string
	expires  time.Time
	timer    *time.Timer
}

// New serves /api/ without stripping the prefix. Give each instance a private
// data directory. The returned handler also implements io.Closer for shutdown.
func New(dataDir string, signup bool) (http.Handler, error) {
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return nil, err
	}
	s := &server{
		file: filepath.Join(dataDir, "accounts.json"), signup: signup,
		accounts: make(map[string]string), hashing: make(chan struct{}, 4),
		logins: make(map[string]*login), devices: make(map[string]map[string]*client),
	}
	data, err := os.ReadFile(s.file)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(data, &s.accounts) != nil || s.accounts == nil {
		return nil, errors.New("账号文件格式错误")
	}
	for name, hash := range s.accounts {
		if _, err := bcrypt.Cost([]byte(hash)); err != nil || !usernamePattern.MatchString(name) {
			return nil, errors.New("账号文件含无效记录")
		}
	}
	return s, nil
}

func (s *server) saveAccounts() error {
	f, err := os.CreateTemp(filepath.Dir(s.file), ".accounts-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(s.accounts)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), s.file)
}

func randomID(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func sameOrigin(r *http.Request) bool {
	scheme := "http://"
	if r.TLS != nil {
		scheme = "https://"
	}
	origins := r.Header.Values("Origin")
	return len(origins) == 1 && r.Host != "" && strings.EqualFold(origins[0], scheme+r.Host)
}

func respond(w http.ResponseWriter, status int, key, value string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{key: value})
}

func decode(data []byte, v any) bool {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	return utf8.Valid(data) && d.Decode(v) == nil && d.Decode(new(any)) == io.EOF
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	method := http.MethodPost
	switch r.URL.Path {
	case "/api/me", "/api/live", "/api/legacy-directory":
		method = http.MethodGet
	case "/api/register", "/api/login", "/api/logout":
	case "/api/native-input", "/api/native-input-check":
		if r.Method != http.MethodPost || !sameOrigin(r) {
			respond(w, 403, "error", "请从本站发起请求")
			return
		}
		token := ""
		if c, err := r.Cookie(cookieName); err == nil {
			token = c.Value
		}
		s.mu.Lock()
		l := s.logins[token]
		if s.closed {
			s.mu.Unlock()
			respond(w, 503, "error", "服务已停止")
			return
		}
		s.mu.Unlock()
		if l == nil || !time.Now().Before(l.expires) {
			respond(w, 401, "error", "请先登录")
			return
		}
		if r.URL.Path == "/api/native-input-check" {
			s.nativeCheck(w, l, r)
		} else {
			s.nativeInput(w, l, r)
		}
		return
	default:
		respond(w, 404, "error", "接口不存在")
		return
	}
	if r.Method != method {
		w.Header().Set("Allow", method)
		respond(w, 405, "error", "请求方式错误")
		return
	}
	if (r.URL.Path != "/api/me" || len(r.Header.Values("Origin")) != 0) && !sameOrigin(r) {
		respond(w, 403, "error", "请从本站发起请求")
		return
	}
	token := ""
	if cookie, err := r.Cookie(cookieName); err == nil {
		token = cookie.Value
	}
	cookie := &http.Cookie{Name: cookieName, Path: "/api/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		respond(w, 503, "error", "服务已停止")
		return
	}
	l := s.logins[token]
	if r.URL.Path == "/api/logout" || (l != nil && !time.Now().Before(l.expires)) {
		s.logout(token)
		l = nil
	}
	s.mu.Unlock()
	switch r.URL.Path {
	case "/api/logout":
		cookie.MaxAge = -1
		http.SetCookie(w, cookie)
		respond(w, 200, "username", "")
	case "/api/login", "/api/register":
		s.authenticate(w, r, token, cookie)
	default:
		if l == nil {
			respond(w, 401, "error", "请先登录")
		} else if r.URL.Path == "/api/live" {
			s.live(w, r, token, l)
		} else if r.URL.Path == "/api/legacy-directory" {
			s.serveDirectory(w, l)
		} else {
			respond(w, 200, "username", l.username)
		}
	}
}

func (s *server) allowAuth(addr string) bool {
	ip, _, err := net.SplitHostPort(addr)
	if err != nil {
		ip = addr
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.authWindow) >= time.Minute {
		s.authWindow = time.Now()
		s.attempts = make(map[string]int)
	}
	s.attempts[ip]++
	return s.attempts[ip] <= 30
}

func (s *server) authenticate(w http.ResponseWriter, r *http.Request, old string, cookie *http.Cookie) {
	register := r.URL.Path == "/api/register"
	if register && !s.signup {
		respond(w, 403, "error", "已关闭注册")
		return
	}
	var input struct{ Username, Password string }
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil || !decode(body, &input) {
		respond(w, 400, "error", "账号或密码格式错误")
		return
	}
	name, password := strings.TrimSpace(input.Username), input.Password
	if !usernamePattern.MatchString(name) {
		respond(w, 400, "error", "账号限 1–32 个字母、数字或符号 . _ - @")
		return
	}
	if utf8.RuneCountInString(password) < 8 || len(password) > 72 || strings.TrimSpace(password) == "" {
		respond(w, 400, "error", "密码至少 8 个字符、最多 72 字节，且不可全为空白")
		return
	}
	if !s.allowAuth(r.RemoteAddr) {
		respond(w, 429, "error", "尝试过于频繁，请稍后再试")
		return
	}
	select {
	case s.hashing <- struct{}{}:
	default:
		respond(w, 429, "error", "服务繁忙，请稍后再试")
		return
	}
	status, msg := s.checkAccount(name, password, register)
	<-s.hashing
	if status != 200 {
		respond(w, status, "error", msg)
		return
	}
	token := randomID(32)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		respond(w, 503, "error", "服务已停止")
		return
	}
	s.logout(old)
	l := &login{username: name, expires: time.Now().Add(loginLifetime)}
	s.logins[token] = l
	l.timer = time.AfterFunc(loginLifetime, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.logout(token)
	})
	s.mu.Unlock()
	cookie.Value = token
	cookie.MaxAge = int(loginLifetime.Seconds())
	http.SetCookie(w, cookie)
	respond(w, 200, "username", name)
}

func (s *server) checkAccount(name, password string, register bool) (int, string) {
	if !register {
		s.accountsMu.Lock()
		hash := s.accounts[name]
		s.accountsMu.Unlock()
		if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
			return 401, "账号或密码错误"
		}
		return 200, ""
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return 500, "密码处理失败"
	}
	s.accountsMu.Lock()
	defer s.accountsMu.Unlock()
	if _, exists := s.accounts[name]; exists {
		return 409, "账号已存在"
	}
	s.accounts[name] = string(hash)
	if err := s.saveAccounts(); err != nil {
		delete(s.accounts, name)
		return 500, "保存账号失败"
	}
	return 200, ""
}

// Caller holds mu. Each login owns its own set of tabs, even for one account.
func (s *server) logout(token string) {
	l := s.logins[token]
	if l == nil {
		return
	}
	delete(s.logins, token)
	l.timer.Stop()
	for _, c := range s.devices[l.username] {
		if c.login == l {
			s.remove(c, "对方已退出登录")
		}
	}
}

func (s *server) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for token := range s.logins {
		s.logout(token)
	}
	return nil
}
