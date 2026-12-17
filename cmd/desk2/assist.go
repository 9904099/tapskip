package main

import "errors"

// Only the two buttons in the embedded local launcher can request a handoff.
// No target, address, user data, connection code or arguments are forwarded.
func systemHandoff(choice string, open func(string) error) error {
	var target string
	switch choice {
	case "quick-assist":
		target = `shell:AppsFolder\MicrosoftCorporationII.QuickAssist_8wekyb3d8bbwe!App`
	case "phone-link":
		target = `shell:AppsFolder\Microsoft.YourPhone_8wekyb3d8bbwe!App`
	default:
		return errors.New("请选择本机协助工具")
	}
	if err := open(target); err != nil {
		return errors.New("未能打开该应用，请在 Windows 开始菜单中确认已安装")
	}
	return nil
}
