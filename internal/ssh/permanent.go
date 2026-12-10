package ssh

import (
	"errors"
	"fmt"
	"strings"
)

// IsPermanentDialError — ошибка подключения, которую повтор не исправит:
// сервер отклонил ключ или пароль, ключ хоста неизвестен или изменился.
// Автоповторы таких подключений сервер видит как перебор, и fail2ban
// блокирует IP (после VPS Setup — 5 неудач за 10 минут, бан на час),
// поэтому туннели и чат на них останавливаются.
func IsPermanentDialError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrHostKeyMismatch) || errors.Is(err, ErrHostKeyUnknown) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "unable to authenticate") ||
		strings.Contains(msg, "host key mismatch") ||
		strings.Contains(msg, ErrHostKeyMismatch.Error()) ||
		strings.Contains(msg, ErrHostKeyUnknown.Error())
}

// ExplainPermanentDialError — текст для туннеля или чата, остановленного на
// такой ошибке. user и addr (можно пустые) — под кем и куда был вход.
func ExplainPermanentDialError(err error, user, addr string) string {
	who := ""
	if user != "" && addr != "" {
		who = fmt.Sprintf(" для «%s» на %s", user, addr)
	}
	reason := "сервер отклонил ключ" + who + " — проверьте пользователя и ключ сервера (после переустановки ключ нужно установить заново через One-Click Bootstrap)"
	if user == "root" {
		reason = "сервер отклонил ключ" + who + " — вход под root, вероятно, закрыт (VPS Setup ставит PermitRootLogin no). " +
			"Перенесите ключ новому пользователю кнопкой «Перенести ключ» на карточке сервера или туннеля: карточка переключится на него, туннели перезапустятся"
	}
	msg := err.Error()
	if errors.Is(err, ErrHostKeyMismatch) || strings.Contains(msg, "host key mismatch") || strings.Contains(msg, ErrHostKeyMismatch.Error()) {
		reason = "ключ хоста изменился — если сервер переустановили, замените ключ через One-Click Bootstrap"
	} else if errors.Is(err, ErrHostKeyUnknown) || strings.Contains(msg, ErrHostKeyUnknown.Error()) {
		reason = "ключ хоста ещё не подтверждён — подключитесь один раз в терминале или через One-Click Bootstrap"
	}
	return "Повторы остановлены, чтобы fail2ban не заблокировал ваш IP: " + reason + ". (" + msg + ")"
}
