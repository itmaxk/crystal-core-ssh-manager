//go:build !windows

package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ssh-launcher/internal/chat"
)

// Сервер чата — эта машина: каталог ~/crystal-core-chat без SSH и без хостов.
func TestChatLocalHub(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	home := t.TempDir()
	t.Setenv("HOME", home)
	a := newTestApp(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	a.bgCtx = ctx
	t.Cleanup(a.stopChat)

	st, err := a.ConfigureChat(ChatConfigInput{HubHostID: ChatLocalHub, DisplayName: "Макс"})
	if err != nil {
		t.Fatal(err)
	}
	if !st.Configured || !st.Local || st.HubName != "Этот компьютер" || !strings.HasSuffix(st.HubAddress, "@"+st.Machine) {
		t.Fatalf("state: %+v", st)
	}

	deadline := time.Now().Add(10 * time.Second)
	for {
		st, _ = a.GetChatState()
		if st.Status.State == "online" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("local hub not online: %+v", st.Status)
		}
		time.Sleep(20 * time.Millisecond)
	}

	m, err := a.SendChatMessage("с сервера")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, chat.RootDirName, "messages", chat.FileName(m.ID))); err != nil {
		t.Fatalf("message not in ~/%s: %v", chat.RootDirName, err)
	}
	if _, err := os.Stat(filepath.Join(home, chat.RootDirName, chat.HelperName)); err != nil {
		t.Fatalf("helper for agents not installed: %v", err)
	}

	// Настройка переживает перезапуск.
	cfg, err := loadChatConfig()
	if err != nil || cfg.HubHostID != ChatLocalHub {
		t.Fatalf("saved config: %+v %v", cfg, err)
	}

	prompt, err := a.GetChatAgentPrompt()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Сервер чата — эта машина", "--chat send --name", "~/crystal-core-chat/cc-chat", "без явного подтверждения"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, prompt)
		}
	}
}
