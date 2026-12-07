package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestServerScriptsSyntaxAndQuoting(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell scripts")
	}
	for name, body := range scripts {
		if !IsScript(name) {
			t.Fatalf("IsScript(%q) = false", name)
		}
		for _, shell := range []string{"sh", "bash"} {
			if _, err := exec.LookPath(shell); err != nil {
				continue
			}
			if out, err := exec.Command(shell, "-n", "-c", body).CombinedOutput(); err != nil {
				t.Fatalf("%s: %s -n: %v\n%s", name, shell, err, out)
			}
		}
		cmd, err := remoteCommand(name)
		if err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command("sh", "-c", "printf '%s\\n' "+cmd).Output()
		if err != nil || string(out) != "sh\n-c\n"+body+"\n" {
			t.Fatalf("%s: quoted round-trip mismatch (%v)", name, err)
		}
	}
	for _, name := range []string{ScriptAppInstall, ScriptAppLaunch} {
		if !IsScript(name) {
			t.Fatalf("%s is not registered", name)
		}
	}
}

// cleanEnv — окружение без графической сессии: install-linux.sh не должен
// трогать настоящую панель XFCE разработчика.
func cleanEnv(home string, extra ...string) []string {
	env := []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8"}
	return append(env, extra...)
}

func TestAppLaunchWithoutInstall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell scripts")
	}
	cmd := exec.Command("sh", "-c", appLaunchBody)
	cmd.Env = cleanEnv(t.TempDir())
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "не установлено") {
		t.Fatalf("expected install hint, got err=%v\n%s", err, out)
	}
}

func hasWebKit41() bool {
	for _, ldconfig := range []string{"ldconfig", "/sbin/ldconfig"} {
		out, err := exec.Command(ldconfig, "-p").Output()
		if err == nil {
			return bytes.Contains(out, []byte("libwebkit2gtk-4.1.so.0"))
		}
	}
	return false
}

// releaseServer отдаёт архив релиза в раскладке release.yml и SHA256SUMS.txt.
func releaseServer(t *testing.T, sums func(name string, archive []byte) string) (*httptest.Server, string) {
	t.Helper()
	arch := map[string]string{"amd64": "amd64", "arm64": "arm64"}[runtime.GOARCH]
	if arch == "" {
		t.Skipf("no release build for %s", runtime.GOARCH)
	}
	name := "crystal-core-ssh-manager-linux-" + arch + ".tar.gz"

	installer, err := os.ReadFile(filepath.Join("..", "..", "scripts", "install-linux.sh"))
	if err != nil {
		t.Fatal(err)
	}
	icon, err := os.ReadFile(filepath.Join("..", "..", "build", "appicon.png"))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range []struct {
		name string
		mode int64
		data []byte
	}{
		{"CrystalCoreSSHManager", 0o755, []byte("#!/bin/sh\necho fake-crystal-core\n")},
		{"install-linux.sh", 0o755, installer},
		{"appicon.png", 0o644, icon},
	} {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: f.mode, Size: int64(len(f.data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(f.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	archive := buf.Bytes()

	mux := http.NewServeMux()
	mux.HandleFunc("/"+name, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(archive) })
	mux.HandleFunc("/SHA256SUMS.txt", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(sums(name, archive)))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, name
}

func requireInstallTools(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("server install targets Linux")
	}
	for _, tool := range []string{"bash", "curl", "tar", "sha256sum", "install"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	// Без WebKitGTK скрипт пошёл бы ставить его через sudo apt-get.
	if !hasWebKit41() {
		t.Skip("WebKitGTK 4.1 is not installed")
	}
}

func TestAppInstallFromRelease(t *testing.T) {
	requireInstallTools(t)
	srv, _ := releaseServer(t, func(name string, archive []byte) string {
		sum := sha256.Sum256(archive)
		return hex.EncodeToString(sum[:]) + "  " + name + "\n" +
			strings.Repeat("0", 64) + "  other.zip\n"
	})
	home := t.TempDir()
	cmd := exec.Command("sh", "-c", appInstallBody)
	cmd.Env = cleanEnv(home, "CC_RELEASE_BASE="+srv.URL)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("install failed: %v\n%s", err, out)
	}

	bin := filepath.Join(home, ".local", "bin", "CrystalCoreSSHManager")
	if got, err := exec.Command(bin).Output(); err != nil || strings.TrimSpace(string(got)) != "fake-crystal-core" {
		t.Fatalf("installed binary: %q %v\n%s", got, err, out)
	}
	for _, p := range []string{
		filepath.Join(home, ".local", "share", "applications", "crystal-core-ssh-manager.desktop"),
		filepath.Join(home, ".local", "share", "icons", "hicolor", "512x512", "apps", "crystal-core-ssh-manager.png"),
		filepath.Join(home, ".config", "autostart", "crystal-core-ssh-manager.desktop"),
	} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("missing %s: %v", p, err)
		}
	}
	if !strings.Contains(string(out), "Crystal-Core установлен") {
		t.Fatalf("no success message:\n%s", out)
	}
}

func TestAppInstallRejectsBadChecksum(t *testing.T) {
	requireInstallTools(t)
	srv, _ := releaseServer(t, func(name string, _ []byte) string {
		return strings.Repeat("0", 64) + "  " + name + "\n"
	})
	home := t.TempDir()
	cmd := exec.Command("sh", "-c", appInstallBody)
	cmd.Env = cleanEnv(home, "CC_RELEASE_BASE="+srv.URL)
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "контрольная сумма не совпала") {
		t.Fatalf("expected checksum failure, got err=%v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(home, ".local", "bin", "CrystalCoreSSHManager")); err == nil {
		t.Fatal("binary installed despite bad checksum")
	}
}
