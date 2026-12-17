package hostapp

import (
	"bytes"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"path"
	"strconv"
	"strings"
	"time"
)

func allowedHosts(addr netip.AddrPort, scheme, hostname string) (string, string) {
	port := strconv.Itoa(int(addr.Port()))
	host := addr.String()
	var local string
	if hostname != "" {
		host = net.JoinHostPort(strings.ToLower(hostname), port)
	} else if addr.Addr().IsLoopback() {
		local = net.JoinHostPort("localhost", port)
	}
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		host = strings.TrimSuffix(host, ":"+port)
		local = strings.TrimSuffix(local, ":"+port)
	}
	return host, local
}

func handler(host, local, scheme string, assets fs.FS, api http.Handler) http.Handler {
	ws := "ws://"
	if scheme == "https" {
		ws = "wss://"
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host && (local == "" || r.Host != local) {
			http.Error(w, "Invalid Host", http.StatusMisdirectedRequest)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self' blob: data:; media-src 'self' blob:; worker-src 'self' blob:; connect-src 'self' blob: "+ws+r.Host)
		h.Set("Permissions-Policy", "display-capture=(self), camera=(), microphone=(), geolocation=(), payment=(), usb=(), serial=(), hid=(), bluetooth=(), clipboard-read=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			if origin := r.Header.Get("Origin"); origin != "" && origin != scheme+"://"+r.Host {
				http.Error(w, "Invalid Origin", http.StatusForbidden)
				return
			}
			api.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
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
		data, err := fs.ReadFile(assets, "webdist/"+name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		// Do not depend on MIME mappings from the Windows registry.
		switch path.Ext(name) {
		case ".js", ".mjs":
			h.Set("Content-Type", "text/javascript; charset=utf-8")
		case ".css":
			h.Set("Content-Type", "text/css; charset=utf-8")
		case ".html":
			h.Set("Content-Type", "text/html; charset=utf-8")
		}
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
	})
}
