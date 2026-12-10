package app

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
	"ssh-launcher/internal/crypto"
	sshsvc "ssh-launcher/internal/ssh"
)

// testSSHServer — минимальный SSH-сервер: вход по паролю или по ключам из
// authorized_keys в home, exec-запросы выполняются локальным sh с HOME=home.
type testSSHServer struct {
	addr string
	home string
}

func startTestSSHServer(t *testing.T, password string) *testSSHServer {
	t.Helper()
	srv := &testSSHServer{home: t.TempDir()}

	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			data, _ := os.ReadFile(filepath.Join(srv.home, ".ssh", "authorized_keys"))
			for len(data) > 0 {
				pub, _, _, rest, err := ssh.ParseAuthorizedKey(data)
				if err != nil {
					break
				}
				if bytes.Equal(pub.Marshal(), key.Marshal()) {
					return nil, nil
				}
				data = rest
			}
			return nil, errors.New("unknown key")
		},
	}
	// Пустой password — сервер с выключенным входом по паролю.
	if password != "" {
		cfg.PasswordCallback = func(_ ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
			if string(p) == password {
				return nil, nil
			}
			return nil, errors.New("wrong password")
		}
	}
	cfg.AddHostKey(hostSigner)
	// Как у типичного OpenSSH-сервера: есть ещё ECDSA-ключ, который клиент Go
	// по умолчанию предпочитает ed25519, а в known_hosts записан только ed25519.
	ecdsaPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecdsaSigner, err := ssh.NewSignerFromKey(ecdsaPriv)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AddHostKey(ecdsaSigner)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	srv.addr = ln.Addr().String()

	// Хост заранее доверенный: проверка отпечатка — не предмет этих тестов.
	if err := sshsvc.AddKnownHost(srv.addr, hostSigner.PublicKey()); err != nil {
		t.Fatal(err)
	}

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go srv.serve(conn, cfg)
		}
	}()
	return srv
}

func (s *testSSHServer) serve(conn net.Conn, cfg *ssh.ServerConfig) {
	defer conn.Close()
	_, chans, reqs, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != "session" {
			_ = nc.Reject(ssh.UnknownChannelType, "only sessions")
			continue
		}
		ch, chReqs, err := nc.Accept()
		if err != nil {
			continue
		}
		go s.session(ch, chReqs)
	}
}

func (s *testSSHServer) session(ch ssh.Channel, reqs <-chan *ssh.Request) {
	defer ch.Close()
	for req := range reqs {
		if req.Type != "exec" || len(req.Payload) < 4 {
			_ = req.Reply(false, nil)
			continue
		}
		n := binary.BigEndian.Uint32(req.Payload)
		command := string(req.Payload[4 : 4+n])
		_ = req.Reply(true, nil)

		cmd := exec.Command("sh", "-c", command)
		cmd.Env = append(os.Environ(), "HOME="+s.home)
		cmd.Stdin = ch
		cmd.Stdout = ch
		cmd.Stderr = ch.Stderr()
		status := uint32(0)
		if err := cmd.Run(); err != nil {
			status = 1
		}
		_, _ = io.Copy(io.Discard, ch)
		_, _ = ch.SendRequest("exit-status", false, binary.BigEndian.AppendUint32(nil, status))
		return
	}
}

func (s *testSSHServer) authorizedKeys(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(s.home, ".ssh", "authorized_keys"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func bootstrapInput(srv *testSSHServer, password string) BootstrapInput {
	host, portStr, _ := net.SplitHostPort(srv.addr)
	port, _ := strconv.Atoi(portStr)
	return BootstrapInput{Hostname: host, Port: port, Username: "root", Password: password, NewKey: true}
}

func TestBootstrapGeneratesNewKey(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test server runs POSIX sh")
	}
	t.Setenv("HOME", t.TempDir())
	a := newTestApp(t)
	srv := startTestSSHServer(t, "secret")

	res, err := a.RunBootstrap(bootstrapInput(srv, "secret"))
	if err != nil {
		t.Fatal(err)
	}
	if res.KeyName != "root@127.0.0.1" || res.KeyID == "" || res.KeyAlreadyPresent {
		t.Fatalf("unexpected result: %+v", res)
	}
	keys, err := a.ListKeys()
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 1 || keys[0].ID != res.KeyID || keys[0].KeyType != "ed25519" || !keys[0].IsDefault {
		t.Fatalf("new key must be saved as the only, default key: %+v", keys)
	}
	if !strings.Contains(srv.authorizedKeys(t), keys[0].PublicKey) {
		t.Fatalf("authorized_keys lacks the new key:\n%s", srv.authorizedKeys(t))
	}
	// Сохранённый приватный ключ должен совпадать с установленным публичным.
	stored, err := a.store.Keys.GetByID(a.ctx, res.KeyID)
	if err != nil {
		t.Fatal(err)
	}
	privPEM, _, err := a.decryptKey(stored)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.ParsePrivateKey(privPEM)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))); !strings.HasPrefix(keys[0].PublicKey, got) {
		t.Fatalf("stored private key does not match public key %q", keys[0].PublicKey)
	}

	// Повторная настройка того же сервера создаёт ещё один ключ с уникальным
	// именем и не трогает ключ по умолчанию.
	res2, err := a.RunBootstrap(bootstrapInput(srv, "secret"))
	if err != nil {
		t.Fatal(err)
	}
	if res2.KeyName != "root@127.0.0.1 (2)" || res2.KeyID == res.KeyID {
		t.Fatalf("unexpected second result: %+v", res2)
	}
	keys, _ = a.ListKeys()
	if len(keys) != 2 || keys[0].ID != res.KeyID || keys[1].IsDefault {
		t.Fatalf("first key must stay default: %+v", keys)
	}
	if n := strings.Count(srv.authorizedKeys(t), "ssh-ed25519 "); n != 2 {
		t.Fatalf("authorized_keys has %d keys, want 2", n)
	}
}

func TestBootstrapNewKeyNotSavedOnFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test server runs POSIX sh")
	}
	t.Setenv("HOME", t.TempDir())
	a := newTestApp(t)
	srv := startTestSSHServer(t, "secret")

	_, err := a.RunBootstrap(bootstrapInput(srv, "wrong"))
	if !errors.Is(err, sshsvc.ErrPasswordRejected) || errors.Is(err, sshsvc.ErrPasswordAuthDisabled) {
		t.Fatalf("wrong password: err = %v, want ErrPasswordRejected", err)
	}
	// По этому началу окно Bootstrap предлагает ввести новый пароль.
	if !strings.HasPrefix(err.Error(), "Сервер отклонил пароль") {
		t.Errorf("hint must start with «Сервер отклонил пароль»:\n%s", err)
	}
	for _, want := range []string{"«root»", "PermitRootLogin", "Подробности: "} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("hint lacks %q:\n%s", want, err)
		}
	}
	if keys, _ := a.ListKeys(); len(keys) != 0 {
		t.Fatalf("failed bootstrap must not leave keys in the vault: %+v", keys)
	}
}

func TestBootstrapExistingKey(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test server runs POSIX sh")
	}
	t.Setenv("HOME", t.TempDir())
	a := newTestApp(t)
	srv := startTestSSHServer(t, "secret")

	k, err := a.GenerateKey("laptop", "", true)
	if err != nil {
		t.Fatal(err)
	}
	in := bootstrapInput(srv, "secret")
	in.NewKey = false
	in.KeyID = k.ID
	res, err := a.RunBootstrap(in)
	if err != nil {
		t.Fatal(err)
	}
	if res.KeyID != k.ID || res.KeyName != "laptop" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if keys, _ := a.ListKeys(); len(keys) != 1 {
		t.Fatalf("existing-key bootstrap must not create keys: %+v", keys)
	}
}

// Сервер переустановлен: в known_hosts другой ключ. Bootstrap спрашивает,
// показывая старый отпечаток, и только после согласия заменяет запись.
func TestBootstrapReplacesChangedHostKey(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test server runs POSIX sh")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	srv := startTestSSHServer(t, "secret")

	knownHosts := filepath.Join(home, ".ssh", "known_hosts")
	oldPub, _, _ := ed25519.GenerateKey(rand.Reader)
	oldKey, _ := ssh.NewPublicKey(oldPub)
	stale := knownhosts.Line([]string{knownhosts.Normalize(srv.addr)}, oldKey) + "\n"
	if err := os.WriteFile(knownHosts, []byte(stale), 0600); err != nil {
		t.Fatal(err)
	}

	gen, err := crypto.GenerateEd25519("test", nil)
	if err != nil {
		t.Fatal(err)
	}
	host, portStr, _ := net.SplitHostPort(srv.addr)
	port, _ := strconv.Atoi(portStr)
	run := func(approve bool) (*sshsvc.BootstrapResult, *sshsvc.HostKeyInfo, error) {
		var asked *sshsvc.HostKeyInfo
		res, err := sshsvc.RunBootstrap(context.Background(), sshsvc.BootstrapRequest{
			Hostname: host, Port: port, Username: "root",
			Password:      []byte("secret"),
			PublicKey:     gen.PublicKey,
			PrivateKeyPEM: append([]byte(nil), gen.PrivateKeyPEM...),
			ConfirmHostKey: func(_ context.Context, info sshsvc.HostKeyInfo) (bool, error) {
				asked = &info
				return approve, nil
			},
		})
		return res, asked, err
	}

	// Отказ: ошибка о смене ключа, known_hosts не тронут.
	_, asked, err := run(false)
	if !errors.Is(err, sshsvc.ErrHostKeyMismatch) {
		t.Fatalf("declined replace: err = %v, want host key mismatch", err)
	}
	if asked == nil || !asked.Changed || len(asked.RecordedFingerprints) != 1 || asked.RecordedFingerprints[0] != ssh.FingerprintSHA256(oldKey) {
		t.Fatalf("user must see the recorded fingerprint: %+v", asked)
	}
	if data, _ := os.ReadFile(knownHosts); string(data) != stale {
		t.Fatalf("known_hosts changed without consent:\n%s", data)
	}

	// Согласие: ключ заменён, вход по ключу проверен.
	res, asked, err := run(true)
	if err != nil {
		t.Fatal(err)
	}
	if !res.HostKeyReplaced || asked.Fingerprint != res.HostKeyFingerprint {
		t.Fatalf("unexpected result: %+v (asked %+v)", res, asked)
	}
	data, _ := os.ReadFile(knownHosts)
	if strings.Contains(string(data), strings.Fields(string(ssh.MarshalAuthorizedKey(oldKey)))[1]) {
		t.Fatalf("old host key still trusted:\n%s", data)
	}

	// Повторный запуск: ключ уже доверенный, вопроса нет.
	if res, asked, err = run(true); err != nil || asked != nil || res.HostKeyReplaced {
		t.Fatalf("second run: res=%+v asked=%+v err=%v", res, asked, err)
	}
}

func TestBootstrapPasswordAuthDisabled(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test server runs POSIX sh")
	}
	t.Setenv("HOME", t.TempDir())
	a := newTestApp(t)
	srv := startTestSSHServer(t, "")

	_, err := a.RunBootstrap(bootstrapInput(srv, "secret"))
	if !errors.Is(err, sshsvc.ErrPasswordAuthDisabled) || errors.Is(err, sshsvc.ErrPasswordRejected) {
		t.Fatalf("err = %v, want ErrPasswordAuthDisabled", err)
	}
	if !strings.Contains(err.Error(), "PasswordAuthentication") {
		t.Errorf("hint lacks PasswordAuthentication:\n%s", err)
	}
}
