package main

import (
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var (
	label      = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	errAddress = errors.New("请输入 HTTPS 站点根地址或本机回环地址，只需主机和可选端口。")
)

// Rebuild a bare origin. Never pass unparsed text, credentials, invitation
// tokens, paths or extra switches to a browser process.
func siteAddress(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || (u.Path != "" && u.Path != "/") || strings.ContainsAny(raw, "?#%\\") || strings.HasSuffix(u.Host, ":") {
		return "", errAddress
	}
	host := strings.ToLower(u.Hostname())
	local := host == "localhost"
	if ip, err := netip.ParseAddr(host); err == nil {
		local = ip.IsLoopback()
		host = ip.String()
		if ip.Is6() {
			host = "[" + host + "]"
		}
	} else {
		if len(host) > 253 {
			return "", errAddress
		}
		for _, part := range strings.Split(host, ".") {
			if !label.MatchString(part) {
				return "", errAddress
			}
		}
	}
	if u.Scheme != "https" && !(local && u.Scheme == "http") {
		return "", errAddress
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return "", errAddress
		}
		host += ":" + strconv.Itoa(int(n))
	}
	return u.Scheme + "://" + host + "/", nil
}
