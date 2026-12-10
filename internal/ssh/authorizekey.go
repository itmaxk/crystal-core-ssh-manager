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
	"unicode"

	"golang.org/x/crypto/ssh"
)

// AuthorizeKeyRequest — добавить чужой публичный ключ (например, ключ
// другого компьютера) пользователю Username, под которым у этого компьютера
// уже есть вход по ключу. Нужен, когда вход по паролю выключен и
// One-Click Bootstrap на новом компьютере невозможен.
type AuthorizeKeyRequest struct {
	Hostname      string
	Port          int
	Username      string
	PrivateKeyPEM []byte // ключ, по которому входит этот компьютер
	Passphrase    []byte
	NewPublicKey  string // строка .pub, вставленная пользователем
	Timeout       time.Duration
}

// NormalizePublicKeyLine проверяет вставленную строку .pub и приводит её к
// виду «тип тело [комментарий]»: одна строка, без опций authorized_keys
// (command=, from= и т. п.), комментарий — только печатные символы.
func NormalizePublicKeyLine(line string) (string, ssh.PublicKey, error) {
	text := strings.TrimSpace(strings.ReplaceAll(line, "\r", ""))
	if text == "" {
		return "", nil, errors.New("вставьте строку открытого ключа (.pub)")
	}
	if strings.Contains(text, "PRIVATE KEY") {
		return "", nil, errors.New("это закрытый ключ — его нельзя передавать. Нужна строка .pub: на втором компьютере в разделе «Ключи» нажмите «.pub»")
	}
	if strings.Contains(text, "\n") {
		return "", nil, errors.New("вставьте один ключ — одну строку .pub")
	}
	pub, comment, options, rest, err := ssh.ParseAuthorizedKey([]byte(text))
	if err != nil {
		return "", nil, errors.New("это не открытый SSH-ключ: строка .pub начинается с ssh-ed25519, ssh-rsa или ecdsa-sha2-…")
	}
	if len(options) > 0 {
		return "", nil, errors.New("вставьте ключ без опций authorized_keys (command=, from= и т. п.)")
	}
	if len(bytes.TrimSpace(rest)) > 0 {
		return "", nil, errors.New("вставьте один ключ — одну строку .pub")
	}
	normalized := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub)))
	comment = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) && r != '\'' && r != '"' && r != '\\' {
			return r
		}
		return -1
	}, strings.TrimSpace(comment))
	if comment != "" {
		normalized += " " + comment
	}
	return normalized, pub, nil
}

// AuthorizeKey входит по ключу этого компьютера под Username и дописывает
// NewPublicKey в его ~/.ssh/authorized_keys (тем же идемпотентным скриптом,
// что One-Click Bootstrap). Возвращает true, если ключ уже был.
func AuthorizeKey(ctx context.Context, req AuthorizeKeyRequest) (alreadyPresent bool, err error) {
	if err := ValidateUsername(req.Username); err != nil {
		return false, err
	}
	if err := ValidateHostname(req.Hostname); err != nil {
		return false, err
	}
	if err := ValidatePort(req.Port); err != nil {
		return false, err
	}
	line, newPub, err := NormalizePublicKeyLine(req.NewPublicKey)
	if err != nil {
		return false, err
	}
	signer, err := parseSigner(req.PrivateKeyPEM, req.Passphrase)
	if err != nil {
		return false, fmt.Errorf("parse private key: %w", err)
	}
	if bytes.Equal(newPub.Marshal(), signer.PublicKey().Marshal()) {
		return false, errors.New("это ключ этого же компьютера — он уже открывает вход. Вставьте .pub ключа с другого компьютера")
	}

	timeout := req.Timeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	addr := net.JoinHostPort(req.Hostname, strconv.Itoa(req.Port))
	client, err := dialSSHContext(ctx, addr, &ssh.ClientConfig{
		User:              req.Username,
		Auth:              []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback:   StrictHostKeyCallback(),
		HostKeyAlgorithms: knownHostKeyAlgorithms(addr),
		Timeout:           timeout,
	}, timeout)
	if err != nil {
		if strings.Contains(err.Error(), "unable to authenticate") {
			return false, fmt.Errorf("этот компьютер сам не входит под «%s» по ключу сервера — сначала восстановите свой вход (например, «Перенести ключ», если root закрыт): %w", req.Username, err)
		}
		return false, fmt.Errorf("вход под «%s» по ключу: %w", req.Username, err)
	}
	defer client.Close()

	return deployPublicKey(client, newPub, line)
}
