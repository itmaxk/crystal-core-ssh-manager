//go:build !windows

package ipc

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestRequestReply(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	got := make(chan Message, 2)
	srv, err := NewServer(func(msg Message) *Reply {
		got <- msg
		if msg.Type == MsgChatRead {
			return &Reply{OK: true, Data: json.RawMessage(`{"n":1}`)}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.Start(ctx) }()

	// Старые сообщения без ответа работают как раньше.
	if err := Send(Message{Type: MsgSessionEnded, SessionID: "s"}); err != nil {
		t.Fatal(err)
	}
	if m := <-got; m.Type != MsgSessionEnded {
		t.Fatalf("got %+v", m)
	}

	big := strings.Repeat("я", 40<<10) // > 64 КБ после JSON — проверяем увеличенный буфер
	payload, _ := json.Marshal(map[string]string{"text": big})
	reply, err := Request(Message{Type: MsgChatRead, Chat: payload}, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !reply.OK || string(reply.Data) != `{"n":1}` {
		t.Fatalf("reply %+v", reply)
	}
	if m := <-got; !strings.Contains(string(m.Chat), big) {
		t.Fatal("chat payload truncated")
	}
}

func TestRequestNoServer(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	if _, err := Request(Message{Type: MsgChatRead}, time.Second); err == nil || !strings.Contains(err.Error(), "ipc dial") {
		t.Fatalf("expected dial error, got %v", err)
	}
}
