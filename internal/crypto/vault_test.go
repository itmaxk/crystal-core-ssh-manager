package crypto

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
)

// fakeKeyring подменяет go-keyring на время теста.
func fakeKeyring(t *testing.T, get func() (string, error), set func(string) error) {
	t.Helper()
	oldGet, oldSet, oldTimeout := keyringGet, keyringSet, keyringTimeout
	keyringGet = func(string, string) (string, error) { return get() }
	keyringSet = func(_, _, v string) error { return set(v) }
	keyringTimeout = 200 * time.Millisecond
	t.Cleanup(func() { keyringGet, keyringSet, keyringTimeout = oldGet, oldSet, oldTimeout })
}

var errNoService = errors.New("org.freedesktop.secrets was not provided by any .service files")

func roundTrip(t *testing.T, v *Vault) []byte {
	t.Helper()
	ct, err := v.Encrypt([]byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	return ct
}

func mustDecrypt(t *testing.T, v *Vault, ct []byte) {
	t.Helper()
	pt, err := v.Decrypt(ct)
	if err != nil || string(pt) != "secret" {
		t.Fatalf("decrypt with reopened vault: %q %v", pt, err)
	}
}

func TestOpenVaultUsesKeyring(t *testing.T) {
	var stored string
	fakeKeyring(t,
		func() (string, error) {
			if stored == "" {
				return "", keyring.ErrNotFound
			}
			return stored, nil
		},
		func(v string) error { stored = v; return nil })
	keyFile := filepath.Join(t.TempDir(), MasterKeyFileName)

	v, src, err := OpenVault(keyFile, true)
	if err != nil || src != KeySourceKeyring || stored == "" {
		t.Fatalf("first open: src=%q err=%v stored=%q", src, err, stored)
	}
	ct := roundTrip(t, v)
	v2, src, err := OpenVault(keyFile, false)
	if err != nil || src != KeySourceKeyring {
		t.Fatalf("reopen: src=%q err=%v", src, err)
	}
	mustDecrypt(t, v2, ct)
	if _, err := os.Stat(keyFile); !os.IsNotExist(err) {
		t.Fatalf("key file must not be created when keyring works: %v", err)
	}
}

func TestOpenVaultFallsBackToFile(t *testing.T) {
	for name, get := range map[string]func() (string, error){
		"no service": func() (string, error) { return "", errNoService },
		"hangs":      func() (string, error) { time.Sleep(5 * time.Second); return "", nil },
	} {
		t.Run(name, func(t *testing.T) {
			fakeKeyring(t, get, func(string) error { t.Error("Set must not be called"); return nil })
			keyFile := filepath.Join(t.TempDir(), MasterKeyFileName)

			start := time.Now()
			v, src, err := OpenVault(keyFile, true)
			if err != nil || src != KeySourceFile {
				t.Fatalf("src=%q err=%v", src, err)
			}
			if time.Since(start) > 2*time.Second {
				t.Fatalf("keyring timeout not applied: %s", time.Since(start))
			}
			if runtime.GOOS != "windows" {
				if st, err := os.Stat(keyFile); err != nil || st.Mode().Perm() != 0o600 {
					t.Fatalf("key file mode: %v %v", st, err)
				}
			}
			ct := roundTrip(t, v)

			// Повторный запуск берёт файл и не трогает keyring, даже если тот заработал.
			keyringGet = func(string, string) (string, error) { t.Error("keyring must not be read"); return "", nil }
			v2, src, err := OpenVault(keyFile, false)
			if err != nil || src != KeySourceFile {
				t.Fatalf("reopen: src=%q err=%v", src, err)
			}
			mustDecrypt(t, v2, ct)
		})
	}
}

func TestOpenVaultKeepsExistingDataSafe(t *testing.T) {
	fakeKeyring(t,
		func() (string, error) { return "", errNoService },
		func(string) error { return nil })
	keyFile := filepath.Join(t.TempDir(), MasterKeyFileName)

	_, _, err := OpenVault(keyFile, false)
	if err == nil {
		t.Fatal("expected error: existing data, keyring unavailable")
	}
	if _, statErr := os.Stat(keyFile); !os.IsNotExist(statErr) {
		t.Fatal("must not create a new key when data already exists")
	}
}

func TestOpenVaultKeyringSetFails(t *testing.T) {
	fakeKeyring(t,
		func() (string, error) { return "", keyring.ErrNotFound },
		func(string) error { return errors.New("collection is locked") })
	keyFile := filepath.Join(t.TempDir(), MasterKeyFileName)
	if _, src, err := OpenVault(keyFile, true); err != nil || src != KeySourceFile {
		t.Fatalf("src=%q err=%v", src, err)
	}
}

func TestOpenVaultRejectsCorruptKeyFile(t *testing.T) {
	fakeKeyring(t, func() (string, error) { return "", errNoService }, func(string) error { return nil })
	keyFile := filepath.Join(t.TempDir(), MasterKeyFileName)
	if err := os.WriteFile(keyFile, []byte("not-a-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := OpenVault(keyFile, true); err == nil {
		t.Fatal("corrupt key file must not be replaced silently")
	}
}

func TestOpenVaultConcurrentFirstStart(t *testing.T) {
	fakeKeyring(t, func() (string, error) { return "", errNoService }, func(string) error { return nil })
	keyFile := filepath.Join(t.TempDir(), MasterKeyFileName)

	const n = 8
	vaults := make([]*Vault, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, _, err := OpenVault(keyFile, true)
			if err != nil {
				t.Error(err)
			}
			vaults[i] = v
		}()
	}
	wg.Wait()
	if t.Failed() {
		return
	}
	ct := roundTrip(t, vaults[0])
	for _, v := range vaults[1:] {
		mustDecrypt(t, v, ct)
	}
	entries, _ := os.ReadDir(filepath.Dir(keyFile))
	if len(entries) != 1 {
		t.Fatalf("temp files left behind: %v", entries)
	}
	if data, _ := os.ReadFile(keyFile); !bytes.HasSuffix(data, []byte("\n")) {
		t.Fatal("key file format")
	}
}
