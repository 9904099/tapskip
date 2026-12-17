package main

import "testing"

func TestSiteAddress(t *testing.T) {
	for raw, want := range map[string]string{
		"https://My-Lab.example:8443/": "https://my-lab.example:8443/",
		"localhost:8888":               "http://localhost:8888/",
		"127.0.0.1:4321":               "http://127.0.0.1:4321/",
		"http://[::1]":                 "http://[::1]/",
		"https://192.168.1.2":          "https://192.168.1.2/",
	} {
		if got, err := siteAddress(raw); err != nil || got != want {
			t.Errorf("%q => %q, %v", raw, got, err)
		}
	}
	for _, raw := range []string{"", "http://192.168.1.2", "http://localhost.example", "file:///a", "https://foo:0", "https://foo:99999", "https://foo/path", "https://foo#bar", "https://foo/?x", "https://name@host", "https://foo --app=bar", "https://foo%20", "https://foo\\bar"} {
		if got, err := siteAddress(raw); err == nil {
			t.Errorf("accepted %q as %q", raw, got)
		}
	}
}
