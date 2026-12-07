// Package chat — чат людей и ИИ-агентов поверх общего сервера (hub).
//
// Чат хранится на сервере в ~/crystal-core-chat: одно сообщение — один файл
// messages/<id>.msg, вложения — files/<id>/<имя>. Каждая установка приложения
// заходит туда по SSH/SFTP и подтягивает новые файлы, а агенты на сервере пишут
// в тот же каталог через shell-хелпер cc-chat.
package chat

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	KindHuman = "human"
	KindAI    = "ai"

	// DefaultAgentName — подпись агента, если он не передал --name.
	DefaultAgentName = "ИИ-агент"

	MaxTextBytes = 64 << 10
	MaxFileBytes = 200 << 20
	MaxNameRunes = 64
	maxFileRunes = 128

	msgExt = ".msg"
)

// Message — одно сообщение чата.
type Message struct {
	ID      string `json:"id"`
	From    string `json:"from"`
	Kind    string `json:"kind"`
	Machine string `json:"machine"`
	Time    string `json:"time"`
	Text    string `json:"text"`
	File    string `json:"file,omitempty"`
	Size    int64  `json:"size,omitempty"`
}

var idRe = regexp.MustCompile(`^[0-9]{19}-[a-z0-9]{6}$`)

// ValidID проверяет id сообщения: от него строятся пути на сервере.
func ValidID(id string) bool { return idRe.MatchString(id) }

// NewID — <unix-наносекунды UTC>-<6 случайных символов>: строки сортируются
// в хронологическом порядке, а случайный хвост исключает коллизии.
func NewID(now time.Time) string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	var raw [6]byte
	_, _ = rand.Read(raw[:])
	suffix := make([]byte, len(raw))
	for i, b := range raw {
		suffix[i] = alphabet[int(b)%len(alphabet)]
	}
	return fmt.Sprintf("%019d-%s", now.UTC().UnixNano(), suffix)
}

// IDFromFileName возвращает id для имени файла messages/<id>.msg.
func IDFromFileName(name string) (string, bool) {
	id, ok := strings.CutSuffix(name, msgExt)
	if !ok || !ValidID(id) {
		return "", false
	}
	return id, true
}

// FileName — имя файла сообщения в каталоге messages.
func FileName(id string) string { return id + msgExt }

// CleanLine приводит значение заголовка к одной строке без управляющих
// символов и обрезает его до max рун.
func CleanLine(s string, max int) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == ' ' || r == ' ' {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > max {
		s = string([]rune(s)[:max])
	}
	return strings.TrimSpace(s)
}

// CleanName — подпись автора или имя машины.
func CleanName(s string) string { return CleanLine(s, MaxNameRunes) }

// ValidFileName — имя вложения, из которого безопасно строить путь
// files/<id>/<имя>: одна компонента пути без управляющих символов.
func ValidFileName(name string) bool {
	if name == "" || len(name) > 255 || !utf8.ValidString(name) ||
		strings.HasPrefix(name, ".") || strings.ContainsAny(name, `/\`) {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// CleanFileName приводит базовое имя локального файла к допустимому имени вложения.
func CleanFileName(name string) (string, error) {
	clean := CleanLine(strings.NewReplacer(`/`, "", `\`, "").Replace(name), maxFileRunes)
	if !ValidFileName(clean) {
		return "", fmt.Errorf("недопустимое имя файла %q", name)
	}
	return clean, nil
}

// Normalize проверяет и очищает поля перед записью.
func (m *Message) Normalize() error {
	if !ValidID(m.ID) {
		return fmt.Errorf("недопустимый id сообщения %q", m.ID)
	}
	m.From = CleanName(m.From)
	if m.From == "" {
		if m.Kind == KindHuman {
			return errors.New("не указано имя отправителя")
		}
		m.From = DefaultAgentName
	}
	if m.Kind != KindHuman {
		m.Kind = KindAI
	}
	m.Machine = CleanName(m.Machine)
	m.Text = strings.ToValidUTF8(strings.ReplaceAll(m.Text, "\r\n", "\n"), "")
	if len(m.Text) > MaxTextBytes {
		return fmt.Errorf("сообщение длиннее %d КБ", MaxTextBytes>>10)
	}
	if m.File != "" {
		name, err := CleanFileName(m.File)
		if err != nil {
			return err
		}
		m.File = name
	}
	if m.File == "" && strings.TrimSpace(m.Text) == "" {
		return errors.New("пустое сообщение")
	}
	if m.Time == "" {
		m.Time = time.Now().UTC().Format(time.RFC3339)
	}
	m.Time = CleanLine(m.Time, 40)
	return nil
}

// Encode сериализует сообщение: заголовки "ключ: значение", пустая строка, тело.
// Формат совпадает с тем, что пишет cc-chat.sh.
func Encode(m Message) ([]byte, error) {
	if err := m.Normalize(); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "id: %s\nfrom: %s\nkind: %s\nmachine: %s\ntime: %s\n", m.ID, m.From, m.Kind, m.Machine, m.Time)
	if m.File != "" {
		fmt.Fprintf(&b, "file: %s\nsize: %d\n", m.File, m.Size)
	}
	b.WriteString("\n")
	b.WriteString(m.Text)
	return b.Bytes(), nil
}

// Parse разбирает файл сообщения. id берётся из имени файла: содержимому
// сервера мы не доверяем, поэтому поле id внутри файла не может подменить путь.
func Parse(id string, r io.Reader) (Message, error) {
	if !ValidID(id) {
		return Message{}, fmt.Errorf("недопустимый id %q", id)
	}
	data, err := io.ReadAll(io.LimitReader(r, MaxTextBytes+4096))
	if err != nil {
		return Message{}, err
	}
	m := Message{ID: id}
	rest := data
	headerDone := false
	for len(rest) > 0 {
		nl := bytes.IndexByte(rest, '\n')
		if nl < 0 {
			break
		}
		line := strings.TrimSuffix(string(rest[:nl]), "\r")
		rest = rest[nl+1:]
		if line == "" {
			headerDone = true
			break
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		// Имя файла должно совпасть с именем на диске байт в байт,
		// поэтому снимаем только один пробел после двоеточия.
		value = strings.TrimSuffix(strings.TrimPrefix(value, " "), "\r")
		switch strings.TrimSpace(key) {
		case "from":
			m.From = value
		case "kind":
			m.Kind = value
		case "machine":
			m.Machine = value
		case "time":
			m.Time = value
		case "file":
			m.File = value
		case "size":
			m.Size, _ = strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		}
	}
	if !headerDone {
		return Message{}, errors.New("повреждённое сообщение: нет конца заголовков")
	}
	m.Text = string(rest)
	m.From = CleanName(m.From)
	if m.From == "" {
		m.From = DefaultAgentName
	}
	if m.Kind != KindHuman {
		m.Kind = KindAI
	}
	m.Machine = CleanName(m.Machine)
	m.Time = CleanLine(m.Time, 40)
	m.Text = strings.ToValidUTF8(strings.ReplaceAll(m.Text, "\r\n", "\n"), "")
	if len(m.Text) > MaxTextBytes {
		m.Text = m.Text[:MaxTextBytes]
		m.Text = strings.ToValidUTF8(m.Text, "")
	}
	if m.File != "" && !ValidFileName(m.File) {
		m.File = ""
	}
	if m.File == "" {
		m.Size = 0
	}
	if m.Size < 0 {
		m.Size = 0
	}
	return m, nil
}
