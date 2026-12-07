package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// readConfigJSON читает JSON-конфиг из каталога настроек приложения.
// Отсутствующий файл — не ошибка: found=false, v не меняется.
func readConfigJSON(name string, v any) (found bool, err error) {
	dir, err := agentConfigDir()
	if err != nil {
		return false, err
	}
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal(raw, v)
}

// writeConfigJSON атомарно записывает конфиг с правами 0600.
func writeConfigJSON(name string, v any) error {
	dir, err := agentConfigDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(dir, name)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0600); err != nil {
		return err
	}
	// WriteFile не меняет права уже существующего tmp.
	if err := os.Chmod(tmp, 0600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}
