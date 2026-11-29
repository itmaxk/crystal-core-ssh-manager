package app

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"ssh-launcher/internal/db"
	"ssh-launcher/internal/geo"
)

func fakeCountryResolver(t *testing.T, code string) *geo.Resolver {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"country":"` + code + `"}`))
	}))
	t.Cleanup(srv.Close)
	return &geo.Resolver{
		Providers: []geo.Provider{{URL: srv.URL + "/%s", Parse: func(b []byte) (string, error) {
			return code, nil
		}}},
		HTTP: srv.Client(),
		LookupIP: func(ctx context.Context, host string) ([]net.IP, error) {
			return []net.IP{net.ParseIP("8.8.8.8")}, nil
		},
	}
}

func TestManualCountryIsNotOverwritten(t *testing.T) {
	a := newTestApp(t)
	a.geo = fakeCountryResolver(t, "ES")

	h, err := a.SaveHost(db.Host{Name: "srv", Hostname: "public.example", Username: "root", EnvTag: "dev"})
	if err != nil {
		t.Fatal(err)
	}

	// При подключении страна определяется автоматически.
	a.refreshHostCountry(h.ID)
	if got, _ := a.store.Hosts.GetByID(a.ctx, h.ID); got.CountryCode != "ES" || got.CountryLocked {
		t.Fatalf("auto country = %+v", got)
	}

	// Ручной выбор фиксирует флаг...
	updated, err := a.SetHostCountry(h.ID, "fr", true)
	if err != nil || updated.CountryCode != "FR" || !updated.CountryLocked {
		t.Fatalf("manual country = %+v, %v", updated, err)
	}
	// ...и повторное подключение его не меняет.
	a.refreshHostCountry(h.ID)
	if got, _ := a.store.Hosts.GetByID(a.ctx, h.ID); got.CountryCode != "FR" || !got.CountryLocked {
		t.Fatalf("manual country overwritten: %+v", got)
	}

	// Возврат к автодетекту снимает блокировку.
	if updated, err = a.SetHostCountry(h.ID, "FR", false); err != nil || updated.CountryLocked {
		t.Fatalf("unlock country = %+v, %v", updated, err)
	}
	// Бэкграунд уже прочитал незаблокированный флаг, когда пользователь сохраняет форму.
	lookupIP := a.geo.LookupIP
	a.geo.LookupIP = func(ctx context.Context, host string) ([]net.IP, error) {
		updated.CountryCode, updated.CountryLocked = "DE", true
		if _, err := a.SaveHostWithCountry(*updated); err != nil {
			t.Fatal(err)
		}
		return lookupIP(ctx, host)
	}
	a.refreshHostCountry(h.ID)
	// Сохранение старого черновика (например, закрепление сервера) также не снимает блокировку.
	h.Name = "renamed"
	if got, err := a.SaveHost(*h); err != nil || got.CountryCode != "DE" || !got.CountryLocked {
		t.Fatalf("manual country after pending lookup and stale draft = %+v, %v", got, err)
	}
	a.geo.LookupIP = lookupIP
	if _, err := a.SetHostCountry(h.ID, "", false); err != nil {
		t.Fatal(err)
	}
	a.refreshHostCountry(h.ID)
	if got, _ := a.store.Hosts.GetByID(a.ctx, h.ID); got.CountryCode != "ES" {
		t.Fatalf("auto country after unlock = %+v", got)
	}
}

func TestSaveHostValidatesAndResetsCountry(t *testing.T) {
	a := newTestApp(t)
	h, err := a.SaveHost(db.Host{
		Name: "srv", Hostname: "old.example", Username: "root", EnvTag: "dev",
		CountryCode: "es", CountryLocked: false,
	})
	if err != nil || h.CountryCode != "ES" {
		t.Fatalf("country normalized = %+v, %v", h, err)
	}

	// Смена адреса сбрасывает автоматический флаг.
	h.Hostname = "new.example"
	edited, err := a.SaveHost(*h)
	if err != nil || edited.CountryCode != "" {
		t.Fatalf("auto country after host change = %+v, %v", edited, err)
	}

	// Ручной флаг переживает смену адреса.
	if edited, err = a.SetHostCountry(h.ID, "DE", true); err != nil {
		t.Fatal(err)
	}
	edited.Hostname = "third.example"
	edited, err = a.SaveHost(*edited)
	if err != nil || edited.CountryCode != "DE" || !edited.CountryLocked {
		t.Fatalf("manual country after host change = %+v, %v", edited, err)
	}

	if _, err := a.SetHostCountry(h.ID, "deu", true); err == nil {
		t.Fatal("invalid country code accepted")
	}
	if _, err := a.SetHostCountry(h.ID, "", true); err == nil {
		t.Fatal("locked empty country accepted")
	}
}
