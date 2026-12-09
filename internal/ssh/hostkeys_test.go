package ssh

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// setTestHome подменяет домашнюю папку: os.UserHomeDir берёт её из HOME,
// а в Windows — из USERPROFILE.
func setTestHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home
}

func testHostKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestReplaceKnownHost(t *testing.T) {
	home := setTestHome(t)
	path := filepath.Join(home, ".ssh", "known_hosts")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}

	oldKey, newKey, otherKey := testHostKey(t), testHostKey(t), testHostKey(t)
	const host = "150.241.88.59"
	remote := &net.TCPAddr{IP: net.ParseIP(host), Port: 22}
	keep := []string{
		"# comment " + host,
		knownhosts.Line([]string{"other.example"}, otherKey),
		knownhosts.Line([]string{"[" + host + "]:2222"}, otherKey),
		knownhosts.Line([]string{"150.241.88.*"}, otherKey),
		"@cert-authority " + knownhosts.Line([]string{host}, otherKey),
	}
	content := strings.Join(append(keep[:3:3],
		knownhosts.Line([]string{host}, oldKey),
		knownhosts.Line([]string{knownhosts.HashHostname(host)}, oldKey),
		knownhosts.Line([]string{"alias.example", host}, oldKey)+" my comment",
		keep[3],
		keep[4],
	), "\n") // без перевода строки в конце
	if err := os.WriteFile(path, []byte(content), 0640); err != nil {
		t.Fatal(err)
	}

	if _, recorded, err := hostKeyStatus(host+":22", remote, newKey); !errors.Is(err, ErrHostKeyMismatch) || len(recorded) == 0 {
		t.Fatalf("before replace: err=%v recorded=%v, want mismatch", err, recorded)
	}

	if err := ReplaceKnownHost(host+":22", remote, newKey); err != nil {
		t.Fatal(err)
	}

	data, _ := os.ReadFile(path)
	got := string(data)
	for _, line := range keep {
		if !strings.Contains(got, line+"\n") {
			t.Errorf("unrelated line was changed or dropped: %q\n%s", line, got)
		}
	}
	oldBody := strings.Fields(string(ssh.MarshalAuthorizedKey(oldKey)))[1]
	if strings.Count(got, oldBody) != 1 || !strings.Contains(got, "alias.example "+knownhosts.Line(nil, oldKey)[1:]+" my comment\n") {
		t.Errorf("old key must remain only for alias.example, with its comment:\n%s", got)
	}
	if !strings.HasSuffix(got, knownhosts.Line([]string{host}, newKey)+"\n") {
		t.Errorf("new key not appended:\n%s", got)
	}
	// В Windows нет POSIX-прав: os.Stat всегда отдаёт 0666.
	if fi, _ := os.Stat(path); runtime.GOOS != "windows" && fi.Mode().Perm() != 0640 {
		t.Errorf("file mode changed to %v", fi.Mode().Perm())
	}

	if ok, err := checkKnownHost(host+":22", remote, newKey); !ok || err != nil {
		t.Fatalf("new key must be trusted: ok=%v err=%v", ok, err)
	}
	if _, err := checkKnownHost(host+":22", remote, oldKey); !errors.Is(err, ErrHostKeyMismatch) {
		t.Fatalf("old key must no longer be trusted, got %v", err)
	}
}

func TestReplaceKnownHostCreatesFile(t *testing.T) {
	home := setTestHome(t)
	key := testHostKey(t)
	if err := ReplaceKnownHost("10.0.0.1:2222", nil, key); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(home, ".ssh", "known_hosts"))
	if err != nil {
		t.Fatal(err)
	}
	if want := knownhosts.Line([]string{"[10.0.0.1]:2222"}, key) + "\n"; string(data) != want {
		t.Fatalf("known_hosts = %q, want %q", data, want)
	}
}
