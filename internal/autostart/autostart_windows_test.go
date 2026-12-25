//go:build windows

package autostart

import (
	"testing"

	"golang.org/x/sys/windows/registry"
)

func TestEnableDisableRegistry(t *testing.T) {
	// Отдельный раздел, чтобы тест не трогал настоящий автозапуск.
	runKey = `Software\CrystalCoreSSHManagerTest\Run`
	t.Cleanup(func() {
		_ = registry.DeleteKey(registry.CURRENT_USER, runKey)
		_ = registry.DeleteKey(registry.CURRENT_USER, `Software\CrystalCoreSSHManagerTest`)
	})

	if on, err := Enabled(); err != nil || on {
		t.Fatalf("Enabled before = %v, %v", on, err)
	}
	if err := Enable(`C:\one\app.exe`); err != nil {
		t.Fatal(err)
	}
	if err := Enable(`C:\two\app.exe`); err != nil {
		t.Fatal(err)
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	v, _, err := k.GetStringValue(appName)
	k.Close()
	if err != nil || v != `"C:\two\app.exe" --autostart` {
		t.Fatalf("value = %q, %v", v, err)
	}
	if on, err := Enabled(); err != nil || !on {
		t.Fatalf("Enabled after Enable = %v, %v", on, err)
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
