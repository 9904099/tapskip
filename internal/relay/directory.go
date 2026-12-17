package relay

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"
	"unicode/utf8"
)

// Directory is a single, explicitly assigned, read-only feed. It is never
// used by the live relay to create a peer, route commands or start a session.
type Directory struct{ Path, Reader string }

func (d Directory) New(dataDir string, signup bool) (http.Handler, error) {
	if d.Path == "" && d.Reader == "" {
		return New(dataDir, signup)
	}
	if !filepath.IsAbs(d.Path) || !usernamePattern.MatchString(d.Reader) || signup {
		return nil, errors.New("目录同步需指定绝对目录、已有接收账号并关闭注册")
	}
	info, err := os.Stat(d.Path)
	if err != nil || !info.IsDir() {
		return nil, errors.New("目录同步路径不可用")
	}
	api, err := New(dataDir, false)
	if err != nil {
		return nil, err
	}
	s := api.(*server)
	if _, ok := s.accounts[d.Reader]; !ok {
		return nil, errors.New("请先创建并核对接收账号")
	}
	s.directory = d
	return s, nil
}

type entry struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Width  int      `json:"width"`
	Height int      `json:"height"`
	Online bool     `json:"online"`
	Caps   []string `json:"caps"`
}

type inventory struct {
	Version int     `json:"version"`
	Updated int64   `json:"updated"`
	Reader  string  `json:"reader,omitempty"`
	Devices []entry `json:"devices"`
}

var legacyID = regexp.MustCompile(`^[\p{L}\p{N}_.:@ -]{1,128}$`)
var legacyName = regexp.MustCompile(`^[^\p{Cc}\p{Cf}]{1,96}$`)

func (d Directory) snapshot(now time.Time) (inventory, error) {
	var snap inventory
	invalid := errors.New("目录暂不可用")
	root, err := os.OpenRoot(d.Path)
	if err != nil {
		return snap, invalid
	}
	defer root.Close()
	const file = "padrelay-v1.json"
	const maxSize = 256 << 10
	info, err := root.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxSize {
		return snap, invalid
	}
	f, err := root.Open(file)
	if err != nil {
		return snap, invalid
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	if err != nil || len(b) > maxSize || !utf8.Valid(b) {
		return inventory{}, invalid
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if dec.Decode(&snap) != nil || dec.Decode(new(any)) != io.EOF || snap.Version != 1 || snap.Reader != d.Reader || snap.Devices == nil || len(snap.Devices) > 128 {
		return inventory{}, invalid
	}
	age := now.Sub(time.UnixMilli(snap.Updated))
	if age < -2*time.Second || age >= 15*time.Second {
		return inventory{}, invalid
	}
	seen := map[string]bool{}
	for _, dev := range snap.Devices {
		if !legacyID.MatchString(dev.ID) || seen[dev.ID] || !legacyName.MatchString(dev.Name) || dev.Width < 0 || dev.Height < 0 || dev.Width > 32768 || dev.Height > 32768 || len(dev.Caps) > 7 {
			return inventory{}, invalid
		}
		seen[dev.ID] = true
		for _, cap := range dev.Caps {
			switch cap {
			case "h264", "h264-au", "rtc2", "snapshot", "touch", "dc", "need_auth":
			default:
				return inventory{}, invalid
			}
		}
	}
	snap.Reader = ""
	return snap, nil
}

func (s *server) serveDirectory(w http.ResponseWriter, l *login) {
	d := s.directory
	if d.Reader == "" || l.username != d.Reader {
		respond(w, 404, "error", "本账号未启用旧设备目录")
		return
	}
	snap, err := d.snapshot(time.Now())
	if err != nil {
		respond(w, 503, "error", "目录更新已中断，请核对数据源")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(snap)
}
