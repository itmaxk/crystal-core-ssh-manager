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
	"time"

	"ssh-launcher/internal/crypto"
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

// VPS Setup уже скопировал ключи root новому пользователю и закрыл root:
// под root сервер не пускает, но у нового пользователя ключ есть.
func TestTransferKeyRootAlreadyClosed(t *testing.T) {
	a, srv, k, h := transferFixture(t, "root")
	installKey(t, addServerUser(t, srv, "cc-fin"), k.PublicKey)
	installKey(t, srv.homeFor("root"), "") // root больше не пускают по ключу

	out, err := a.TransferKeyToUser(TransferKeyInput{HostID: h.ID, TargetUser: "cc-fin", SwitchHost: true})
	if err != nil {
		t.Fatal(err)
	}
	if !out.SourceRejected || !out.KeyAlreadyPresent || out.Host.Username != "cc-fin" {
		t.Fatalf("unexpected result: %+v", out)
	}
}

// Ни root, ни новый пользователь по ключу не входят — понятная подсказка.
func TestTransferKeyNobodyAccepts(t *testing.T) {
	a, srv, _, h := transferFixture(t, "root")
	addServerUser(t, srv, "cc-fin")
	installKey(t, srv.homeFor("root"), "")

	_, err := a.TransferKeyToUser(TransferKeyInput{HostID: h.ID, TargetUser: "cc-fin"})
	if err == nil || !strings.Contains(err.Error(), "One-Click Bootstrap") || !strings.Contains(err.Error(), "PermitRootLogin") {
		t.Fatalf("err = %v, want a hint about closed root login and Bootstrap", err)
	}
}

// Второй туннель приложения на тот же локальный порт не запускается,
// а называет туннель, который этот порт уже держит.
func TestStartTunnelPortUsedByOwnTunnel(t *testing.T) {
	a, _, _, h := transferFixture(t, "root")
	h.CountryCode, h.CountryLocked = "NL", true // без запроса геолокации из теста
	if _, err := a.SaveHost(*h); err != nil {
		t.Fatal(err)
	}
	first, err := a.SaveTunnel(db.Tunnel{HostID: h.ID, Name: "RDP", Direction: "L", LocalAddr: "13389", RemoteAddr: "127.0.0.1:3389"})
	if err != nil {
		t.Fatal(err)
	}
	// Дубль из старой версии: SaveTunnel его уже не пропустит, кладём в базу напрямую.
	second := &db.Tunnel{HostID: h.ID, Name: "RDP копия", Direction: "L", LocalAddr: "127.0.0.1:13389", RemoteAddr: "127.0.0.1:3390"}
	if err := a.store.Tunnels.Upsert(a.ctx, second); err != nil {
		t.Fatal(err)
	}
	if err := a.StartTunnel(first.ID, h.ID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.tunnels.StopAll)
	err = a.StartTunnel(second.ID, h.ID)
	if err == nil || !strings.Contains(err.Error(), "«RDP»") || !strings.Contains(err.Error(), "13389") {
		t.Fatalf("err = %v, want a message naming tunnel «RDP» and port 13389", err)
	}
}

// Одинаковые локальные порты: сохранить дубль нельзя (с подсказкой
// свободного), шаблон RDP получает следующий свободный, а дубль из старой
// версии переносится на свободный порт с сохранением адреса прослушивания.
func TestTunnelLocalPortsAreUnique(t *testing.T) {
	a, _, _, h := transferFixture(t, "root")
	if _, err := a.SaveTunnel(db.Tunnel{HostID: h.ID, Name: "Main RDP", Direction: "L", LocalAddr: "13389", RemoteAddr: "localhost:3389"}); err != nil {
		t.Fatal(err)
	}

	_, err := a.SaveTunnel(db.Tunnel{HostID: h.ID, Name: "RDP 2", Direction: "L", LocalAddr: "127.0.0.1:13389", RemoteAddr: "localhost:3389"})
	if err == nil || !strings.Contains(err.Error(), "«Main RDP»") || !strings.Contains(err.Error(), "13390") {
		t.Fatalf("duplicate save: err = %v, want a refusal naming «Main RDP» and suggesting 13390", err)
	}

	if p, err := a.SuggestTunnelLocalPort("localhost:3389", ""); err != nil || p != 13390 {
		t.Fatalf("suggest for RDP = %d, %v; want 13390", p, err)
	}
	// R-туннель не слушает свой local_addr и порт не занимает.
	if _, err := a.SaveTunnel(db.Tunnel{HostID: h.ID, Name: "back", Direction: "R", LocalAddr: "13390", RemoteAddr: "8080"}); err != nil {
		t.Fatal(err)
	}

	dup := &db.Tunnel{HostID: h.ID, Name: "Old RDP", Direction: "L", LocalAddr: "0.0.0.0:13389", RemoteAddr: "localhost:3389"}
	if err := a.store.Tunnels.Upsert(a.ctx, dup); err != nil {
		t.Fatal(err)
	}
	// Дубль можно сохранить без смены порта (например, поменяв имя).
	dup.Name = "Old RDP renamed"
	if _, err := a.SaveTunnel(*dup); err != nil {
		t.Fatalf("saving an old duplicate without changing its port: %v", err)
	}
	moved, err := a.ReassignTunnelLocalPort(dup.ID)
	if err != nil {
		t.Fatal(err)
	}
	if moved.LocalAddr != "0.0.0.0:13390" {
		t.Fatalf("reassigned local addr = %q, want 0.0.0.0:13390", moved.LocalAddr)
	}
}

// Две карточки одного сервера под root, туннель на второй. Root закрыт,
// ключ у cc-fin есть. Туннель останавливается с подсказкой; перенос на
// первой карточке переключает и вторую, и её туннель поднимается под cc-fin.
// Карточку того же сервера под другим пользователем перенос не трогает.
func TestTransferKeySwitchesSiblingCards(t *testing.T) {
	a, srv, k, h := transferFixture(t, "root")
	installKey(t, addServerUser(t, srv, "cc-fin"), k.PublicKey)
	installKey(t, srv.homeFor("root"), "")

	h.CountryCode, h.CountryLocked = "NL", true // без запроса геолокации из теста
	if _, err := a.SaveHost(*h); err != nil {
		t.Fatal(err)
	}
	sib := *h
	sib.ID, sib.Name = "", "vps (Bootstrap)"
	sibling, err := a.SaveHost(sib)
	if err != nil {
		t.Fatal(err)
	}
	other := *h
	other.ID, other.Name, other.Username = "", "vps admin", "admin"
	otherHost, err := a.SaveHost(other)
	if err != nil {
		t.Fatal(err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	localPort := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	ln.Close()
	tun, err := a.SaveTunnel(db.Tunnel{HostID: sibling.ID, Name: "RDP", Direction: "L", LocalAddr: localPort, RemoteAddr: "127.0.0.1:3389"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.tunnels.StopAll)
	if err := a.StartTunnel(tun.ID, sibling.ID); err != nil {
		t.Fatal(err)
	}
	waitTunnel := func(want sshsvc.TunnelState) sshsvc.TunnelStatus {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			for _, st := range a.tunnels.Statuses() {
				if st.TunnelID == tun.ID && st.State == want {
					return st
				}
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("tunnel did not reach %s: %+v", want, a.tunnels.Statuses())
		return sshsvc.TunnelStatus{}
	}
	if st := waitTunnel(sshsvc.StateError); !strings.Contains(st.LastError, "PermitRootLogin") {
		t.Fatalf("root rejection must be explained: %q", st.LastError)
	}

	out, err := a.TransferKeyToUser(TransferKeyInput{HostID: h.ID, TargetUser: "cc-fin", SwitchHost: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.AlsoSwitched) != 1 || out.AlsoSwitched[0] != "vps (Bootstrap)" {
		t.Fatalf("also switched = %v, want [vps (Bootstrap)]", out.AlsoSwitched)
	}
	if got, _ := a.store.Hosts.GetByID(a.ctx, sibling.ID); got.Username != "cc-fin" {
		t.Fatalf("sibling card user = %q, want cc-fin", got.Username)
	}
	if got, _ := a.store.Hosts.GetByID(a.ctx, otherHost.ID); got.Username != "admin" {
		t.Fatalf("card of another user changed to %q", got.Username)
	}
	waitTunnel(sshsvc.StateActive)
}

// Второй компьютер: вход по паролю выключен, его ключ добавляют с первого
// компьютера по уже работающему ключу карточки. После этого второй ключ входит.
func TestAuthorizeOtherKey(t *testing.T) {
	a, srv, k, h := transferFixture(t, "cc-fin")
	other, err := crypto.GenerateEd25519("laptop", nil)
	if err != nil {
		t.Fatal(err)
	}

	out, err := a.AuthorizeOtherKey(h.ID, "  "+other.PublicKey+"\r\n")
	if err != nil {
		t.Fatal(err)
	}
	if out.AlreadyPresent || out.Username != "cc-fin" {
		t.Fatalf("unexpected result: %+v", out)
	}
	raw, err := os.ReadFile(filepath.Join(srv.homeFor("cc-fin"), ".ssh", "authorized_keys"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), k.PublicKey) || !strings.Contains(string(raw), strings.Fields(other.PublicKey)[1]) {
		t.Fatalf("authorized_keys must keep the old key and get the new one:\n%s", raw)
	}

	// Второй компьютер входит своим ключом.
	signer, err := sshsvc.ParseSigner(other.PrivateKeyPEM, nil)
	if err != nil {
		t.Fatal(err)
	}
	host, portStr, _ := net.SplitHostPort(srv.addr)
	port, _ := strconv.Atoi(portStr)
	c, err := sshsvc.DialClient(a.ctx, sshsvc.DialRequest{Hostname: host, Port: port, Username: "cc-fin", Signer: signer})
	if err != nil {
		t.Fatalf("second computer must log in with its key: %v", err)
	}
	c.Close()

	if out, err := a.AuthorizeOtherKey(h.ID, other.PublicKey); err != nil || !out.AlreadyPresent {
		t.Fatalf("repeat must report already present: %+v, %v", out, err)
	}
}

func TestAuthorizeOtherKeyRejectsBadInput(t *testing.T) {
	a, _, k, h := transferFixture(t, "cc-fin")
	other, err := crypto.GenerateEd25519("laptop", nil)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct{ in, want string }{
		"private key": {string(other.PrivateKeyPEM), "закрытый ключ"},
		"options":     {`command="sh" ` + other.PublicKey, "без опций"},
		"two keys":    {other.PublicKey + "\n" + k.PublicKey, "один ключ"},
		"garbage":     {"hello", "не открытый SSH-ключ"},
		"own key":     {k.PublicKey, "этого же компьютера"},
		"empty":       {"  ", "вставьте строку"},
	}
	for name, c := range cases {
		if _, err := a.AuthorizeOtherKey(h.ID, c.in); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", name, err, c.want)
		}
	}
}
