// Package autostart включает запуск приложения при входе в систему:
// Windows — значение в HKCU\Software\Microsoft\Windows\CurrentVersion\Run,
// macOS — LaunchAgent в ~/Library/LaunchAgents, Linux — .desktop-файл в
// ~/.config/autostart (XDG). Состояние хранится только в самой системе:
// галочка в настройках показывает, есть ли запись.
package autostart

import (
	"os"
	"strings"
)

// Flag — аргумент, с которым система запускает приложение при входе:
// приложение стартует свёрнутым в трей.
const Flag = "--autostart"

const (
	appName  = "Crystal-Core SSH Manager"
	appID    = "crystal-core-ssh-manager"
	bundleID = "com.crystalcore.sshmanager"
)

// Executable — что запускать при входе: текущий бинарник, а для AppImage —
// сам образ (бинарник внутри смонтированного образа живёт до выхода).
func Executable() (string, error) {
	if p := os.Getenv("APPIMAGE"); p != "" {
		return p, nil
	}
	return os.Executable()
}

// desktopEntry — .desktop-файл XDG Autostart.
func desktopEntry(exe string) string {
	return "[Desktop Entry]\n" +
		"Type=Application\n" +
		"Name=" + appName + "\n" +
		"Comment=Запуск при входе в систему (свёрнуто в трей)\n" +
		"Exec=" + desktopExecQuote(exe) + " " + Flag + "\n" +
		"Terminal=false\n" +
		"X-GNOME-Autostart-enabled=true\n"
}

// desktopExecQuote — аргумент Exec по Desktop Entry Specification: в
// кавычках экранируются " ` $ \, а % удваивается (иначе это код поля).
func desktopExecQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\':
			// Правило кавычек (\\) и затем общее экранирование строк (\\ → \\\\).
			b.WriteString(`\\\\`)
		case '"', '`', '$':
			b.WriteString(`\\`)
			b.WriteRune(r)
		case '%':
			b.WriteString("%%")
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// launchAgentPlist — LaunchAgent macOS с RunAtLoad.
func launchAgentPlist(exe string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + bundleID + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + xmlEscape(exe) + `</string>
		<string>` + Flag + `</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>ProcessType</key>
	<string>Interactive</string>
</dict>
</plist>
`
}

func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;").Replace(s)
}

// windowsCommand — значение ключа Run.
func windowsCommand(exe string) string {
	return `"` + exe + `" ` + Flag
}

// writeIfChanged пишет файл, только если содержимое отличается.
func writeIfChanged(path, content string) error {
	if cur, err := os.ReadFile(path); err == nil && string(cur) == content {
		return nil
	}
	return os.WriteFile(path, []byte(content), 0o644)
}
