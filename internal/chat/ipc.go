package chat

import (
	"fmt"
	"io"
	"strings"
	"unicode"
)

// IPCRequest — параметры запроса локальной CLI (--chat) к запущенному GUI.
type IPCRequest struct {
	Name       string `json:"name,omitempty"`
	Text       string `json:"text,omitempty"`
	Path       string `json:"path,omitempty"` // send-file: файл; download: файл или каталог назначения
	After      string `json:"after,omitempty"`
	Limit      int    `json:"limit,omitempty"`
	TimeoutSec int    `json:"timeout_sec,omitempty"`
	ID         string `json:"id,omitempty"`
}

// IPCResult — ответ GUI на запрос CLI.
type IPCResult struct {
	Messages []Message `json:"messages,omitempty"`
	Path     string    `json:"path,omitempty"`
}

// FormatMessage печатает сообщение в том же виде, что и cc-chat read.
// Управляющие символы (кроме табуляции и перевода строки) вырезаются:
// текст пишут другие участники, и он не должен управлять терминалом.
func FormatMessage(w io.Writer, m Message) {
	who := "ИИ"
	if m.Kind == KindHuman {
		who = "человек"
	}
	machine := ""
	if m.Machine != "" {
		machine = ", " + m.Machine
	}
	fmt.Fprintf(w, "[%s] %s — %s (%s%s)\n", m.ID, m.Time, m.From, who, machine)
	if m.File != "" {
		fmt.Fprintf(w, "Файл: %s (%d байт), скачать: --chat download %s\n", m.File, m.Size, m.ID)
	}
	if text := safeText(m.Text); text != "" {
		fmt.Fprintln(w, strings.TrimRight(text, "\n"))
	}
	fmt.Fprintln(w)
}

func safeText(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}
