package app

import (
	"fmt"

	"ssh-launcher/internal/autostart"
)

// TraySupported — есть ли на этой ОС значок в трее (на macOS нет): только
// тогда запуск при входе в систему стартует со спрятанным окном.
const TraySupported = trayAvailable

// AutostartInfo — состояние автозапуска для настроек.
type AutostartInfo struct {
	Enabled bool `json:"enabled"`
	// StartsInTray: при входе в систему окно не открывается, приложение
	// сразу в трее (Windows, Linux).
	StartsInTray bool `json:"starts_in_tray"`
}

// GetAutostart сообщает, включён ли запуск при входе в систему.
func (a *App) GetAutostart() (*AutostartInfo, error) {
	on, err := autostart.Enabled()
	if err != nil {
		return nil, fmt.Errorf("автозапуск: %w", err)
	}
	return &AutostartInfo{Enabled: on, StartsInTray: TraySupported}, nil
}

// SetAutostart включает или выключает запуск при входе в систему.
func (a *App) SetAutostart(enabled bool) (*AutostartInfo, error) {
	if !enabled {
		if err := autostart.Disable(); err != nil {
			return nil, fmt.Errorf("не удалось выключить автозапуск: %w", err)
		}
		return a.GetAutostart()
	}
	exe, err := autostart.Executable()
	if err != nil {
		return nil, err
	}
	if err := autostart.Enable(exe); err != nil {
		return nil, fmt.Errorf("не удалось включить автозапуск: %w", err)
	}
	return a.GetAutostart()
}

// refreshAutostart: если автозапуск включён, держим в записи путь к
// текущему бинарнику (приложение могли переложить в другую папку).
func (a *App) refreshAutostart() {
	on, err := autostart.Enabled()
	if err != nil || !on {
		return
	}
	exe, err := autostart.Executable()
	if err != nil {
		return
	}
	if err := autostart.Enable(exe); err != nil {
		a.warnf("refresh autostart entry: %v", err)
	}
}
