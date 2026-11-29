package app

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"ssh-launcher/internal/db"
	"ssh-launcher/internal/geo"
	sshsvc "ssh-launcher/internal/ssh"
)

// LookupCountry определяет страну по адресу сервера, не меняя базу. Нужен
// форме сервера: показать флаг до сохранения.
func (a *App) LookupCountry(hostname string) (string, error) {
	if err := a.ready(); err != nil {
		return "", err
	}
	hostname = strings.TrimSpace(hostname)
	if err := sshsvc.ValidateHostname(hostname); err != nil {
		return "", err
	}
	return a.lookupCountry(hostname)
}

func (a *App) lookupCountry(hostname string) (string, error) {
	if a.geo == nil {
		return "", geo.ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	return a.geo.ResolveHost(ctx, hostname)
}

// SetHostCountry сохраняет флаг вручную. locked=true запрещает автоматическому
// определению перезаписывать выбор; locked=false возвращает автодетект.
func (a *App) SetHostCountry(hostID, code string, locked bool) (*db.Host, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	code = strings.ToUpper(strings.TrimSpace(code))
	if code != "" && !geo.ValidCode(code) {
		return nil, errors.New("Неверный код страны")
	}
	if locked && code == "" {
		return nil, errors.New("Выберите страну")
	}
	if err := a.store.Hosts.SetCountry(a.ctx, hostID, code, locked); err != nil {
		return nil, err
	}
	return a.store.Hosts.GetByID(a.ctx, hostID)
}

// refreshHostCountry — фоновое определение страны при подключении. Ручной
// выбор (country_locked) не трогает; ошибки сети игнорируются, чтобы не
// мешать входу на сервер.
func (a *App) refreshHostCountry(hostID string) {
	host, err := a.store.Hosts.GetByID(a.ctx, hostID)
	if err != nil || host.CountryLocked {
		return
	}
	code, err := a.lookupCountry(host.Hostname)
	if err != nil || code == "" {
		return
	}
	updated, err := a.store.Hosts.SetCountryIfUnlocked(a.ctx, hostID, host.Hostname, code)
	if err != nil || !updated || !a.uiReady.Load() {
		return
	}
	runtime.EventsEmit(a.ctx, "host:geo", map[string]string{
		"host_id":      hostID,
		"hostname":     host.Hostname,
		"country_code": code,
	})
}
