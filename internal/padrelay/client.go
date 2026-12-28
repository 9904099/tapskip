// Package padrelay implements the PadRelay 1.x relay protocol used by the
// TapSkip PC client: REST login/devices/console (this file) and the device
// channel that publishes this PC as a controllable host (host.go).
package padrelay

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Device is the device summary returned by PadRelay's /api/devices endpoint.
type Device struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Caps   []string `json:"caps,omitempty"`
	Width  int      `json:"width"`
	Height int      `json:"height"`
	Rooted bool     `json:"rooted"`
	Online bool     `json:"online"`
	Age    int      `json:"age"`
	LAN    string   `json:"lan,omitempty"`
}

// Client is an authenticated PadRelay control-side connection.
type Client struct {
	base     *url.URL
	http     *http.Client
	session  string
	username string
}

type loginResponse struct {
	OK       bool   `json:"ok"`
	Session  string `json:"session"`
	Username string `json:"username"`
	Admin    bool   `json:"admin"`
}

type devicesResponse struct {
	Devices []Device `json:"devices"`
	Account string   `json:"account"`
}

const maxResponse = 1 << 20

// New validates a PadRelay relay root address. A bare host gets https://.
func New(server string) (*Client, error) {
	raw := strings.TrimSpace(server)
	if raw == "" {
		return nil, errors.New("请输入中继服务器地址")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil ||
		(u.Scheme != "http" && u.Scheme != "https") ||
		u.RawQuery != "" || u.Fragment != "" ||
		(u.Path != "" && u.Path != "/") || strings.HasSuffix(u.Host, ":") {
		return nil, errors.New("中继服务器地址须为 http(s) 根地址，不要带路径、参数或账号")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Path, u.RawPath, u.RawQuery, u.Fragment, u.ForceQuery = "", "", "", "", false
	return &Client{
		base: u,
		http: &http.Client{Timeout: 15 * time.Second},
	}, nil
}

func (c *Client) Server() string   { return c.base.String() }
func (c *Client) Username() string { return c.username }
func (c *Client) Session() string  { return c.session }
func (c *Client) LoggedIn() bool   { return c.session != "" }

func (c *Client) endpoint(path string) string {
	return strings.TrimRight(c.base.String(), "/") + path
}

func (c *Client) request(ctx context.Context, method, path string, body any) ([]byte, int, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, 0, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint(path), reader)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.session != "" {
		req.Header.Set("Authorization", "Bearer "+c.session)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("连接中继服务器失败: %w", err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponse+1))
	if err != nil {
		return nil, res.StatusCode, err
	}
	if len(data) > maxResponse {
		return nil, res.StatusCode, errors.New("中继服务器响应过大")
	}
	return data, res.StatusCode, nil
}

func responseError(status int, body []byte) error {
	msg := strings.TrimSpace(string(body))
	if len(msg) > 300 {
		msg = msg[:300]
	}
	if msg == "" {
		msg = http.StatusText(status)
	}
	if status == http.StatusUnauthorized {
		return errors.New("账号或密码错误")
	}
	return fmt.Errorf("中继服务器返回 %d: %s", status, msg)
}

// Login authenticates with a PadRelay 1.x account.
func (c *Client) Login(ctx context.Context, username, password string) error {
	username = strings.TrimSpace(username)
	if username == "" || password == "" {
		return errors.New("请输入账号和密码")
	}
	data, status, err := c.request(ctx, http.MethodPost, "/api/login", map[string]string{
		"username": username,
		"password": password,
	})
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return responseError(status, data)
	}
	var out loginResponse
	if err := json.Unmarshal(data, &out); err != nil || !out.OK || out.Session == "" {
		return errors.New("中继服务器登录响应无效")
	}
	c.session = out.Session
	c.username = out.Username
	if c.username == "" {
		c.username = username
	}
	return nil
}

// Resume attaches an already-issued valid PadRelay session token and verifies
// it against /api/devices.
func (c *Client) Resume(ctx context.Context, username, session string) ([]Device, error) {
	session = strings.TrimSpace(session)
	username = strings.TrimSpace(username)
	if session == "" {
		return nil, errors.New("会话无效")
	}
	c.session = session
	c.username = username
	devices, err := c.Devices(ctx)
	if err != nil {
		c.session = ""
		c.username = ""
		return nil, err
	}
	return devices, nil
}

// Devices returns devices owned by the logged-in PadRelay account.
func (c *Client) Devices(ctx context.Context) ([]Device, error) {
	if c.session == "" {
		return nil, errors.New("尚未登录中继服务器")
	}
	data, status, err := c.request(ctx, http.MethodGet, "/api/devices", nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, responseError(status, data)
	}
	var out devicesResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, errors.New("中继服务器设备列表响应无效")
	}
	if out.Devices == nil {
		out.Devices = []Device{}
	}
	return out.Devices, nil
}

// ConsoleURL returns the PadRelay web console for one device. The old server
// converts the ?s= session into its own cookie before serving the console.
func (c *Client) ConsoleURL(deviceID string) (string, error) {
	return c.consoleURL(deviceID, false)
}

// ConsoleSnapshotURL returns the old console in snapshot-polling mode. The PC
// host currently publishes JPEG snapshots instead of H.264 video.
func (c *Client) ConsoleSnapshotURL(deviceID string) (string, error) {
	return c.consoleURL(deviceID, true)
}

func (c *Client) consoleURL(deviceID string, snapshot bool) (string, error) {
	if c.session == "" {
		return "", errors.New("尚未登录中继服务器")
	}
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" || len(deviceID) > 128 {
		return "", errors.New("设备标识无效")
	}
	q := url.Values{}
	q.Set("s", c.session)
	q.Set("device", deviceID)
	if snapshot {
		q.Set("mode", "snap")
	}
	return c.endpoint("/console?") + q.Encode(), nil
}

// FetchSnapshotDataURL fetches a live device preview thumbnail as a data: URL
// without holding caller mutexes during the relay round-trip.
func FetchSnapshotDataURL(ctx context.Context, server, session, deviceID string) (string, error) {
	server = strings.TrimRight(strings.TrimSpace(server), "/")
	deviceID = strings.TrimSpace(deviceID)
	if server == "" || session == "" || deviceID == "" || len(deviceID) > 128 {
		return "", errors.New("快照参数无效")
	}
	q := url.Values{}
	q.Set("id", deviceID)
	q.Set("r", "1")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server+"/api/snapshot?"+q.Encode(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+session)
	client := &http.Client{Timeout: 6 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("快照状态 %d", res.StatusCode)
	}
	const maxSnap = 4 << 20
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxSnap+1))
	if err != nil || len(raw) == 0 || len(raw) > maxSnap {
		return "", errors.New("快照数据无效")
	}
	ct := strings.ToLower(strings.TrimSpace(strings.Split(res.Header.Get("Content-Type"), ";")[0]))
	if !strings.HasPrefix(ct, "image/") {
		ct = "image/jpeg"
	}
	return "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(raw), nil
}

// Logout clears local credentials and asks the old relay to end the session.
func (c *Client) Logout(ctx context.Context) error {
	if c.session == "" {
		return nil
	}
	_, status, err := c.request(ctx, http.MethodPost, "/api/logout", nil)
	c.session = ""
	c.username = ""
	if err != nil {
		return err
	}
	if status != http.StatusOK && status != http.StatusNoContent {
		return fmt.Errorf("中继服务器退出状态 %d", status)
	}
	return nil
}
