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
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
	"ssh-launcher/internal/crypto"
	sshsvc "ssh-launcher/internal/ssh"
)

// testSSHServer — минимальный SSH-сервер: вход по паролю или по ключам из
// authorized_keys в домашней папке пользователя, exec-запросы выполняются
// локальным sh с HOME этой папки. home — папка root; другие пользователи
// существуют, если есть папка users/<имя>. su, sudo и id подменены
// скриптами из fakeBin (см. writeFakeAdminTools).
type testSSHServer struct {
	addr  string
	home  string
	users string
	bin   string
	// sudoPassword: пустой — sudo без пароля; "-" — sudo запрещён.
	sudoPassword string
	// Счётчики проверок, которые сервер видит как попытки входа.
	passwordChecks, kiChecks, conns atomic.Int32
}

func (s *testSSHServer) homeFor(user string) string {
	if user == "root" {
		return s.home
	}
	return filepath.Join(s.users, user)
}

func startTestSSHServer(t *testing.T, password string) *testSSHServer {
	t.Helper()
	return startTestSSHServerOpts(t, password, kiOff)
}

// Как сервер принимает пароль через keyboard-interactive (sshd с PAM).
type kiMode int

const (
	kiOff  kiMode = iota
	kiAlso        // и password, и keyboard-interactive
	kiOnly        // только keyboard-interactive, password выключен
)

func startTestSSHServerOpts(t *testing.T, password string, ki kiMode) *testSSHServer {
	t.Helper()
	srv := &testSSHServer{home: t.TempDir(), users: t.TempDir(), bin: writeFakeAdminTools(t)}

	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{
		PublicKeyCallback: func(meta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			data, _ := os.ReadFile(filepath.Join(srv.homeFor(meta.User()), ".ssh", "authorized_keys"))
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
	if password != "" && ki != kiOnly {
		cfg.PasswordCallback = func(_ ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
			srv.passwordChecks.Add(1)
			if string(p) == password {
				return nil, nil
			}
			return nil, errors.New("wrong password")
		}
	}
	if ki != kiOff {
		cfg.KeyboardInteractiveCallback = func(_ ssh.ConnMetadata, challenge ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			answers, err := challenge("", "", []string{"Password: "}, []bool{false})
			if err != nil {
				return nil, err
			}
			srv.kiChecks.Add(1)
			if len(answers) == 1 && answers[0] == password {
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
			srv.conns.Add(1)
			go srv.serve(conn, cfg)
		}
	}()
	return srv
}

func (s *testSSHServer) serve(conn net.Conn, cfg *ssh.ServerConfig) {
	defer conn.Close()
	sconn, chans, reqs, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		return
	}
	user := sconn.User()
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
		go s.session(user, ch, chReqs)
	}
}

func (s *testSSHServer) session(user string, ch ssh.Channel, reqs <-chan *ssh.Request) {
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
		cmd.Env = append(os.Environ(),
			"HOME="+s.homeFor(user),
			"PATH="+s.bin+string(os.PathListSeparator)+os.Getenv("PATH"),
			"FAKE_USERS="+s.users,
			"FAKE_SUDO_PASSWORD="+s.sudoPassword,
		)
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

// writeFakeAdminTools пишет su, sudo и id, которые ведут себя как настоящие
// в том объёме, что нужен переносу ключа, но без смены пользователя ОС.
func writeFakeAdminTools(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	tools := map[string]string{
		// su -s /bin/sh USER -c CMD
		"su": `#!/bin/sh
[ "$1" = "-s" ] && shift 2
u="$1"; shift
[ "$1" = "-c" ] || exit 2
HOME="$FAKE_USERS/$u" exec /bin/sh -c "$2"
`,
		// id -u USER
		"id": `#!/bin/sh
[ -d "$FAKE_USERS/$2" ] && { echo 1000; exit 0; }
echo "id: '$2': no such user" >&2; exit 1
`,
		// sudo -n CMD... | sudo -S -p '' CMD...
		"sudo": `#!/bin/sh
if [ "$FAKE_SUDO_PASSWORD" = "-" ]; then echo "user is not in the sudoers file." >&2; exit 1; fi
case "$1" in
-n) shift
	if [ -n "$FAKE_SUDO_PASSWORD" ]; then echo "sudo: a password is required" >&2; exit 1; fi ;;
-S) shift 3
	if [ -n "$FAKE_SUDO_PASSWORD" ]; then
		IFS= read -r pw
		if [ "$pw" != "$FAKE_SUDO_PASSWORD" ]; then echo "sudo: 1 incorrect password attempt" >&2; exit 1; fi
	fi ;;
esac
exec "$@"
`,
	}
	for name, body := range tools {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// Неверный пароль — одна неудача в логе сервера, а не две (password и
// keyboard-interactive): fail2ban не банит вдвое быстрее.
func TestBootstrapOneAttemptPerPassword(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test server runs POSIX sh")
	}
	t.Setenv("HOME", t.TempDir())
	a := newTestApp(t)
	srv := startTestSSHServerOpts(t, "secret", kiAlso)

	_, err := a.RunBootstrap(bootstrapInput(srv, "wrong"))
	if !errors.Is(err, sshsvc.ErrPasswordRejected) {
		t.Fatalf("err = %v, want ErrPasswordRejected", err)
	}
	if !strings.Contains(err.Error(), "fail2ban") {
		t.Errorf("hint must warn about fail2ban:\n%s", err)
	}
	if p, ki := srv.passwordChecks.Load(), srv.kiChecks.Load(); p != 1 || ki != 0 {
		t.Fatalf("server saw %d password and %d keyboard-interactive checks, want 1 and 0", p, ki)
	}

	// Верный пароль по-прежнему проходит.
	if _, err := a.RunBootstrap(bootstrapInput(srv, "secret")); err != nil {
		t.Fatal(err)
	}
}

// Сервер принимает пароль только через keyboard-interactive (PAM):
// Bootstrap отвечает им.
func TestBootstrapKeyboardInteractiveOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test server runs POSIX sh")
	}
	t.Setenv("HOME", t.TempDir())
	a := newTestApp(t)
	srv := startTestSSHServerOpts(t, "secret", kiOnly)

	if _, err := a.RunBootstrap(bootstrapInput(srv, "wrong")); !errors.Is(err, sshsvc.ErrPasswordRejected) {
		t.Fatalf("wrong KI password: err = %v, want ErrPasswordRejected", err)
	}
	if ki := srv.kiChecks.Load(); ki != 1 {
		t.Fatalf("keyboard-interactive checks = %d, want 1", ki)
	}
	if _, err := a.RunBootstrap(bootstrapInput(srv, "secret")); err != nil {
		t.Fatalf("right KI password: %v", err)
	}
}

// Туннель, которому сервер отказал в ключе, не переподключается каждые
// несколько секунд, а останавливается с объяснением; Start запускает снова.
func TestTunnelStopsWhenKeyRejected(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test server runs POSIX sh")
	}
	t.Setenv("HOME", t.TempDir())
	srv := startTestSSHServer(t, "secret") // ключа в authorized_keys нет

	gen, err := crypto.GenerateEd25519("t", nil)
	if err != nil {
		t.Fatal(err)
	}
	statuses := make(chan sshsvc.TunnelStatus, 64)
	m := sshsvc.NewTunnelManager(func(st sshsvc.TunnelStatus) { statuses <- st })
	t.Cleanup(m.StopAll)
	host, portStr, _ := net.SplitHostPort(srv.addr)
	port, _ := strconv.Atoi(portStr)
	cfg := func() sshsvc.TunnelConfig {
		return sshsvc.TunnelConfig{
			ID: "t1", Direction: sshsvc.DirectionLocal, LocalAddr: "127.0.0.1:0", RemoteAddr: "127.0.0.1:1",
			Hostname: host, Port: port, Username: "root",
			PrivateKeyPEM: append([]byte(nil), gen.PrivateKeyPEM...),
		}
	}
	waitError := func() sshsvc.TunnelStatus {
		t.Helper()
		timeout := time.After(10 * time.Second)
		for {
			select {
			case st := <-statuses:
				if st.State == sshsvc.StateError {
					return st
				}
				if st.State == sshsvc.StateReconnecting {
					t.Fatalf("tunnel retries a rejected key: %+v", st)
				}
			case <-timeout:
				t.Fatal("timeout waiting for tunnel error")
			}
		}
	}

	if err := m.Start(cfg()); err != nil {
		t.Fatal(err)
	}
	st := waitError()
	if !strings.Contains(st.LastError, "fail2ban") {
		t.Errorf("error must explain why retries stopped: %q", st.LastError)
	}
	if !strings.Contains(st.LastError, "для «root» на ") || !strings.Contains(st.LastError, "PermitRootLogin") || !strings.Contains(st.LastError, "Перенести ключ") {
		t.Errorf("rejected root login must name the user and suggest transferring the key: %q", st.LastError)
	}
	time.Sleep(2500 * time.Millisecond) // больше первого backoff (2 с)
	if n := srv.conns.Load(); n != 1 {
		t.Fatalf("server saw %d connections, want 1", n)
	}
	if !m.IsRunning("t1") {
		t.Fatal("parked tunnel must stay listed so host changes restart it")
	}

	// Ручной запуск после исправления — снова одна попытка.
	if err := m.Start(cfg()); err != nil {
		t.Fatalf("restart of a parked tunnel: %v", err)
	}
	waitError()
	if n := srv.conns.Load(); n != 2 {
		t.Fatalf("server saw %d connections after restart, want 2", n)
	}
}

// Локальный порт занят чужой программой: туннель не подключается к серверу,
// объясняет причину и запускается сам, когда порт освободится.
func TestTunnelWaitsForBusyLocalPort(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test server runs POSIX sh")
	}
	t.Setenv("HOME", t.TempDir())
	srv := startTestSSHServer(t, "secret")
	gen, err := crypto.GenerateEd25519("t", nil)
	if err != nil {
		t.Fatal(err)
	}
	installKey(t, srv.home, gen.PublicKey)

	holder, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	busyPort := strconv.Itoa(holder.Addr().(*net.TCPAddr).Port)

	statuses := make(chan sshsvc.TunnelStatus, 256)
	m := sshsvc.NewTunnelManager(func(st sshsvc.TunnelStatus) { statuses <- st })
	t.Cleanup(m.StopAll)
	host, portStr, _ := net.SplitHostPort(srv.addr)
	port, _ := strconv.Atoi(portStr)
	if err := m.Start(sshsvc.TunnelConfig{
		ID: "t1", Direction: sshsvc.DirectionLocal, LocalAddr: busyPort, RemoteAddr: "127.0.0.1:1",
		Hostname: host, Port: port, Username: "root",
		PrivateKeyPEM: append([]byte(nil), gen.PrivateKeyPEM...),
	}); err != nil {
		t.Fatal(err)
	}

	waitState := func(want sshsvc.TunnelState, check func(sshsvc.TunnelStatus)) {
		t.Helper()
		timeout := time.After(15 * time.Second)
		for {
			select {
			case st := <-statuses:
				if st.State == want {
					if check != nil {
						check(st)
					}
					return
				}
			case <-timeout:
				t.Fatalf("timeout waiting for %s", want)
			}
		}
	}
	waitState(sshsvc.StateReconnecting, func(st sshsvc.TunnelStatus) {
		if !strings.Contains(st.LastError, "Локальный порт "+busyPort+" занят") || !strings.Contains(st.LastError, "netstat -ano") {
			t.Errorf("busy port must be explained: %q", st.LastError)
		}
	})
	if n := srv.conns.Load(); n != 0 {
		t.Fatalf("tunnel connected to the server %d times while the local port was busy", n)
	}

	holder.Close()
	waitState(sshsvc.StateActive, nil)
}
