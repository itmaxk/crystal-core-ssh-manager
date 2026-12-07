//go:build !windows

package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ssh-launcher/internal/chat"
	"ssh-launcher/internal/cli"
	"ssh-launcher/internal/ipc"
)

// Сквозной путь агента: CLI --chat → IPC → App → Hub → каталог чата.
func TestChatCLIEndToEnd(t *testing.T) {
	// На macOS путь unix-сокета ограничен 104 байтами, а t.TempDir() там длинный.
	runtimeDir, err := os.MkdirTemp("", "cc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(runtimeDir) })
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	hub := chat.NewHub(chat.HubConfig{Connect: chat.LocalConnector(t.TempDir()), PollInterval: 20 * time.Millisecond})
	hub.Start(ctx)
	t.Cleanup(hub.Stop)
	deadline := time.Now().Add(5 * time.Second)
	for hub.Status().State != "online" {
		if time.Now().After(deadline) {
			t.Fatal("hub not online")
		}
		time.Sleep(10 * time.Millisecond)
	}

	a := &App{ctx: ctx, bgCtx: ctx, chatHub: hub}
	srv, err := ipc.NewServer(a.handleChatIPC)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Start(ctx) }()

	run := func(stdin string, args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		code := cli.RunChat(append([]string{"--chat"}, args...), strings.NewReader(stdin), &out, &errOut)
		return code, out.String(), errOut.String()
	}

	code, out, errOut := run("", "send", "--name", "Claude", "привет", "из", "CLI")
	if code != 0 {
		t.Fatalf("send: %d %s", code, errOut)
	}
	sentID := strings.TrimSpace(out)
	m, ok := hub.Find(sentID)
	if !ok || m.Kind != chat.KindAI || m.From != "Claude" || m.Text != "привет из CLI" {
		t.Fatalf("sent message: %+v (found %v)", m, ok)
	}

	if code, out, _ := run("", "read"); code != 0 || !strings.Contains(out, "["+sentID+"]") || !strings.Contains(out, "Claude (ИИ") {
		t.Fatalf("read: %d\n%s", code, out)
	}

	// wait получает ответ человека, пришедший позже.
	type result struct {
		code int
		out  string
	}
	waited := make(chan result, 1)
	go func() {
		code, out, _ := run("", "wait", "--after", sentID, "--timeout", "5")
		waited <- result{code, out}
	}()
	time.Sleep(100 * time.Millisecond)
	if _, err := hub.Send(chat.Message{From: "Макс", Kind: chat.KindHuman, Machine: "laptop", Text: "ответ"}); err != nil {
		t.Fatal(err)
	}
	if r := <-waited; r.code != 0 || !strings.Contains(r.out, "Макс (человек, laptop)") {
		t.Fatalf("wait: %d\n%s", r.code, r.out)
	}
	if code, _, _ := run("", "wait", "--timeout", "1"); code != 2 {
		t.Fatalf("wait timeout exit code %d, want 2", code)
	}

	// Файл: отправка и скачивание в каталог без перезаписи.
	src := filepath.Join(t.TempDir(), "report.txt")
	if err := os.WriteFile(src, []byte("payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = run("", "send-file", "--name", "Claude", src, "отчёт")
	if code != 0 {
		t.Fatalf("send-file: %d %s", code, errOut)
	}
	fileID := strings.TrimSpace(out)
	dir := t.TempDir()
	for _, want := range []string{"report.txt", "report (1).txt"} {
		code, out, errOut = run("", "download", fileID, "--to", dir)
		if code != 0 || strings.TrimSpace(out) != filepath.Join(dir, want) {
			t.Fatalf("download: %d %q %s", code, out, errOut)
		}
		if got, _ := os.ReadFile(filepath.Join(dir, want)); string(got) != "payload" {
			t.Fatalf("downloaded %q", got)
		}
	}

	// Пустое сообщение отклоняется.
	if code, _, errOut := run("  \n", "send"); code != 1 || !strings.Contains(errOut, "пустое") {
		t.Fatalf("empty send: %d %s", code, errOut)
	}
}

func TestChatIPCNotConfigured(t *testing.T) {
	a := &App{ctx: context.Background(), bgCtx: context.Background()}
	reply := a.handleChatIPC(ipc.Message{Type: ipc.MsgChatRead})
	if reply == nil || reply.OK || !strings.Contains(reply.Error, "чат не настроен") {
		t.Fatalf("reply %+v", reply)
	}
}

func TestDownloadTarget(t *testing.T) {
	dir := t.TempDir()
	if _, err := downloadTarget("relative", "a.txt"); err == nil {
		t.Fatal("relative path accepted")
	}
	existing := filepath.Join(dir, "x.bin")
	if err := os.WriteFile(existing, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := downloadTarget(existing, "a.txt"); err == nil {
		t.Fatal("overwrite of existing file allowed")
	}
	if got, err := downloadTarget(dir, "x.bin"); err != nil || got != filepath.Join(dir, "x (1).bin") {
		t.Fatalf("got %q %v", got, err)
	}
}
