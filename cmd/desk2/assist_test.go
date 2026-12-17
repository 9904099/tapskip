package main

import (
	"errors"
	"testing"
)

func TestSystemHandoff(t *testing.T) {
	for choice, expected := range map[string]string{
		"quick-assist": `shell:AppsFolder\MicrosoftCorporationII.QuickAssist_8wekyb3d8bbwe!App`,
		"phone-link":   `shell:AppsFolder\Microsoft.YourPhone_8wekyb3d8bbwe!App`,
	} {
		calls := 0
		err := systemHandoff(choice, func(target string) error {
			calls++
			if target != expected {
				t.Fatalf("unexpected app: %s", target)
			}
			return nil
		})
		if err != nil || calls != 1 {
			t.Fatalf("calls=%d err=%v", calls, err)
		}
		if systemHandoff(choice, func(string) error { return errors.New("unavailable") }) == nil {
			t.Fatal("ignored failed launch")
		}
	}
	for _, invalid := range []string{"", "any", "quick-assist?device=1", "https://example.invalid", "phone-link extra"} {
		if systemHandoff(invalid, func(string) error { t.Fatal("unexpected launch"); return nil }) == nil {
			t.Fatal("accepted unsupported option")
		}
	}
}
