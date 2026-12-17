// Package hostapp runs the same embedded workbench in the CLI and desktop app.
package hostapp

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"time"
)

const Loopback = "127.0.0.1:0"

type Config struct {
	Listen, Data, Cert, Key, Hostname string
	Signup                            bool
}

var dnsLabel = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

func validHostname(name string) bool {
	if len(name) > 253 {
		return false
	}
	labels := strings.Split(name, ".")
	for _, label := range labels {
		if !dnsLabel.MatchString(label) {
			return false
		}
	}
	// Numeric final labels can be interpreted as IP addresses by browsers.
	return strings.Trim(labels[len(labels)-1], "0123456789") != ""
}

type Server struct {
	URL  string
	Done <-chan error
	http *http.Server
	api  io.Closer
}

func (c Config) transport() (*tls.Config, error) {
	ap, err := netip.ParseAddrPort(c.Listen)
	ip := ap.Addr()
	if err != nil || ip.Zone() != "" || ip.Is4In6() || (!ip.IsLoopback() && !ip.IsPrivate()) {
		return nil, errors.New("-listen 仅支持明确的回环或私网 IP:端口")
	}
	identity := ip.String()
	if c.Hostname != "" {
		if !validHostname(c.Hostname) {
			return nil, errors.New("-hostname 仅接受单个 DNS 主机名，不带协议、端口或通配符")
		}
		identity = c.Hostname
	} else if c.Cert == "" && c.Key == "" && ip.IsLoopback() {
		return nil, nil
	}
	if c.Cert == "" || c.Key == "" {
		return nil, errors.New("私网或指定 -hostname 时必须使用 HTTPS，请同时设置 -cert 和 -key")
	}
	pair, err := tls.LoadX509KeyPair(c.Cert, c.Key)
	if err != nil {
		return nil, fmt.Errorf("加载 HTTPS 证书: %w", err)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) {
		return nil, errors.New("HTTPS 证书不在有效期内")
	}
	if err := leaf.VerifyHostname(identity); err != nil {
		return nil, fmt.Errorf("HTTPS 证书 SAN 需匹配访问地址: %w", err)
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}, nil
}

// Start validates the endpoint and acquires the socket before opening the data directory.
func Start(c Config, assets fs.FS, newAPI func(string, bool) (http.Handler, error)) (*Server, error) {
	secure, err := c.transport()
	if err != nil {
		return nil, err
	}
	if c.Data == "" {
		return nil, errors.New("-data 需要独立的数据目录")
	}
	if _, err := fs.Stat(assets, "webdist/index.html"); err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", c.Listen)
	if err != nil {
		return nil, fmt.Errorf("监听失败: %w", err)
	}
	api, err := newAPI(c.Data, c.Signup)
	if err != nil {
		ln.Close()
		return nil, fmt.Errorf("初始化服务: %w", err)
	}
	scheme := "http"
	if secure != nil {
		scheme = "https"
	}
	addr := ln.Addr().(*net.TCPAddr).AddrPort()
	host, local := allowedHosts(addr, scheme, c.Hostname)
	listener := &localListener{Listener: ln, loopback: addr.Addr().IsLoopback()}
	var transport net.Listener = listener
	if secure != nil {
		transport = tls.NewListener(listener, secure)
	}
	srv := &http.Server{
		Handler:           handler(host, local, scheme, assets, api),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10,
	}
	done := make(chan error, 1)
	go func() {
		err := srv.Serve(transport)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		done <- err
		close(done)
	}()
	closer, _ := api.(io.Closer)
	return &Server{URL: scheme + "://" + host, Done: done, http: srv, api: closer}, nil
}

func (s *Server) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	err := s.http.Shutdown(ctx)
	if err != nil {
		s.http.Close()
	}
	// WebSockets are hijacked connections, owned by relay after the HTTP upgrade.
	if s.api != nil {
		err = errors.Join(err, s.api.Close())
	}
	return err
}

type localListener struct {
	net.Listener
	loopback bool
}

func (l *localListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		ip := conn.RemoteAddr().(*net.TCPAddr).AddrPort().Addr().Unmap()
		if ip.IsLoopback() || (!l.loopback && ip.IsPrivate()) {
			return conn, nil
		}
		conn.Close()
	}
}
