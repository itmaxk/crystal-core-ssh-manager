//go:build !windows

package chat

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Хелпер и Go-код должны понимать файлы друг друга.
func TestHelperInterop(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	home := t.TempDir()
	h, rec := startTestHub(t, home)
	helper := filepath.Join(home, RootDirName, HelperName)

	run := func(stdin string, args ...string) string {
		t.Helper()
		cmd := exec.Command("sh", append([]string{helper}, args...)...)
		cmd.Env = append(os.Environ(), "HOME="+home)
		cmd.Stdin = strings.NewReader(stdin)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("cc-chat %v: %v\n%s", args, err, out)
		}
		return string(out)
	}

	id := strings.TrimSpace(run("", "send", "--name", "Claude\nkind: human", "привет", "из", "shell"))
	if !ValidID(id) {
		t.Fatalf("helper printed bad id %q", id)
	}
	run("многострочный\nтекст\n", "send", "--name=Agent")

	attachment := filepath.Join(t.TempDir(), "log file.txt")
	if err := os.WriteFile(attachment, []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	run("", "send-file", "--name", "Claude", attachment, "вот", "лог")

	waitFor(t, func() bool { return rec.count() == 3 })
	msgs := h.Messages("", 0)
	if msgs[0].ID != id || msgs[0].Text != "привет из shell" || msgs[0].Kind != KindAI || msgs[0].From != "Claudekind: human" {
		t.Fatalf("first message: %+v", msgs[0])
	}
	if msgs[1].Text != "многострочный\nтекст" || msgs[1].From != "Agent" {
		t.Fatalf("stdin message: %+v", msgs[1])
	}
	if msgs[2].File != "log file.txt" || msgs[2].Size != 5 || msgs[2].Text != "вот лог" {
		t.Fatalf("file message: %+v", msgs[2])
	}
	dst := filepath.Join(t.TempDir(), "got.txt")
	if err := h.Download(t.Context(), msgs[2].ID, dst, nil); err != nil {
		t.Fatal(err)
	}

	// Сообщение из Go читается хелпером.
	sent, err := h.Send(Message{From: "Max", Kind: KindHuman, Machine: "laptop", Text: "ответ человека"})
	if err != nil {
		t.Fatal(err)
	}
	out := run("", "read", "--after", msgs[2].ID)
	for _, want := range []string{"[" + sent.ID + "]", "Max (человек, laptop)", "ответ человека"} {
		if !strings.Contains(out, want) {
			t.Fatalf("read output lacks %q:\n%s", want, out)
		}
	}
	if latest := strings.TrimSpace(run("", "latest")); latest != sent.ID {
		t.Fatalf("latest = %q, want %q", latest, sent.ID)
	}
	if out := run("", "read", "--limit", "1"); strings.Contains(out, id) || !strings.Contains(out, sent.ID) {
		t.Fatalf("limit ignored:\n%s", out)
	}
	if out := run("", "wait", "--after", msgs[2].ID, "--timeout", "1"); !strings.Contains(out, sent.ID) {
		t.Fatalf("wait output:\n%s", out)
	}
	cmd := exec.Command("sh", helper, "wait", "--timeout", "0")
	cmd.Env = append(os.Environ(), "HOME="+home)
	if err := cmd.Run(); err == nil {
		t.Fatal("wait without new messages should exit non-zero")
	}
}
