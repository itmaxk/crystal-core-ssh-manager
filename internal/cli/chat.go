package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"ssh-launcher/internal/chat"
	"ssh-launcher/internal/ipc"
)

const chatUsage = `Чат Crystal-Core для ИИ-агентов (приложение должно быть запущено).

  --chat read [--after ID] [--limit N] [--json]        последние сообщения (по умолчанию 20)
  --chat send [--name ИМЯ] [ТЕКСТ...]                  отправить сообщение (без ТЕКСТА читается stdin)
  --chat send-file [--name ИМЯ] ПУТЬ [ТЕКСТ...]        отправить файл
  --chat wait [--after ID] [--timeout СЕК] [--json]    дождаться новых сообщений (код 2 — таймаут)
  --chat download ID [--to ПАПКА]                      скачать вложение (по умолчанию в текущую папку)

ID сообщения печатается в квадратных скобках.
`

// exitTimeout — wait не дождался сообщений.
const exitTimeout = 2

type chatArgs struct {
	cmd     string
	name    string
	after   string
	limit   int
	timeout int
	to      string
	json    bool
	rest    []string
}

// IsChatFlag сообщает, что аргумент — флаг --chat (в том числе --chat=read).
func IsChatFlag(arg string) bool {
	trimmed := strings.TrimLeft(arg, "-")
	return len(trimmed) < len(arg) && (trimmed == "chat" || strings.HasPrefix(trimmed, "chat="))
}

// parseChatArgs разбирает аргументы после --chat. Флаги можно ставить в любом
// месте до "--"; всё остальное — позиционные аргументы.
func parseChatArgs(args []string) (chatArgs, error) {
	var out chatArgs
	i := 0
	for i < len(args) && !IsChatFlag(args[i]) {
		i++
	}
	if i == len(args) {
		return out, errors.New("нет флага --chat")
	}
	if _, sub, ok := strings.Cut(args[i], "="); ok {
		out.cmd = sub
		i++
	} else {
		i++
		if i < len(args) {
			out.cmd = args[i]
			i++
		}
	}
	if out.cmd == "" {
		out.cmd = "help"
	}

	value := func(flag string) (string, error) {
		if i+1 >= len(args) {
			return "", fmt.Errorf("нужно значение после %s", flag)
		}
		i++
		return args[i], nil
	}
	number := func(flag string) (int, error) {
		v, err := value(flag)
		if err != nil {
			return 0, err
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return 0, fmt.Errorf("%s: нужно неотрицательное число", flag)
		}
		return n, nil
	}

	args = expandInlineValues(args[i:])
	for i = 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			out.rest = append(out.rest, args[i+1:]...)
			break
		}
		var err error
		switch arg {
		case "--name":
			out.name, err = value(arg)
		case "--after":
			out.after, err = value(arg)
		case "--to":
			out.to, err = value(arg)
		case "--limit":
			out.limit, err = number(arg)
		case "--timeout":
			out.timeout, err = number(arg)
		case "--json":
			out.json = true
		case "-h", "--help":
			out.cmd = "help"
		default:
			if strings.HasPrefix(arg, "--") {
				return out, fmt.Errorf("неизвестный параметр %s", arg)
			}
			out.rest = append(out.rest, arg)
		}
		if err != nil {
			return out, err
		}
	}
	if out.after != "" && !chat.ValidID(out.after) {
		return out, fmt.Errorf("неверный id в --after: %q", out.after)
	}
	return out, nil
}

// expandInlineValues превращает --name=X в "--name", "X" (до разделителя "--").
func expandInlineValues(args []string) []string {
	out := make([]string, 0, len(args))
	for i, arg := range args {
		if arg == "--" {
			return append(out, args[i:]...)
		}
		flag, value, ok := strings.Cut(arg, "=")
		switch {
		case ok && (flag == "--name" || flag == "--after" || flag == "--to" || flag == "--limit" || flag == "--timeout"):
			out = append(out, flag, value)
		default:
			out = append(out, arg)
		}
	}
	return out
}

// RunChat — точка входа --chat. args — аргументы процесса без имени программы.
func RunChat(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintf(stderr, "crystal-core chat: %v\n", err)
		return 1
	}
	a, err := parseChatArgs(args)
	if err != nil {
		fmt.Fprint(stderr, chatUsage)
		return fail(err)
	}

	req := chat.IPCRequest{Name: a.name, After: a.after, Limit: a.limit, TimeoutSec: a.timeout}
	var typ ipc.MessageType
	timeout := 30 * time.Second

	switch a.cmd {
	case "help":
		fmt.Fprint(stdout, chatUsage)
		return 0
	case "read":
		typ = ipc.MsgChatRead
	case "send":
		typ = ipc.MsgChatSend
		if len(a.rest) > 0 {
			req.Text = strings.Join(a.rest, " ")
		} else {
			data, err := io.ReadAll(io.LimitReader(stdin, chat.MaxTextBytes+1))
			if err != nil {
				return fail(err)
			}
			req.Text = strings.TrimRight(string(data), "\r\n")
		}
	case "send-file":
		typ = ipc.MsgChatSendFile
		if len(a.rest) == 0 {
			return fail(errors.New("укажите путь к файлу"))
		}
		if req.Path, err = filepath.Abs(a.rest[0]); err != nil {
			return fail(err)
		}
		req.Text = strings.Join(a.rest[1:], " ")
		timeout = 30 * time.Minute
	case "wait":
		typ = ipc.MsgChatWait
		if req.TimeoutSec == 0 {
			req.TimeoutSec = 300
		}
		timeout = time.Duration(req.TimeoutSec)*time.Second + 15*time.Second
	case "download":
		typ = ipc.MsgChatDownload
		if len(a.rest) != 1 || !chat.ValidID(a.rest[0]) {
			return fail(errors.New("укажите id сообщения с файлом: --chat download <id>"))
		}
		req.ID = a.rest[0]
		dir := a.to
		if dir == "" {
			dir = "."
		}
		if req.Path, err = filepath.Abs(dir); err != nil {
			return fail(err)
		}
		timeout = 30 * time.Minute
	default:
		fmt.Fprint(stderr, chatUsage)
		return fail(fmt.Errorf("неизвестная команда %q", a.cmd))
	}

	payload, err := json.Marshal(req)
	if err != nil {
		return fail(err)
	}
	reply, err := ipc.Request(ipc.Message{Type: typ, Chat: payload}, timeout)
	if err != nil {
		if strings.Contains(err.Error(), "ipc dial") {
			return fail(errors.New("Crystal-Core SSH Manager не запущен: откройте приложение (оно может работать в трее)"))
		}
		return fail(err)
	}
	if !reply.OK {
		return fail(errors.New(reply.Error))
	}
	var res chat.IPCResult
	if len(reply.Data) > 0 {
		if err := json.Unmarshal(reply.Data, &res); err != nil {
			return fail(err)
		}
	}

	if a.json {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(res)
		if typ == ipc.MsgChatWait && len(res.Messages) == 0 {
			return exitTimeout
		}
		return 0
	}

	switch typ {
	case ipc.MsgChatSend, ipc.MsgChatSendFile:
		if len(res.Messages) > 0 {
			fmt.Fprintln(stdout, res.Messages[0].ID)
		}
	case ipc.MsgChatDownload:
		fmt.Fprintln(stdout, res.Path)
	default:
		if len(res.Messages) == 0 {
			fmt.Fprintln(stdout, "(новых сообщений нет)")
			if typ == ipc.MsgChatWait {
				return exitTimeout
			}
			return 0
		}
		for _, m := range res.Messages {
			chat.FormatMessage(stdout, m)
		}
	}
	return 0
}
