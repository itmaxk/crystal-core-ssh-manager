package ssh

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

var (
	// ErrHostKeyUnknown — хост ещё не записан в ~/.ssh/known_hosts.
	ErrHostKeyUnknown = errors.New("host key is not in ~/.ssh/known_hosts: connect once via terminal or One-Click Bootstrap to confirm it")
	// ErrHostKeyMismatch — ключ хоста отличается от сохранённого (возможна MITM-атака).
	ErrHostKeyMismatch = errors.New("REMOTE HOST KEY HAS CHANGED (possible MITM attack): if the server was reinstalled, replace the key via One-Click Bootstrap, or fix ~/.ssh/known_hosts manually")
)

var knownHostsMu sync.Mutex

// KnownHostsPath возвращает путь к пользовательскому ~/.ssh/known_hosts,
// общему с системным OpenSSH-клиентом.
func KnownHostsPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, ".ssh", "known_hosts"), nil
}

func loadKnownHosts() (ssh.HostKeyCallback, error) {
	path, err := KnownHostsPath()
	if err != nil {
		return nil, err
	}
	cb, err := knownhosts.New(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return func(string, net.Addr, ssh.PublicKey) error {
				return &knownhosts.KeyError{}
			}, nil
		}
		return nil, fmt.Errorf("read known_hosts: %w", err)
	}
	return cb, nil
}

// checkKnownHost: (true, nil) — ключ совпал; (false, nil) — хост неизвестен;
// ErrHostKeyMismatch — для хоста записан другой ключ того же типа.
func checkKnownHost(hostname string, remote net.Addr, key ssh.PublicKey) (bool, error) {
	known, _, err := hostKeyStatus(hostname, remote, key)
	return known, err
}

// hostKeyStatus — как checkKnownHost, но при ErrHostKeyMismatch также
// возвращает отпечатки ключей, записанных для хоста в known_hosts.
func hostKeyStatus(hostname string, remote net.Addr, key ssh.PublicKey) (known bool, recorded []string, err error) {
	cb, err := loadKnownHosts()
	if err != nil {
		return false, nil, err
	}
	err = cb(hostname, remote, key)
	if err == nil {
		return true, nil, nil
	}
	var keyErr *knownhosts.KeyError
	if errors.As(err, &keyErr) {
		if len(keyErr.Want) == 0 {
			return false, nil, nil
		}
		for _, k := range keyErr.Want {
			recorded = append(recorded, ssh.FingerprintSHA256(k.Key))
		}
		return false, recorded, fmt.Errorf("%w (%s, got %s %s)", ErrHostKeyMismatch, hostname, key.Type(), ssh.FingerprintSHA256(key))
	}
	return false, nil, err
}

// StrictHostKeyCallback проверяет ключ хоста по ~/.ssh/known_hosts и
// отказывает в подключении к неизвестным хостам.
func StrictHostKeyCallback() ssh.HostKeyCallback {
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		ok, err := checkKnownHost(hostname, remote, key)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("%w (%s %s)", ErrHostKeyUnknown, key.Type(), ssh.FingerprintSHA256(key))
		}
		return nil
	}
}

// knownHostKeyAlgorithms возвращает алгоритмы ключей, уже записанных для addr,
// чтобы сервер предъявил именно тот ключ, который есть в known_hosts
// (иначе x/crypto может выбрать другой тип и получить ложный mismatch).
func knownHostKeyAlgorithms(addr string) []string {
	cb, err := loadKnownHosts()
	if err != nil {
		return nil
	}
	probe := probeKey{}
	var keyErr *knownhosts.KeyError
	if err := cb(addr, &net.TCPAddr{}, probe); !errors.As(err, &keyErr) || len(keyErr.Want) == 0 {
		return nil
	}

	keys := make([]ssh.PublicKey, 0, len(keyErr.Want))
	for _, k := range keyErr.Want {
		keys = append(keys, k.Key)
	}
	return hostKeyAlgorithmsFor(keys...)
}

// hostKeyAlgorithmsFor возвращает алгоритмы, которыми сервер может предъявить
// именно эти ключи. Без такого ограничения клиент Go предпочитает ECDSA, и
// сервер с ключами ECDSA и ed25519 предъявит не тот, что записан.
func hostKeyAlgorithmsFor(keys ...ssh.PublicKey) []string {
	seen := map[string]bool{}
	var algos []string
	add := func(a string) {
		if !seen[a] {
			seen[a] = true
			algos = append(algos, a)
		}
	}
	for _, k := range keys {
		switch t := k.Type(); t {
		case ssh.KeyAlgoRSA:
			add(ssh.KeyAlgoRSASHA512)
			add(ssh.KeyAlgoRSASHA256)
			add(ssh.KeyAlgoRSA)
		default:
			add(t)
		}
	}
	return algos
}

// AddKnownHost дописывает подтверждённый пользователем ключ в ~/.ssh/known_hosts,
// чтобы системный ssh и туннели доверяли хосту без повторного вопроса.
func AddKnownHost(hostname string, key ssh.PublicKey) error {
	knownHostsMu.Lock()
	defer knownHostsMu.Unlock()

	path, err := KnownHostsPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("create .ssh dir: %w", err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("open known_hosts: %w", err)
	}
	defer f.Close()

	line := knownhosts.Line([]string{knownhosts.Normalize(hostname)}, key)
	if _, err := fmt.Fprintln(f, line); err != nil {
		return fmt.Errorf("write known_hosts: %w", err)
	}
	return nil
}

// ReplaceKnownHost заменяет ключ хоста, изменившийся после переустановки
// сервера (пользователь подтвердил новый отпечаток): из ~/.ssh/known_hosts
// удаляются записи именно для hostname и адреса remote — обычные и хэшированные,
// как делает `ssh-keygen -R`, — и дописывается новый ключ. Шаблоны с * и ?,
// отрицания и строки @cert-authority / @revoked не трогаются.
func ReplaceKnownHost(hostname string, remote net.Addr, key ssh.PublicKey) error {
	names := []string{knownhosts.Normalize(hostname)}
	if remote != nil {
		if n := knownhosts.Normalize(remote.String()); n != names[0] {
			names = append(names, n)
		}
	}

	knownHostsMu.Lock()
	defer knownHostsMu.Unlock()

	path, err := KnownHostsPath()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read known_hosts: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("create .ssh dir: %w", err)
	}

	var out bytes.Buffer
	for _, line := range strings.SplitAfter(string(data), "\n") {
		if line == "" {
			continue
		}
		out.WriteString(removeKnownHostNames(line, names))
	}
	if out.Len() > 0 && !bytes.HasSuffix(out.Bytes(), []byte("\n")) {
		out.WriteByte('\n')
	}
	out.WriteString(knownhosts.Line([]string{names[0]}, key) + "\n")

	mode := os.FileMode(0600)
	if fi, err := os.Stat(path); err == nil {
		mode = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".known_hosts-*")
	if err != nil {
		return fmt.Errorf("write known_hosts: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(out.Bytes()); err != nil {
		tmp.Close()
		return fmt.Errorf("write known_hosts: %w", err)
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return fmt.Errorf("write known_hosts: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write known_hosts: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("write known_hosts: %w", err)
	}
	return nil
}

// removeKnownHostNames убирает из строки known_hosts имена хоста names.
// Если других имён в строке не осталось, строка удаляется целиком.
func removeKnownHostNames(line string, names []string) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "@") {
		return line
	}
	fields := strings.Fields(trimmed)
	if len(fields) < 3 {
		return line
	}
	patterns := strings.Split(fields[0], ",")
	kept := patterns[:0:0]
	for _, p := range patterns {
		if !knownHostPatternIs(p, names) {
			kept = append(kept, p)
		}
	}
	switch {
	case len(kept) == len(patterns):
		return line
	case len(kept) == 0:
		return ""
	}
	// Сохраняем ключ и комментарий строки как есть.
	rest := strings.TrimLeft(strings.TrimPrefix(strings.TrimLeft(line, " \t"), fields[0]), " \t")
	return strings.Join(kept, ",") + " " + rest
}

func knownHostPatternIs(pattern string, names []string) bool {
	if strings.HasPrefix(pattern, "|1|") {
		parts := strings.Split(pattern[len("|1|"):], "|")
		if len(parts) != 2 {
			return false
		}
		salt, err1 := base64.StdEncoding.DecodeString(parts[0])
		want, err2 := base64.StdEncoding.DecodeString(parts[1])
		if err1 != nil || err2 != nil {
			return false
		}
		for _, n := range names {
			mac := hmac.New(sha1.New, salt)
			mac.Write([]byte(n))
			if hmac.Equal(mac.Sum(nil), want) {
				return true
			}
		}
		return false
	}
	for _, n := range names {
		if pattern == n {
			return true
		}
	}
	return false
}

// probeKey — фиктивный ключ, который никогда не совпадает ни с одной записью.
type probeKey struct{}

func (probeKey) Type() string                        { return "crystal-core-probe" }
func (probeKey) Marshal() []byte                     { return []byte("crystal-core-probe") }
func (probeKey) Verify([]byte, *ssh.Signature) error { return errors.New("probe key") }
