package main

import (
	"os"
	"path/filepath"
)

// syncAutostart создаёт или удаляет ~/.config/autostart/rift.desktop, чтобы Rift
// запускался при входе в систему (само авто-подключение делает фронт при старте).
func syncAutostart(enabled bool) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	dir := filepath.Join(home, ".config", "autostart")
	path := filepath.Join(dir, "rift.desktop")

	if !enabled {
		_ = os.Remove(path)
		return
	}

	exe, err := os.Executable()
	if err != nil {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	content := "[Desktop Entry]\n" +
		"Type=Application\n" +
		"Name=Rift\n" +
		"Comment=VPN-клиент Rift\n" +
		"Exec=" + exe + "\n" +
		"Icon=rift\n" +
		"Terminal=false\n" +
		"Categories=Network;\n" +
		"StartupWMClass=org.wails.rift\n" +
		"X-GNOME-Autostart-enabled=true\n"
	_ = os.WriteFile(path, []byte(content), 0o644)
}
