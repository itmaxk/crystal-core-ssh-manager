package cli

import (
	"fmt"
	"strings"
)

// ScriptVPSSetup — установка Crystal-Core VPS Install Manager на сервер.
const ScriptVPSSetup = "vps-setup"

// VPSSetupURL — последняя версия установщика; архитектуру подставляет dpkg.
const VPSSetupURL = "https://github.com/itmaxk/crystal-core-vps-install-manager/releases/latest/download/vps-setup-linux-$(dpkg --print-architecture)"

// Установка Crystal-Core SSH Manager на сервер и запуск на его рабочем столе.
const (
	ScriptAppInstall = "app-install"
	ScriptAppLaunch  = "app-launch"
)

// AppReleaseBase — последний релиз; CC_RELEASE_BASE подменяет его в тестах.
const AppReleaseBase = "https://github.com/itmaxk/crystal-core-ssh-manager/releases/latest/download"

// AppServerBinary — куда install-linux.sh кладёт приложение на сервере.
const AppServerBinary = "~/.local/bin/CrystalCoreSSHManager"

// keepSession оставляет вкладку обычной SSH-сессией после интерактивного скрипта.
const keepSession = `
echo
echo "Это обычная SSH-сессия; закройте вкладку или введите exit."
exec "${SHELL:-/bin/sh}" -l`

// appInstallBody скачивает архив релиза под архитектуру сервера, сверяет
// SHA256 и ставит приложение через install-linux.sh из того же архива.
// Возвращает код установки — так его проверяют тесты.
const appInstallBody = `cd ~ || exit 1
bin="$HOME/.local/bin/CrystalCoreSSHManager"
base="${CC_RELEASE_BASE:-` + AppReleaseBase + `}"
as_root() { if [ "$(id -u)" -eq 0 ]; then "$@"; else sudo "$@"; fi; }
has_webkit() { { ldconfig -p 2>/dev/null || /sbin/ldconfig -p 2>/dev/null; } | grep -q "libwebkit2gtk-4.1.so.0"; }
install_app() {
  if [ "$(uname -s)" != Linux ]; then echo "crystal-core: установка поддерживается только на Linux"; return 1; fi
  case "$(uname -m)" in
    x86_64|amd64) arch=amd64 ;;
    aarch64|arm64) arch=arm64 ;;
    *) echo "crystal-core: архитектура $(uname -m) не поддерживается (нужна amd64 или arm64)"; return 1 ;;
  esac
  for tool in curl tar sha256sum; do
    command -v "$tool" >/dev/null 2>&1 || { echo "crystal-core: не найдена команда $tool"; return 1; }
  done
  if ! has_webkit; then
    if command -v apt-get >/dev/null 2>&1; then
      echo "+ apt-get install -y libwebkit2gtk-4.1-0 libgtk-3-0"
      if ! { as_root apt-get update && as_root apt-get install -y libwebkit2gtk-4.1-0 libgtk-3-0; }; then
        echo "crystal-core: не удалось установить WebKitGTK 4.1 (нужен Ubuntu 22.04+ или Debian 12+)"
        return 1
      fi
    else
      echo "crystal-core: установите WebKitGTK 4.1 и GTK 3 пакетным менеджером и запустите установку снова"
      return 1
    fi
  fi
  name="crystal-core-ssh-manager-linux-$arch.tar.gz"
  tmp=$(mktemp -d) || return 1
  echo "+ curl -fsSL $base/$name"
  if ! curl -fsSLo "$tmp/$name" "$base/$name" || ! curl -fsSLo "$tmp/SHA256SUMS.txt" "$base/SHA256SUMS.txt"; then
    echo "crystal-core: не удалось скачать релиз"
    rm -rf "$tmp"; return 1
  fi
  if ! (cd "$tmp" && grep " $name\$" SHA256SUMS.txt | sha256sum -c -); then
    echo "crystal-core: контрольная сумма не совпала, установка отменена"
    rm -rf "$tmp"; return 1
  fi
  if ! tar -xzf "$tmp/$name" -C "$tmp"; then
    echo "crystal-core: архив повреждён"
    rm -rf "$tmp"; return 1
  fi
  if [ -f "$tmp/install-linux.sh" ]; then
    bash "$tmp/install-linux.sh" --binary "$tmp/CrystalCoreSSHManager" || { rm -rf "$tmp"; return 1; }
  else
    install -Dm755 "$tmp/CrystalCoreSSHManager" "$bin" || { rm -rf "$tmp"; return 1; }
  fi
  rm -rf "$tmp"
  echo
  echo "Crystal-Core установлен: $bin"
  echo "Открыть: кнопка «Открыть на рабочем столе сервера» в Crystal-Core"
  echo "или команда в терминале рабочего стола сервера: $bin &"
}
install_app`

// appLaunchBody находит открытый рабочий стол этого пользователя (RDP, xrdp,
// локальный вход), берёт из его процесса DISPLAY, DBus и XDG-переменные и
// запускает приложение отвязанно от SSH-сессии.
const appLaunchBody = `bin="$HOME/.local/bin/CrystalCoreSSHManager"
launch_app() {
  if [ ! -x "$bin" ]; then
    echo "crystal-core: приложение не установлено ($bin). Сначала нажмите «Установить в терминале»."
    return 1
  fi
  uid=$(id -u)
  pid=""
  for name in xfce4-session gnome-session-b gnome-shell plasmashell mate-session cinnamon-sessio lxqt-session openbox; do
    for p in $(pgrep -u "$uid" -x "$name" 2>/dev/null); do
      if tr '\0' '\n' <"/proc/$p/environ" 2>/dev/null | grep -qE '^(DISPLAY|WAYLAND_DISPLAY)='; then
        pid=$p
        break 2
      fi
    done
  done
  if [ -z "$pid" ]; then
    echo "crystal-core: на сервере нет открытого рабочего стола пользователя $(id -un)."
    echo "Подключитесь по RDP (кнопка RDP на карточке сервера) и нажмите «Открыть» ещё раз"
    echo "или выполните в терминале рабочего стола: $bin &"
    return 1
  fi
  vars=$(tr '\0' '\n' <"/proc/$pid/environ" | grep -E '^(DISPLAY|WAYLAND_DISPLAY|XAUTHORITY|DBUS_SESSION_BUS_ADDRESS|XDG_RUNTIME_DIR|XDG_SESSION_TYPE|XDG_CURRENT_DESKTOP|SSH_AUTH_SOCK)=')
  # Окружение — ровно как у рабочего стола: если в нём нет XDG_RUNTIME_DIR,
  # значение SSH-сессии увело бы сокет single-instance в другой каталог, а
  # SSH_AUTH_SOCK этой вкладки умер бы вместе с ней (нужен ssh-agent стола).
  unset DISPLAY WAYLAND_DISPLAY XAUTHORITY DBUS_SESSION_BUS_ADDRESS XDG_RUNTIME_DIR XDG_SESSION_TYPE XDG_CURRENT_DESKTOP SSH_AUTH_SOCK
  set -f
  old_ifs=$IFS
  IFS='
'
  for kv in $vars; do export "$kv"; done
  IFS=$old_ifs
  set +f
  if ! setsid -f "$bin" </dev/null >/dev/null 2>&1; then
    nohup "$bin" </dev/null >/dev/null 2>&1 &
  fi
  sleep 2
  # Уже открытое окно повторный запуск только выводит на передний план.
  if pgrep -u "$uid" -x CrystalCoreSSHM >/dev/null 2>&1; then
    echo "Crystal-Core открыт на рабочем столе сервера (${WAYLAND_DISPLAY:-$DISPLAY})."
    return 0
  fi
  echo "crystal-core: приложение не запустилось. Выполните в терминале рабочего стола: $bin"
  return 1
}
launch_app`

// scripts — фиксированный набор команд, которые можно выполнить на сервере.
// Из GUI и командной строки передаётся только имя: произвольный текст
// команды через аргументы терминала не идёт.
var scripts = map[string]string{
	ScriptVPSSetup: `cd ~ || exit 1
if ! command -v dpkg >/dev/null 2>&1; then
  echo "vps-setup: нужен Ubuntu или Debian (dpkg не найден)"
else
  url="` + VPSSetupURL + `"
  echo "+ curl -fsSLo vps-setup $url"
  if curl -fsSLo vps-setup "$url" && chmod +x vps-setup; then
    if [ "$(id -u)" -eq 0 ]; then ./vps-setup; else sudo ./vps-setup; fi
  else
    echo "vps-setup: не удалось скачать установщик"
  fi
fi
echo
echo "Установщик завершил работу. Это обычная SSH-сессия; закройте вкладку или введите exit."
exec "${SHELL:-/bin/sh}" -l`,
	ScriptAppInstall: appInstallBody + keepSession,
	// При успехе вкладка закрывается сама, при ошибке остаётся, чтобы прочитать подсказку.
	ScriptAppLaunch: appLaunchBody + `
if [ $? -eq 0 ]; then
  echo "Вкладка закроется через 5 секунд."
  sleep 5
  exit 0
fi` + keepSession,
}

// IsScript сообщает, есть ли скрипт с таким именем.
func IsScript(name string) bool {
	_, ok := scripts[name]
	return ok
}

// remoteCommand оборачивает скрипт в sh -c: у пользователя на сервере может
// быть не POSIX-оболочка (fish), а ssh передаёт команду именно ей.
func remoteCommand(name string) (string, error) {
	body, ok := scripts[name]
	if !ok {
		return "", fmt.Errorf("unknown script %q", name)
	}
	return "sh -c " + shellQuote(body), nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}
