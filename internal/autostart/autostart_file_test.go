//go:build !windows

package autostart

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestEnableDisableFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")

	if on, err := Enabled(); err != nil || on {
		t.Fatalf("Enabled before = %v, %v", on, err)
	}
	if err := Enable("/opt/one/app"); err != nil {
		t.Fatal(err)
	}
	if on, err := Enabled(); err != nil || !on {
		t.Fatalf("Enabled after Enable = %v, %v", on, err)
	}
	// Повторный Enable с новым путём обновляет запись.
	if err := Enable("/opt/two/app"); err != nil {
		t.Fatal(err)
	}
	p, _ := entryPath()
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "/opt/two/app") || strings.Contains(string(raw), "/opt/one/app") {
		t.Fatalf("entry must point to the new path:\n%s", raw)
	}
	if err := Disable(); err != nil {
		t.Fatal(err)
	}
	if err := Disable(); err != nil {
		t.Fatalf("second Disable must be a no-op: %v", err)
	}
	if on, _ := Enabled(); on {
		t.Fatal("still enabled after Disable")
	}
}

func TestEntryPathHonorsXDG(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("macOS uses ~/Library/LaunchAgents")
	}
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	p, err := entryPath()
	if err != nil {
		t.Fatal(err)
	}
	if p != filepath.Join(dir, "autostart", appID+".desktop") {
		t.Fatalf("entry path %s ignores XDG_CONFIG_HOME %s", p, dir)
	}
}
