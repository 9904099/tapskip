package hostapp

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

var testFS = fstest.MapFS{
	"webdist/index.html":     {Data: []byte("workbench")},
	"webdist/assets/main.js": {Data: []byte("app()")},
}

type testAPI struct{ closed bool }

func (a *testAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	io.WriteString(w, r.URL.Path)
}

func (a *testAPI) Close() error {
	a.closed = true
	return nil
}

func TestBindPolicy(t *testing.T) {
	for _, listen := range []string{"", "localhost:0", "0.0.0.0:0", "[::]:0", "192.168.0.1:0", "[fd00::1]:0", "203.0.113.9:443", "[::ffff:127.0.0.1]:0"} {
		if _, err := (Config{Listen: listen}).transport(); err == nil {
			t.Errorf("unexpected plaintext bind %s", listen)
		}
	}
	if _, err := (Config{Listen: Loopback, Cert: "missing-key"}).transport(); err == nil {
		t.Fatal("accepted incomplete HTTPS settings")
	}
}

func testTLSConfig(t *testing.T) (Config, *http.Client) {
	t.Helper()
	// Use net/http's test-only localhost identity and trust pool.
	fixture := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(fixture.Close)
	pair := fixture.TLS.Certificates[0]
	key, err := x509.MarshalPKCS8PrivateKey(pair.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	c := Config{Listen: Loopback, Data: dir, Cert: filepath.Join(dir, "cert.pem"), Key: filepath.Join(dir, "key.pem")}
	for name, block := range map[string]*pem.Block{
		c.Cert: {Type: "CERTIFICATE", Bytes: pair.Certificate[0]},
		c.Key:  {Type: "PRIVATE KEY", Bytes: key},
	} {
		if err := os.WriteFile(name, pem.EncodeToMemory(block), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return c, fixture.Client()
}

func TestLoopbackTLS(t *testing.T) {
	c, client := testTLSConfig(t)
	s, err := Start(c, testFS, func(string, bool) (http.Handler, error) { return &testAPI{}, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	res, err := client.Get(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.TLS == nil || res.StatusCode != 200 || !strings.Contains(res.Header.Get("Content-Security-Policy"), "wss://127.0.0.1:") {
		t.Error("expected HTTPS and same-origin WSS")
	}
	c.Listen = "10.0.0.1:8443"
	if _, err := c.transport(); err == nil {
		t.Error("IP missing from test certificate")
	}
}

func TestDNSName(t *testing.T) {
	for _, name := range []string{"", "*.example.com", "https://example.com", "127.0.0.1", "::1", "example.com:443", "a..test", "-a.test", "a-.test", "a.test.", "a.test/b", "a test", "a,b", strings.Repeat("a", 64) + ".test"} {
		if validHostname(name) {
			t.Errorf("accepted %q", name)
		}
	}
	if _, err := (Config{Listen: Loopback, Hostname: "example.com"}).transport(); err == nil {
		t.Fatal("DNS hostname requires HTTPS on loopback too")
	}
	c, client := testTLSConfig(t)
	c.Hostname = "other.invalid"
	if _, err := c.transport(); err == nil {
		t.Fatal("accepted name absent from DNS SAN")
	}
	c.Hostname = "Example.COM"
	c.Listen = "192.168.1.20:443"
	if _, err := c.transport(); err != nil {
		t.Fatal(err)
	}
	host, alias := allowedHosts(netip.MustParseAddrPort(c.Listen), "https", c.Hostname)
	if host != "example.com" || alias != "" {
		t.Fatalf("unexpected hosts %q / %q", host, alias)
	}
	c.Listen = Loopback
	s, err := Start(c, testFS, func(string, bool) (http.Handler, error) { return &testAPI{}, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if !strings.HasPrefix(s.URL, "https://example.com:") {
		t.Fatal(s.URL)
	}
	// Keep SNI, certificate verification and Host intact, without DNS or off-host traffic.
	client.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		_, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		return (&net.Dialer{}).DialContext(ctx, network, "127.0.0.1:"+port)
	}
	for _, name := range []string{"example.com", "127.0.0.1", "localhost", "other.invalid"} {
		req, err := http.NewRequest(http.MethodGet, s.URL+"/api/test", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = net.JoinHostPort(name, req.URL.Port())
		req.Header.Set("Origin", s.URL)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if name == "example.com" {
			if res.StatusCode != 200 || !strings.Contains(res.Header.Get("Content-Security-Policy"), "wss://"+req.Host) {
				t.Error("expected HTTPS and same-origin DNS WSS")
			}
		} else if res.StatusCode != http.StatusMisdirectedRequest {
			t.Errorf("host %s returned %d", name, res.StatusCode)
		}
	}
}

func TestLoopbackLifecycle(t *testing.T) {
	api := &testAPI{}
	s, err := Start(Config{Listen: Loopback, Data: "test", Signup: true}, testFS, func(dir string, signup bool) (http.Handler, error) {
		if dir != "test" || !signup {
			t.Fatal("API options not applied")
		}
		return api, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := s.Close(); err != nil || !api.closed {
			t.Errorf("close failed: %v, api.closed=%v", err, api.closed)
		}
		if err := <-s.Done; err != nil {
			t.Error(err)
		}
	}()
	if !strings.HasPrefix(s.URL, "http://127.0.0.1:") || strings.HasSuffix(s.URL, ":0") {
		t.Fatalf("unexpected endpoint %s", s.URL)
	}
	for path, want := range map[string]string{"/": "workbench", "/assets/main.js": "app()", "/api/x": "/api/x"} {
		res, err := http.Get(s.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != 200 || string(body) != want {
			t.Errorf("%s %d: %q, %v", path, res.StatusCode, body, err)
		}
		csp := res.Header.Get("Content-Security-Policy")
		if strings.Contains(csp, "unsafe-inline") || !strings.Contains(csp, "frame-ancestors 'none'") || !strings.Contains(csp, "ws://127.0.0.1:") || !strings.Contains(res.Header.Get("Permissions-Policy"), "display-capture=(self)") {
			t.Errorf("unexpected headers: %v", res.Header)
		}
	}
}

func TestRoutes(t *testing.T) {
	host, alias := allowedHosts(netip.MustParseAddrPort("127.0.0.1:8080"), "http", "")
	h := handler(host, alias, "http", testFS, &testAPI{})
	for _, tt := range []struct {
		host, path, origin string
		status             int
	}{
		{"localhost:8080", "/", "", 200},
		{"other.example:8080", "/", "", 421},
		{"localhost:8080", "/api/x", "https://other.example", 403},
		{"localhost:8080", "/assets/../index.html", "", 404},
		{"localhost:8080", "/assets/", "", 404},
		{"localhost:8080", "/private", "", 404},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "http://"+tt.host+tt.path, nil)
		r.Header.Set("Origin", tt.origin)
		h.ServeHTTP(w, r)
		if w.Code != tt.status {
			t.Errorf("%v got HTTP %d", tt, w.Code)
		}
	}
}
