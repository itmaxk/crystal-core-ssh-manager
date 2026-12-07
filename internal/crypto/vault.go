package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/zalando/go-keyring"
)

const (
	keyringService = "com.crystalcore.sshmanager"
	keyringUser    = "master-key"
	keySize        = 32 // AES-256
)

type Vault struct {
	aead cipher.AEAD
}

// KeySource — где лежит мастер-ключ.
type KeySource string

const (
	KeySourceKeyring KeySource = "keyring"
	KeySourceFile    KeySource = "file"
)

// MasterKeyFileName — запасное место мастер-ключа рядом с vault.db, когда
// системного хранилища паролей нет (сервер с xrdp без GNOME Keyring и т. п.).
const MasterKeyFileName = "master.key"

// keyringTimeout ограничивает обращение к keyring: без него свежий
// gnome-keyring без окна пароля вешает запуск навсегда.
var keyringTimeout = 5 * time.Second

// Обёртки над go-keyring, подменяемые в тестах.
var (
	keyringGet = keyring.Get
	keyringSet = keyring.Set
)

// OpenVault загружает мастер-ключ. Порядок: файл keyFile, если он уже есть;
// иначе системный keyring (с созданием ключа при первом запуске); если keyring
// недоступен — новый ключ в keyFile, но только при allowNewFileKey: когда в
// базе уже есть зашифрованные данные, новый ключ сделал бы их нечитаемыми.
func OpenVault(keyFile string, allowNewFileKey bool) (*Vault, KeySource, error) {
	key, source, err := loadOrCreateMasterKey(keyFile, allowNewFileKey)
	if err != nil {
		return nil, "", fmt.Errorf("init master key: %w", err)
	}
	defer ZeroBytes(key)
	v, err := NewVaultFromKey(key)
	return v, source, err
}

// NewVaultFromKey создаёт хранилище с заданным 32-байтным ключом (для тестов
// и инструментов; приложение использует ключ из системного keyring).
func NewVaultFromKey(masterKey []byte) (*Vault, error) {
	block, err := aes.NewCipher(masterKey)
	if err != nil {
		return nil, fmt.Errorf("create aes cipher: %w", err)
	}

	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create gcm: %w", err)
	}

	return &Vault{aead: aead}, nil
}

func loadOrCreateMasterKey(keyFile string, allowNewFileKey bool) ([]byte, KeySource, error) {
	if keyFile != "" {
		key, err := readKeyFile(keyFile)
		if err == nil {
			return key, KeySourceFile, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, "", err
		}
	}

	get, set := keyringGet, keyringSet
	encoded, err := withTimeout(func() (string, error) { return get(keyringService, keyringUser) })
	if err == nil {
		key, decErr := base64.StdEncoding.DecodeString(encoded)
		if decErr != nil || len(key) != keySize {
			return nil, "", errors.New("corrupted master key in system keyring")
		}
		return key, KeySourceKeyring, nil
	}

	key := make([]byte, keySize)
	if _, genErr := io.ReadFull(rand.Reader, key); genErr != nil {
		return nil, "", fmt.Errorf("generate random key: %w", genErr)
	}

	keyringErr := err
	if errors.Is(err, keyring.ErrNotFound) {
		encoded := base64.StdEncoding.EncodeToString(key)
		_, keyringErr = withTimeout(func() (string, error) { return "", set(keyringService, keyringUser, encoded) })
		if keyringErr == nil {
			return key, KeySourceKeyring, nil
		}
	}

	if keyFile == "" || !allowNewFileKey {
		ZeroBytes(key)
		return nil, "", fmt.Errorf("системное хранилище паролей (Secret Service) недоступно: %w; "+
			"в базе уже есть зашифрованные ключи, а их мастер-ключ хранится там — запустите GNOME Keyring или KWallet", keyringErr)
	}
	if err := writeKeyFile(keyFile, key); err != nil {
		ZeroBytes(key)
		if errors.Is(err, os.ErrExist) {
			// Второй экземпляр создал файл раньше — берём его ключ.
			existing, readErr := readKeyFile(keyFile)
			return existing, KeySourceFile, readErr
		}
		return nil, "", fmt.Errorf("системное хранилище паролей недоступно (%v), сохранить мастер-ключ в файл не удалось: %w", keyringErr, err)
	}
	return key, KeySourceFile, nil
}

// withTimeout выполняет вызов keyring не дольше keyringTimeout. Зависший
// вызов остаётся в фоне: прервать D-Bus-запрос go-keyring не позволяет.
func withTimeout(call func() (string, error)) (string, error) {
	type result struct {
		v   string
		err error
	}
	ch := make(chan result, 1)
	go func() {
		v, err := call()
		ch <- result{v, err}
	}()
	select {
	case r := <-ch:
		return r.v, r.err
	case <-time.After(keyringTimeout):
		return "", fmt.Errorf("keyring не ответил за %s", keyringTimeout)
	}
}

func readKeyFile(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(data)))
	ZeroBytes(data)
	if err != nil || len(key) != keySize {
		return nil, fmt.Errorf("corrupted master key file %s", path)
	}
	return key, nil
}

// writeKeyFile создаёт файл ключа атомарно и только если его ещё нет.
func writeKeyFile(path string, key []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+MasterKeyFileName+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(base64.StdEncoding.EncodeToString(key) + "\n"); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// Link не перезаписывает: второй экземпляр, успевший раньше, побеждает.
	if err := os.Link(tmp.Name(), path); err != nil {
		return err
	}
	return nil
}

func (v *Vault) Encrypt(plaintext []byte) ([]byte, error) {
	nonce := make([]byte, v.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("generate nonce: %w", err)
	}
	return v.aead.Seal(nonce, nonce, plaintext, nil), nil
}

func (v *Vault) Decrypt(ciphertext []byte) ([]byte, error) {
	nonceSize := v.aead.NonceSize()
	if len(ciphertext) < nonceSize {
		return nil, errors.New("ciphertext too short")
	}

	nonce, data := ciphertext[:nonceSize], ciphertext[nonceSize:]
	plaintext, err := v.aead.Open(nil, nonce, data, nil)
	if err != nil {
		return nil, fmt.Errorf("decrypt failed: %w", err)
	}
	return plaintext, nil
}

func ZeroBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
