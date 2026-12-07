//go:build !windows

package chat

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// startSFTPServer поднимает SSH-сервер с подсистемой sftp, корень — root.
func startSFTPServer(t *testing.T, root string) string {
	t.Helper()
	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(hostSigner)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveSFTP(conn, cfg, root)
		}
	}()
	return ln.Addr().String()
}

func serveSFTP(conn net.Conn, cfg *ssh.ServerConfig, root string) {
	_, chans, reqs, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != "session" {
			_ = nc.Reject(ssh.UnknownChannelType, "")
			continue
		}
		ch, chReqs, err := nc.Accept()
		if err != nil {
			continue
		}
		go func() {
			for req := range chReqs {
				ok := req.Type == "subsystem" && len(req.Payload) > 4 && string(req.Payload[4:]) == "sftp"
				_ = req.Reply(ok, nil)
				if ok {
					srv, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(root))
					if err == nil {
						_ = srv.Serve()
					}
					_ = ch.Close()
				}
			}
		}()
	}
}

func TestHubOverSFTP(t *testing.T) {
	root := t.TempDir()
	addr := startSFTPServer(t, root)
	connector := SSHConnector(func(ctx context.Context) (*ssh.Client, error) {
		return ssh.Dial("tcp", addr, &ssh.ClientConfig{
			User:            "test",
			HostKeyCallback: ssh.InsecureIgnoreHostKey(), // только тест
			Timeout:         5 * time.Second,
		})
	}, nil)

	newHub := func() (*Hub, *recorder) {
		rec := &recorder{}
		h := NewHub(HubConfig{Connect: connector, PollInterval: 30 * time.Millisecond, OnMessages: rec.add})
		h.Start(context.Background())
		t.Cleanup(h.Stop)
		waitFor(t, func() bool { return h.Status().State == "online" })
		return h, rec
	}
	a, _ := newHub()
	b, recB := newHub()

	if _, err := os.Stat(filepath.Join(root, RootDirName, HelperName)); err != nil {
		t.Fatalf("helper not installed over sftp: %v", err)
	}

	sent, err := a.Send(Message{From: "Max", Kind: KindHuman, Machine: "a", Text: "через sftp"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return recB.count() == 1 })
	if got, ok := b.Find(sent.ID); !ok || got != sent {
		t.Fatalf("b got %+v", got)
	}

	src := filepath.Join(t.TempDir(), "big.bin")
	payload := make([]byte, 300<<10)
	_, _ = rand.Read(payload)
	if err := os.WriteFile(src, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := a.SendFile(context.Background(), Message{From: "Max", Kind: KindHuman}, src, nil)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return recB.count() == 2 })
	dst := filepath.Join(t.TempDir(), "out.bin")
	if err := b.Download(context.Background(), m.ID, dst, nil); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("download mismatch (%d bytes, err %v)", len(got), err)
	}

	// Повторная установка хелпера не нужна: содержимое совпадает.
	if _, err := ensureLayout(LocalFS{Root: root}); err != nil {
		t.Fatal(err)
	}
}
