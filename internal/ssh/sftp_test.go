package ssh

import (
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/pkg/sftp"
)

func uploadTestClient(t *testing.T, home string) *sftp.Client {
	t.Helper()
	serverConn, clientConn := net.Pipe()
	server := sftp.NewRequestServer(serverConn, sftp.InMemHandler(), sftp.WithStartDirectory(home))
	go server.Serve()
	t.Cleanup(func() { _ = server.Close() })
	client, err := sftp.NewClientPipe(clientConn, clientConn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	if err := client.MkdirAll(home); err != nil {
		t.Fatal(err)
	}
	return client
}

func TestSaveUpload(t *testing.T) {
	const home = "/srv/accounts/test user"
	const inbox = home + "/crystal-core-uploads"
	client := uploadTestClient(t, home)

	for _, tc := range []struct{ remoteDir, name, data, wantDir string }{
		{"", "отчёт 1.txt", "first file", inbox},
		{"", "empty.txt", "", inbox},
		{"", "отчёт 1.txt", "updated", inbox},
		{home, "custom.bin", "\x00\xff", home},
	} {
		got, err := saveUpload(client, tc.remoteDir, tc.name, strings.NewReader(tc.data))
		if err != nil || got != tc.wantDir+"/"+tc.name {
			t.Fatalf("saveUpload(%q, %q) = %q, %v", tc.remoteDir, tc.name, got, err)
		}
		file, err := client.Open(got)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(file)
		file.Close()
		if err != nil || string(data) != tc.data {
			t.Fatalf("read %q = %q, %v; want %q", got, data, err, tc.data)
		}
	}
}

func TestInterruptedDropKeepsPreviousFile(t *testing.T) {
	const home = "/root"
	client := uploadTestClient(t, home)
	remote, err := saveUpload(client, "", "report.txt", strings.NewReader("complete"))
	if err != nil {
		t.Fatal(err)
	}
	partial := io.MultiReader(strings.NewReader("incomplete"), iotest.ErrReader(io.ErrUnexpectedEOF))
	if _, err := saveUpload(client, "", "report.txt", partial); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("interrupted upload: %v", err)
	}
	entries, err := client.ReadDir(home + "/crystal-core-uploads")
	if err != nil || len(entries) != 1 {
		t.Fatalf("unexpected upload directory contents: %v, %v", entries, err)
	}
	file, err := client.Open(remote)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil || string(data) != "complete" {
		t.Fatalf("previous upload = %q, %v", data, err)
	}
}
