package ssh

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"ssh-launcher/internal/crypto"
)

type UploadProgress struct {
	HostID     string `json:"host_id"`
	FileName   string `json:"file_name"`
	BytesSent  int64  `json:"bytes_sent"`
	TotalBytes int64  `json:"total_bytes"`
	Percent    int    `json:"percent"`
	RemotePath string `json:"remote_path,omitempty"`
	Done       bool   `json:"done"`
	Error      string `json:"error,omitempty"`
}

type UploadRequest struct {
	HostID          string
	Hostname        string
	Port            int
	Username        string
	PrivateKeyPEM   []byte
	Passphrase      []byte
	HostKeyCallback ssh.HostKeyCallback
	LocalPath       string
	RemoteDir       string
	Timeout         time.Duration
	OnProgress      func(UploadProgress)
}

func UploadFile(ctx context.Context, req UploadRequest) (string, error) {
	defer crypto.ZeroBytes(req.PrivateKeyPEM)
	defer crypto.ZeroBytes(req.Passphrase)

	localFile, err := os.Open(req.LocalPath)
	if err != nil {
		return "", fmt.Errorf("open local file: %w", err)
	}
	defer localFile.Close()

	stat, err := localFile.Stat()
	if err != nil {
		return "", fmt.Errorf("stat local file: %w", err)
	}
	if stat.IsDir() {
		return "", errors.New("directory upload is not supported in quick dropzone")
	}

	signer, err := parseSigner(req.PrivateKeyPEM, req.Passphrase)
	if err != nil {
		return "", fmt.Errorf("parse private key: %w", err)
	}

	timeout := req.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}

	addr := net.JoinHostPort(req.Hostname, strconv.Itoa(req.Port))
	sshCfg := &ssh.ClientConfig{
		User:              req.Username,
		Auth:              []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback:   req.HostKeyCallback,
		HostKeyAlgorithms: knownHostKeyAlgorithms(addr),
		Timeout:           timeout,
	}
	if sshCfg.HostKeyCallback == nil {
		sshCfg.HostKeyCallback = StrictHostKeyCallback()
	}

	sshClient, err := dialSSHContext(ctx, addr, sshCfg, timeout)
	if err != nil {
		return "", fmt.Errorf("ssh dial: %w", err)
	}
	defer sshClient.Close()

	sftpClient, err := sftp.NewClient(sshClient)
	if err != nil {
		return "", fmt.Errorf("init sftp client: %w", err)
	}
	defer sftpClient.Close()

	fileName := filepath.Base(req.LocalPath)
	pr := &progressReader{
		ctx:      ctx,
		reader:   localFile,
		hostID:   req.HostID,
		fileName: fileName,
		total:    stat.Size(),
		onUpdate: req.OnProgress,
	}

	remotePath, err := saveUpload(sftpClient, req.RemoteDir, fileName, pr)
	if err != nil {
		if req.OnProgress != nil {
			req.OnProgress(UploadProgress{
				HostID:     req.HostID,
				FileName:   fileName,
				BytesSent:  pr.sent,
				TotalBytes: stat.Size(),
				Percent:    pr.lastPct,
				Error:      err.Error(),
			})
		}
		return "", err
	}

	if req.OnProgress != nil {
		req.OnProgress(UploadProgress{
			HostID:     req.HostID,
			FileName:   fileName,
			BytesSent:  stat.Size(),
			TotalBytes: stat.Size(),
			Percent:    100,
			RemotePath: remotePath,
			Done:       true,
		})
	}

	return remotePath, nil
}

func saveUpload(client *sftp.Client, remoteDir, fileName string, src io.Reader) (string, error) {
	if remoteDir != "" {
		remotePath := path.Join(remoteDir, fileName)
		file, err := client.Create(remotePath)
		if err != nil {
			return "", fmt.Errorf("create remote file %s: %w", remotePath, err)
		}
		if err := copyUpload(file, src); err != nil {
			return "", err
		}
		return remotePath, nil
	}

	// Начальный каталог SFTP задаёт сервер (в том числе при chroot).
	home, err := client.Getwd()
	if err != nil {
		return "", fmt.Errorf("resolve remote home: %w", err)
	}
	dir := path.Join(home, "crystal-core-uploads")
	if err := client.MkdirAll(dir); err != nil {
		return "", fmt.Errorf("create upload directory %s: %w", dir, err)
	}

	// Публикуем файл только после успешного Close, чтобы оборванная передача
	// не оставила под исходным именем часть файла и не испортила предыдущую копию.
	remotePath := path.Join(dir, fileName)
	tmp := path.Join(dir, ".crystal-core-"+rand.Text()+".part")
	file, err := client.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return "", fmt.Errorf("create upload in %s: %w", dir, err)
	}
	if err := copyUpload(file, src); err != nil {
		_ = client.Remove(tmp)
		return "", err
	}
	rename := client.Rename
	if _, ok := client.HasExtension("posix-rename@openssh.com"); ok {
		rename = client.PosixRename
	}
	if err := rename(tmp, remotePath); err != nil {
		_ = client.Remove(tmp)
		return "", fmt.Errorf("finalize upload %s: %w", remotePath, err)
	}
	return remotePath, nil
}

func copyUpload(file *sftp.File, src io.Reader) error {
	_, err := io.Copy(file, src)
	closeErr := file.Close()
	if err != nil {
		return fmt.Errorf("sftp copy: %w", err)
	}
	if closeErr != nil {
		return fmt.Errorf("finalize remote file: %w", closeErr)
	}
	return nil
}

type progressReader struct {
	ctx      context.Context
	reader   io.Reader
	hostID   string
	fileName string
	total    int64
	sent     int64
	lastPct  int
	lastEmit time.Time
	onUpdate func(UploadProgress)
}

func (p *progressReader) Read(b []byte) (int, error) {
	if err := p.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := p.reader.Read(b)
	if n > 0 {
		p.sent += int64(n)
		p.emitIfNeeded()
	}
	return n, err
}

func (p *progressReader) emitIfNeeded() {
	if p.onUpdate == nil {
		return
	}
	pct := 100
	if p.total > 0 {
		pct = int((p.sent * 100) / p.total)
	}
	now := time.Now()
	if pct != p.lastPct && (now.Sub(p.lastEmit) >= 80*time.Millisecond || pct == 100) {
		p.lastPct = pct
		p.lastEmit = now
		p.onUpdate(UploadProgress{
			HostID:     p.hostID,
			FileName:   p.fileName,
			BytesSent:  p.sent,
			TotalBytes: p.total,
			Percent:    pct,
		})
	}
}
