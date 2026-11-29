package db

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(filepath.Join(t.TempDir(), "vault.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func TestGroupsCRUD(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	groups, err := store.Groups.List(ctx)
	if err != nil || len(groups) != 4 {
		t.Fatalf("builtin groups = %+v, %v", groups, err)
	}
	if groups[0].Name != "prod" || !groups[0].Builtin {
		t.Fatalf("first group = %+v", groups[0])
	}

	qa := &HostGroup{Name: "qa", Color: "#8764B8"}
	if err := store.Groups.Create(ctx, qa); err != nil {
		t.Fatal(err)
	}
	if err := store.Groups.Create(ctx, &HostGroup{Name: "qa", Color: "#000000"}); !errors.Is(err, ErrGroupExists) {
		t.Fatalf("duplicate group error = %v", err)
	}
	if err := store.Groups.Create(ctx, &HostGroup{Name: "QA", Color: "#000000"}); !errors.Is(err, ErrGroupExists) {
		t.Fatalf("case-insensitive duplicate group error = %v", err)
	}
	if err := store.Groups.Create(ctx, &HostGroup{Name: "Prod", Color: "#000000"}); !errors.Is(err, ErrGroupExists) {
		t.Fatalf("lookalike builtin group error = %v", err)
	}
	if err := store.Groups.Create(ctx, &HostGroup{Name: "other", Color: "#000000"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Groups.Update(ctx, "qa", "OTHER", "#000000"); !errors.Is(err, ErrGroupExists) {
		t.Fatalf("case-insensitive rename collision error = %v", err)
	}

	h := Host{Name: "test", Hostname: "10.0.0.1", Username: "root", EnvTag: "qa"}
	if err := store.Hosts.Upsert(ctx, &h, false); err != nil {
		t.Fatal(err)
	}

	// Переименование переносит серверы.
	moved, err := store.Groups.Update(ctx, "qa", "qa-2", "#038387")
	if err != nil || moved != 1 {
		t.Fatalf("rename = %d, %v", moved, err)
	}
	got, err := store.Hosts.GetByID(ctx, h.ID)
	if err != nil || got.EnvTag != "qa-2" {
		t.Fatalf("host after rename = %+v, %v", got, err)
	}
	group, err := store.Groups.Get(ctx, "qa-2")
	if err != nil || group.Color != "#038387" || group.HostCount != 1 {
		t.Fatalf("group after rename = %+v, %v", group, err)
	}

	// Встроенные группы нельзя переименовать или удалить, цвет — можно.
	if _, err := store.Groups.Update(ctx, "prod", "production", "#E81123"); !errors.Is(err, ErrGroupBuiltin) {
		t.Fatalf("builtin rename error = %v", err)
	}
	if _, err := store.Groups.Delete(ctx, "prod"); !errors.Is(err, ErrGroupBuiltin) {
		t.Fatalf("builtin delete error = %v", err)
	}
	if _, err := store.Groups.Update(ctx, "prod", "prod", "#123456"); err != nil {
		t.Fatalf("builtin recolor: %v", err)
	}

	// Удаление пользовательской группы переносит серверы в dev.
	moved, err = store.Groups.Delete(ctx, "qa-2")
	if err != nil || moved != 1 {
		t.Fatalf("delete = %d, %v", moved, err)
	}
	if got, _ = store.Hosts.GetByID(ctx, h.ID); got.EnvTag != "dev" {
		t.Fatalf("host after group delete = %+v", got)
	}
	if _, err := store.Groups.Get(ctx, "qa-2"); !errors.Is(err, ErrGroupNotFound) {
		t.Fatalf("deleted group lookup = %v", err)
	}
}

func TestHostCountryPersistsAndRespectsManualLock(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	h := Host{Name: "srv", Hostname: "8.8.8.8", Username: "root", EnvTag: "dev"}
	if err := store.Hosts.Upsert(ctx, &h, false); err != nil {
		t.Fatal(err)
	}

	updated, err := store.Hosts.SetCountryIfUnlocked(ctx, h.ID, h.Hostname, "es")
	if err != nil || !updated {
		t.Fatalf("auto country = %v, %v", updated, err)
	}
	if got, _ := store.Hosts.GetByID(ctx, h.ID); got.CountryCode != "ES" || got.CountryLocked {
		t.Fatalf("after auto: %+v", got)
	}
	if updated, err := store.Hosts.SetCountryIfUnlocked(ctx, h.ID, "previous.example", "DE"); err != nil || updated {
		t.Fatalf("lookup for previous address = %v, %v", updated, err)
	}

	if err := store.Hosts.SetCountry(ctx, h.ID, "fr", true); err != nil {
		t.Fatal(err)
	}
	if updated, _ := store.Hosts.SetCountryIfUnlocked(ctx, h.ID, h.Hostname, "DE"); updated {
		t.Fatal("locked country was overwritten by auto detection")
	}
	if got, _ := store.Hosts.GetByID(ctx, h.ID); got.CountryCode != "FR" || !got.CountryLocked {
		t.Fatalf("after manual: %+v", got)
	}
}
