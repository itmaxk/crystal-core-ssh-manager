package app

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"ssh-launcher/internal/db"
	sshsvc "ssh-launcher/internal/ssh"
)

// transferFixture: сервер, ключ из Key Vault, установленный пользователю
// login, и сервер в списке, который входит под login.
func transferFixture(t *testing.T, login string) (*App, *testSSHServer, *db.SSHKey, *db.Host) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("test server runs POSIX sh")
	}
	t.Setenv("HOME", t.TempDir())
	a := newTestApp(t)
	srv := startTestSSHServer(t, "secret")

	k, err := a.GenerateKey("root@server", "", true)
	if err != nil {
		t.Fatal(err)
	}
	installKey(t, srv.homeFor(login), k.PublicKey)

	host, portStr, _ := net.SplitHostPort(srv.addr)
	port, _ := strconv.Atoi(portStr)
	h, err := a.SaveHost(db.Host{Name: "vps", Hostname: host, Port: port, Username: login, KeyID: &k.ID, EnvTag: "dev"})
	if err != nil {
		t.Fatal(err)
	}
	return a, srv, k, h
}

func installKey(t *testing.T, home, line string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".ssh", "authorized_keys"), []byte(line+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
}

// Пользователь существует, если у тестового сервера есть его папка.
func addServerUser(t *testing.T, srv *testSSHServer, name string) string {
	t.Helper()
	home := srv.homeFor(name)
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestTransferKeyFromRoot(t *testing.T) {
	a, srv, k, h := transferFixture(t, "root")
	deployHome := addServerUser(t, srv, "deploy")

	out, err := a.TransferKeyToUser(TransferKeyInput{HostID: h.ID, TargetUser: "deploy"})
	if err != nil {
		t.Fatal(err)
	}
	if out.KeyAlreadyPresent || out.Host.Username != "root" {
		t.Fatalf("unexpected result without switch: %+v", out)
	}
	data, err := os.ReadFile(filepath.Join(deployHome, ".ssh", "authorized_keys"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != k.PublicKey+"\n" {
		t.Fatalf("deploy authorized_keys = %q, want the key line", data)
	}

	// Повтор: строка не дублируется; заодно переключаем сервер.
	out, err = a.TransferKeyToUser(TransferKeyInput{HostID: h.ID, TargetUser: "deploy", SwitchHost: true})
	if err != nil {
		t.Fatal(err)
	}
	if !out.KeyAlreadyPresent || out.Host.Username != "deploy" {
		t.Fatalf("unexpected result with switch: %+v", out)
	}
	if data, _ := os.ReadFile(filepath.Join(deployHome, ".ssh", "authorized_keys")); strings.Count(string(data), "ssh-ed25519") != 1 {
		t.Fatalf("key duplicated:\n%s", data)
	}
	hosts, _ := a.ListHosts()
	if len(hosts) != 1 || hosts[0].Username != "deploy" {
		t.Fatalf("host must now log in as deploy: %+v", hosts)
	}
}

func TestTransferKeyUnknownUser(t *testing.T) {
	a, _, _, h := transferFixture(t, "root")
	_, err := a.TransferKeyToUser(TransferKeyInput{HostID: h.ID, TargetUser: "nobody2", SwitchHost: true})
	if !errors.Is(err, sshsvc.ErrTargetUserNotFound) {
		t.Fatalf("err = %v, want ErrTargetUserNotFound", err)
	}
	if hosts, _ := a.ListHosts(); hosts[0].Username != "root" {
		t.Fatal("host must not switch after a failure")
	}
}

func TestTransferKeyViaSudo(t *testing.T) {
	a, srv, _, h := transferFixture(t, "admin")
	addServerUser(t, srv, "deploy")
	srv.sudoPassword = "s3cret"

	in := TransferKeyInput{HostID: h.ID, TargetUser: "deploy"}
	if _, err := a.TransferKeyToUser(in); !errors.Is(err, sshsvc.ErrSudoPasswordNeeded) {
		t.Fatalf("no sudo password: err = %v, want ErrSudoPasswordNeeded", err)
	}
	in.SudoPassword = "wrong"
	if _, err := a.TransferKeyToUser(in); !errors.Is(err, sshsvc.ErrSudoDenied) {
		t.Fatalf("wrong sudo password: err = %v, want ErrSudoDenied", err)
	}
	in.SudoPassword = "s3cret"
	if _, err := a.TransferKeyToUser(in); err != nil {
		t.Fatalf("right sudo password: %v", err)
	}

	srv.sudoPassword = "-"
	in.TargetUser = "other"
	addServerUser(t, srv, "other")
	if _, err := a.TransferKeyToUser(in); !errors.Is(err, sshsvc.ErrSudoDenied) {
		t.Fatalf("no sudo rights: err = %v, want ErrSudoDenied", err)
	}
}

func TestTransferKeySameUser(t *testing.T) {
	a, _, _, h := transferFixture(t, "root")
	if _, err := a.TransferKeyToUser(TransferKeyInput{HostID: h.ID, TargetUser: "root"}); err == nil {
		t.Fatal("transfer to the same user must fail")
	}
}
