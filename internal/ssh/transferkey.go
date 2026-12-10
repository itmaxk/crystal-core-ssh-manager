package ssh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"ssh-launcher/internal/crypto"
)

// TransferKeyRequest — установить ключ, по которому уже входит Username,
// другому пользователю TargetUser того же сервера (например, перед тем как
// закрыть вход под root).
type TransferKeyRequest struct {
	Hostname      string
	Port          int
	Username      string // кто входит сейчас: root или пользователь с sudo
	TargetUser    string
	PublicKey     string // строка authorized_keys этого ключа
	PrivateKeyPEM []byte
	Passphrase    []byte
	// SudoPassword — пароль sudo для Username; пустой — sudo без пароля.
	// Для root не нужен.
	SudoPassword []byte
	Timeout      time.Duration
}

type TransferKeyResult struct {
	KeyAlreadyPresent bool `json:"key_already_present"`
	// SourceRejected: под Username сервер по ключу уже не пускает (например,
	// VPS Setup закрыл вход root), но у TargetUser этот ключ есть и вход
	// работает — переносить нечего.
	SourceRejected bool `json:"source_rejected"`
}

var (
	ErrTargetUserNotFound = errors.New("такого пользователя на сервере нет")
	ErrSudoPasswordNeeded = errors.New("для sudo нужен пароль")
	ErrSudoDenied         = errors.New("sudo недоступен")
)

// TransferKey входит по ключу под Username, от root (напрямую или через
// sudo) дописывает ключ в ~/.ssh/authorized_keys пользователя TargetUser и
// проверяет вход под TargetUser по этому ключу. Файлы пишутся от имени
// TargetUser (su), поэтому ссылки в его домашней папке не дают root'у
// записать или сменить владельца чужих файлов.
func TransferKey(ctx context.Context, req TransferKeyRequest) (*TransferKeyResult, error) {
	defer crypto.ZeroBytes(req.SudoPassword)

	for _, u := range []string{req.Username, req.TargetUser} {
		if err := ValidateUsername(u); err != nil {
			return nil, err
		}
	}
	if err := ValidateHostname(req.Hostname); err != nil {
		return nil, err
	}
	if err := ValidatePort(req.Port); err != nil {
		return nil, err
	}
	if req.TargetUser == req.Username {
		return nil, fmt.Errorf("ключ уже установлен пользователю «%s»", req.Username)
	}
	signer, err := parseSigner(req.PrivateKeyPEM, req.Passphrase)
	if err != nil {
		return nil, fmt.Errorf("parse private key: %w", err)
	}
	pubKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(req.PublicKey))
	if err != nil {
		return nil, fmt.Errorf("parse public key: %w", err)
	}
	if !bytes.Equal(pubKey.Marshal(), signer.PublicKey().Marshal()) {
		return nil, errors.New("public key does not match private key")
	}

	timeout := req.Timeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	addr := net.JoinHostPort(req.Hostname, strconv.Itoa(req.Port))
	cfgFor := func(user string) *ssh.ClientConfig {
		return &ssh.ClientConfig{
			User:              user,
			Auth:              []ssh.AuthMethod{ssh.PublicKeys(signer)},
			HostKeyCallback:   StrictHostKeyCallback(),
			HostKeyAlgorithms: knownHostKeyAlgorithms(addr),
			Timeout:           timeout,
		}
	}

	client, err := dialSSHContext(ctx, addr, cfgFor(req.Username), timeout)
	if err != nil {
		if !strings.Contains(err.Error(), "unable to authenticate") {
			return nil, fmt.Errorf("вход под «%s» по ключу: %w", req.Username, err)
		}
		// Сервер не пускает текущего пользователя. Частый случай — VPS
		// Setup уже скопировал ключи root новому пользователю и закрыл
		// root: тогда ключ у TargetUser есть, и переносить нечего.
		if verifyErr := verifyKeyLogin(ctx, addr, cfgFor(req.TargetUser), timeout); verifyErr == nil {
			return &TransferKeyResult{KeyAlreadyPresent: true, SourceRejected: true}, nil
		}
		return nil, fmt.Errorf("сервер не пускает «%s» по этому ключу — вход под %s, вероятно, закрыт (PermitRootLogin no после VPS Setup) или ключа у него нет; "+
			"у «%s» этого ключа тоже нет. Установите ключ пользователю «%s» через One-Click Bootstrap (если вход по паролю включён) "+
			"или допишите строку .pub из раздела «Ключи» в /home/%s/.ssh/authorized_keys в веб-консоли хостера (%v)",
			req.Username, req.Username, req.TargetUser, req.TargetUser, req.TargetUser, err)
	}
	defer client.Close()

	cmd, stdin := transferKeyCommand(req.Username, req.TargetUser, pubKey, req.PublicKey, req.SudoPassword)
	sess, err := client.NewSession()
	if err != nil {
		return nil, err
	}
	var stdout, stderr bytes.Buffer
	sess.Stdin = strings.NewReader(stdin)
	sess.Stdout = &stdout
	sess.Stderr = &stderr
	runErr := sess.Run(cmd)
	sess.Close()
	if runErr != nil {
		return nil, explainTransferError(runErr, stdout.String(), stderr.String(), req)
	}
	_ = client.Close()

	if err := verifyKeyLogin(ctx, addr, cfgFor(req.TargetUser), timeout); err != nil {
		return nil, fmt.Errorf("ключ записан, но вход под «%s» по нему не проходит (проверьте AllowUsers/AllowGroups в sshd_config): %w", req.TargetUser, err)
	}
	return &TransferKeyResult{KeyAlreadyPresent: strings.Contains(stdout.String(), "EXISTS")}, nil
}

// verifyKeyLogin входит по ключу и выполняет true.
func verifyKeyLogin(ctx context.Context, addr string, cfg *ssh.ClientConfig, timeout time.Duration) error {
	c, err := dialSSHContext(ctx, addr, cfg, timeout)
	if err != nil {
		return err
	}
	defer c.Close()
	return runSimpleCommand(c, "true")
}

// transferKeyCommand собирает команду и stdin. Ключ встроен в команду
// (тело ключа — только [A-Za-z0-9+/=], комментарий экранирован), а stdin
// отдан sudo под пароль.
func transferKeyCommand(user, target string, pubKey ssh.PublicKey, authorizedLine string, sudoPassword []byte) (cmd, stdin string) {
	line := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(authorizedLine, "\r", ""), "\n", ""))
	body := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pubKey)))

	// От имени target: тот же идемпотентный скрипт, что ставит ключ в Bootstrap.
	asTarget := "printf '%s\\n' " + shellQuote(line) + " | sh -c " + shellQuote(deployScript) + " sh " + shellQuote(body)
	asRoot := "id -u " + shellQuote(target) + " >/dev/null 2>&1 || { echo NOUSER; exit 3; }; " +
		"exec su -s /bin/sh " + shellQuote(target) + " -c " + shellQuote(asTarget)

	switch {
	case user == "root":
		return "sh -c " + shellQuote(asRoot), ""
	case len(sudoPassword) > 0:
		return "sudo -S -p '' sh -c " + shellQuote(asRoot), string(sudoPassword) + "\n"
	default:
		return "sudo -n sh -c " + shellQuote(asRoot), ""
	}
}

func explainTransferError(runErr error, stdout, stderr string, req TransferKeyRequest) error {
	out := stdout + "\n" + stderr
	detail := strings.TrimSpace(stderr)
	if detail == "" {
		detail = runErr.Error()
	}
	switch {
	case strings.Contains(stdout, "NOUSER"):
		return fmt.Errorf("%w: «%s». Сначала создайте его (adduser %s) и повторите", ErrTargetUserNotFound, req.TargetUser, req.TargetUser)
	case strings.Contains(out, "password is required"), strings.Contains(out, "a terminal is required"):
		return fmt.Errorf("%w: введите пароль пользователя «%s» для sudo", ErrSudoPasswordNeeded, req.Username)
	case strings.Contains(out, "incorrect password"), strings.Contains(out, "Sorry, try again"):
		return fmt.Errorf("%w: неверный пароль sudo для «%s»", ErrSudoDenied, req.Username)
	case strings.Contains(out, "not in the sudoers"), strings.Contains(out, "not allowed to execute"),
		strings.Contains(out, "command not found") && strings.Contains(out, "sudo"):
		return fmt.Errorf("%w: у «%s» нет прав sudo. Подключите сервер под root или пользователем с sudo", ErrSudoDenied, req.Username)
	}
	return fmt.Errorf("не удалось записать ключ пользователю «%s»: %s", req.TargetUser, detail)
}
