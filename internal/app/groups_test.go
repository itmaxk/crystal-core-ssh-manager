package app

import (
	"strings"
	"testing"

	"ssh-launcher/internal/db"
)

func TestCustomGroups(t *testing.T) {
	a := newTestApp(t)

	qa, err := a.SaveGroup(GroupInput{Name: " QA ", Color: "#8764B8"})
	if err != nil || qa.Name != "QA" || qa.Builtin {
		t.Fatalf("create group = %+v, %v", qa, err)
	}
	if _, err := a.SaveGroup(GroupInput{Name: "QA", Color: "#8764B8"}); err == nil || !strings.Contains(err.Error(), "уже существует") {
		t.Fatalf("duplicate group error = %v", err)
	}
	if _, err := a.SaveGroup(GroupInput{Name: "qa", Color: "#8764B8"}); err == nil || !strings.Contains(err.Error(), "уже существует") {
		t.Fatalf("case-insensitive duplicate group error = %v", err)
	}
	if _, err := a.SaveGroup(GroupInput{Name: "Prod", Color: "#E81123"}); err == nil || !strings.Contains(err.Error(), "уже существует") {
		t.Fatalf("lookalike builtin group error = %v", err)
	}

	h, err := a.SaveHost(db.Host{Name: "qa-1", Hostname: "10.0.0.1", Username: "root", EnvTag: "QA"})
	if err != nil {
		t.Fatal(err)
	}

	// Переименование группы переводит на неё серверы.
	if _, err := a.SaveGroup(GroupInput{OriginalName: "QA", Name: "Тест", Color: "#038387"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := a.store.Hosts.GetByID(a.ctx, h.ID); got.EnvTag != "Тест" {
		t.Fatalf("host group after rename = %q", got.EnvTag)
	}

	if _, err := a.SaveHost(db.Host{Name: "x", Hostname: "10.0.0.2", Username: "root", EnvTag: "missing"}); err == nil ||
		!strings.Contains(err.Error(), "не найдена") {
		t.Fatalf("unknown group error = %v", err)
	}

	if _, err := a.SaveGroup(GroupInput{OriginalName: "prod", Name: "production", Color: "#E81123"}); err == nil {
		t.Fatal("builtin group rename must fail")
	}
	if _, err := a.DeleteGroup("prod"); err == nil {
		t.Fatal("builtin group delete must fail")
	}

	moved, err := a.DeleteGroup("Тест")
	if err != nil || moved != 1 {
		t.Fatalf("delete group = %d, %v", moved, err)
	}
	if got, _ := a.store.Hosts.GetByID(a.ctx, h.ID); got.EnvTag != "dev" {
		t.Fatalf("host group after delete = %q", got.EnvTag)
	}
}
