package ssh

import (
	"context"
	"net"
	"strconv"
	"time"

	"golang.org/x/crypto/ssh"
)

// DialRequest — параметры долгоживущего SSH-подключения (чат, фоновые задачи).
type DialRequest struct {
	Hostname        string
	Port            int
	Username        string
	Signer          ssh.Signer
	HostKeyCallback ssh.HostKeyCallback
	Timeout         time.Duration
}

// DialClient подключается по ключу с проверкой host key по known_hosts.
func DialClient(ctx context.Context, req DialRequest) (*ssh.Client, error) {
	if err := ValidateHostname(req.Hostname); err != nil {
		return nil, err
	}
	if err := ValidatePort(req.Port); err != nil {
		return nil, err
	}
	if err := ValidateUsername(req.Username); err != nil {
		return nil, err
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	addr := net.JoinHostPort(req.Hostname, strconv.Itoa(req.Port))
	cfg := &ssh.ClientConfig{
		User:              req.Username,
		Auth:              []ssh.AuthMethod{ssh.PublicKeys(req.Signer)},
		HostKeyCallback:   req.HostKeyCallback,
		HostKeyAlgorithms: knownHostKeyAlgorithms(addr),
		Timeout:           timeout,
	}
	if cfg.HostKeyCallback == nil {
		cfg.HostKeyCallback = StrictHostKeyCallback()
	}
	return dialSSHContext(ctx, addr, cfg, timeout)
}

// ParseSigner разбирает приватный ключ (с парольной фразой или без).
func ParseSigner(privateKeyPEM, passphrase []byte) (ssh.Signer, error) {
	return parseSigner(privateKeyPEM, passphrase)
}

// RunKeepalive шлёт keepalive@openssh.com и вызывает onDead, когда сервер перестал отвечать.
func RunKeepalive(ctx context.Context, client *ssh.Client, interval time.Duration, onDead func()) {
	runKeepalive(ctx, client, interval, onDead)
}
