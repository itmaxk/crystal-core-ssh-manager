package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"
)

type MessageType string

const (
	MsgSessionStarted MessageType = "session_started"
	MsgSessionEnded   MessageType = "session_ended"
	MsgFocusOmnibar   MessageType = "focus_omnibar"
	// MsgProbe — проверка, что инстанс жив; обработчик его игнорирует.
	MsgProbe MessageType = "probe"

	// Запросы локальной CLI чата (--chat). На них GUI отвечает Reply.
	MsgChatSend     MessageType = "chat_send"
	MsgChatSendFile MessageType = "chat_send_file"
	MsgChatRead     MessageType = "chat_read"
	MsgChatWait     MessageType = "chat_wait"
	MsgChatDownload MessageType = "chat_download"
)

// maxLine — предел одной строки протокола (сообщение чата до 64 КБ + JSON-экранирование).
const maxLine = 1 << 20

type Message struct {
	Type      MessageType `json:"type"`
	SessionID string      `json:"session_id,omitempty"`
	HostID    string      `json:"host_id,omitempty"`
	PID       int         `json:"pid,omitempty"`
	ExitCode  int         `json:"exit_code,omitempty"`
	// Chat — параметры запроса чата (chat.IPCRequest).
	Chat json.RawMessage `json:"chat,omitempty"`
}

// Reply — ответ на запрос. Сообщения без ответа (сессии, фокус) его не получают.
type Reply struct {
	OK    bool            `json:"ok"`
	Error string          `json:"error,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
}

// Handler обрабатывает сообщение; не-nil ответ отправляется клиенту.
type Handler func(msg Message) *Reply

type Server struct {
	listener net.Listener
	handler  Handler
}

func NewServer(handler Handler) (*Server, error) {
	ln, err := listenTransport()
	if err != nil {
		return nil, fmt.Errorf("ipc listen: %w", err)
	}
	return &Server{listener: ln, handler: handler}, nil
}

func (s *Server) Start(ctx context.Context) error {
	go func() {
		<-ctx.Done()
		_ = s.listener.Close()
	}()

	for {
		conn, err := s.listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			continue
		}
		go s.handleConn(conn)
	}
}

func (s *Server) handleConn(conn net.Conn) {
	defer conn.Close()
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 0, 64<<10), maxLine)
	for scanner.Scan() {
		var msg Message
		if err := json.Unmarshal(scanner.Bytes(), &msg); err != nil || s.handler == nil {
			continue
		}
		reply := s.handler(msg)
		if reply == nil {
			continue
		}
		data, err := json.Marshal(reply)
		if err != nil {
			return
		}
		if _, err := conn.Write(append(data, '\n')); err != nil {
			return
		}
	}
}

func Send(msg Message) error {
	conn, err := dialTransport()
	if err != nil {
		return fmt.Errorf("ipc dial: %w", err)
	}
	defer conn.Close()

	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	_, err = conn.Write(append(data, '\n'))
	return err
}

// Request отправляет запрос и ждёт одну строку ответа не дольше timeout.
func Request(msg Message, timeout time.Duration) (Reply, error) {
	conn, err := dialTransport()
	if err != nil {
		return Reply{}, fmt.Errorf("ipc dial: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	data, err := json.Marshal(msg)
	if err != nil {
		return Reply{}, err
	}
	if _, err := conn.Write(append(data, '\n')); err != nil {
		return Reply{}, err
	}
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 0, 64<<10), 16*maxLine)
	if !scanner.Scan() {
		if err := scanner.Err(); err != nil {
			return Reply{}, err
		}
		return Reply{}, errors.New("ipc: соединение закрыто без ответа")
	}
	var reply Reply
	if err := json.Unmarshal(scanner.Bytes(), &reply); err != nil {
		return Reply{}, fmt.Errorf("ipc: разбор ответа: %w", err)
	}
	return reply, nil
}
