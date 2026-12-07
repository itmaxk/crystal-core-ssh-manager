package chat

import (
	"context"
	"io"
	"os"
	"path/filepath"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// FS — файловые операции на hub. Пути — POSIX (через "/").
// Реализации: SFTP для боевого режима и локальный каталог для тестов.
type FS interface {
	Home() (string, error)
	MkdirAll(p string) error
	Stat(p string) (os.FileInfo, error)
	ReadDir(p string) ([]os.FileInfo, error)
	Open(p string) (io.ReadCloser, error)
	// CreateExcl создаёт новый файл и падает, если он уже есть.
	CreateExcl(p string) (io.WriteCloser, error)
	// Rename атомарно заменяет newPath.
	Rename(oldPath, newPath string) error
	Remove(p string) error
	Chmod(p string, mode os.FileMode) error
}

// Conn — открытое подключение к hub.
type Conn interface {
	FS() FS
	Close() error
	// Done закрывается, когда подключение умерло (keepalive не прошёл).
	Done() <-chan struct{}
}

// Connector открывает новое подключение к hub.
type Connector func(ctx context.Context) (Conn, error)

// --- SFTP ---

type sftpFS struct{ c *sftp.Client }

func (f sftpFS) Home() (string, error)                   { return f.c.Getwd() }
func (f sftpFS) MkdirAll(p string) error                 { return f.c.MkdirAll(p) }
func (f sftpFS) Stat(p string) (os.FileInfo, error)      { return f.c.Stat(p) }
func (f sftpFS) ReadDir(p string) ([]os.FileInfo, error) { return f.c.ReadDir(p) }
func (f sftpFS) Open(p string) (io.ReadCloser, error)    { return f.c.Open(p) }
func (f sftpFS) Remove(p string) error                   { return f.c.Remove(p) }
func (f sftpFS) Chmod(p string, m os.FileMode) error     { return f.c.Chmod(p, m) }

func (f sftpFS) CreateExcl(p string) (io.WriteCloser, error) {
	return f.c.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
}

func (f sftpFS) Rename(oldPath, newPath string) error {
	if _, ok := f.c.HasExtension("posix-rename@openssh.com"); ok {
		return f.c.PosixRename(oldPath, newPath)
	}
	_ = f.c.Remove(newPath)
	return f.c.Rename(oldPath, newPath)
}

type sshConn struct {
	client *ssh.Client
	sftp   *sftp.Client
	done   chan struct{}
	cancel context.CancelFunc
}

func (c *sshConn) FS() FS                { return sftpFS{c.sftp} }
func (c *sshConn) Done() <-chan struct{} { return c.done }
func (c *sshConn) Close() error {
	c.cancel()
	_ = c.sftp.Close()
	return c.client.Close()
}

// SSHConnector строит Connector поверх функции SSH-подключения.
// keepalive вызывается в фоне и должен вызвать onDead, когда сервер пропал.
func SSHConnector(dial func(ctx context.Context) (*ssh.Client, error), keepalive func(ctx context.Context, c *ssh.Client, onDead func())) Connector {
	return func(ctx context.Context) (Conn, error) {
		client, err := dial(ctx)
		if err != nil {
			return nil, err
		}
		sc, err := sftp.NewClient(client)
		if err != nil {
			_ = client.Close()
			return nil, err
		}
		kaCtx, cancel := context.WithCancel(context.Background())
		conn := &sshConn{client: client, sftp: sc, done: make(chan struct{}), cancel: cancel}
		go func() {
			_ = client.Wait()
			close(conn.done)
		}()
		if keepalive != nil {
			go keepalive(kaCtx, client, func() { _ = client.Close() })
		}
		return conn, nil
	}
}

// --- Локальный каталог (тесты, а также hub на этой же машине) ---

// LocalFS — FS поверх локального каталога; Home возвращает root.
type LocalFS struct{ Root string }

func (f LocalFS) p(p string) string                    { return filepath.FromSlash(p) }
func (f LocalFS) Home() (string, error)                { return filepath.ToSlash(f.Root), nil }
func (f LocalFS) MkdirAll(p string) error              { return os.MkdirAll(f.p(p), 0o700) }
func (f LocalFS) Stat(p string) (os.FileInfo, error)   { return os.Stat(f.p(p)) }
func (f LocalFS) Open(p string) (io.ReadCloser, error) { return os.Open(f.p(p)) }
func (f LocalFS) Rename(o, n string) error             { return os.Rename(f.p(o), f.p(n)) }
func (f LocalFS) Remove(p string) error                { return os.Remove(f.p(p)) }
func (f LocalFS) Chmod(p string, m os.FileMode) error  { return os.Chmod(f.p(p), m) }

func (f LocalFS) ReadDir(p string) ([]os.FileInfo, error) {
	entries, err := os.ReadDir(f.p(p))
	if err != nil {
		return nil, err
	}
	out := make([]os.FileInfo, 0, len(entries))
	for _, e := range entries {
		if info, err := e.Info(); err == nil {
			out = append(out, info)
		}
	}
	return out, nil
}

func (f LocalFS) CreateExcl(p string) (io.WriteCloser, error) {
	return os.OpenFile(f.p(p), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
}

type localConn struct {
	fs   LocalFS
	done chan struct{}
}

func (c *localConn) FS() FS                { return c.fs }
func (c *localConn) Done() <-chan struct{} { return c.done }
func (c *localConn) Close() error          { return nil }

// LocalConnector — Connector к локальному каталогу (для тестов).
func LocalConnector(root string) Connector {
	return func(ctx context.Context) (Conn, error) {
		return &localConn{fs: LocalFS{Root: root}, done: make(chan struct{})}, nil
	}
}
