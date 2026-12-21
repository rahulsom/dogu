//go:build linux

package tools

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTLAPSRecoveryRemovesWorkAfterInstallerExits(t *testing.T) {
	home := t.TempDir()
	work := filepath.Join(home, "candidates", ".dogu-tlaps-work", "1.5.0")
	stage := filepath.Join(home, "cache", "tlaps", "1.5.0", ".dogu-refresh-123")
	if err := os.MkdirAll(work, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stage, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "installer.bin"), []byte("old"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "installer.bin"), []byte("old"), 0755); err != nil {
		t.Fatal(err)
	}
	lifetime, err := acquireTLAPSLifetimeLock(t.Context(), home, "1.5.0")
	if err != nil {
		t.Fatal(err)
	}
	if err := recoverTLAPSBackups(t.Context(), home, "1.5", false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(work); err != nil {
		t.Fatalf("active installer work removed: %v", err)
	}
	if _, err := os.Stat(stage); err != nil {
		t.Fatalf("active installer staging removed: %v", err)
	}
	if err := lifetime.Close(); err != nil {
		t.Fatal(err)
	}
	if err := recoverTLAPSBackups(t.Context(), home, "1.5", false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(work); !os.IsNotExist(err) {
		t.Fatalf("stale installer work remains: %v", err)
	}
	if _, err := os.Stat(stage); !os.IsNotExist(err) {
		t.Fatalf("stale installer staging remains: %v", err)
	}
}

func TestTLAPSInstallInPlusPath(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home+ci")
	cache := filepath.Join(home, "cache", "tlaps", "1.5.0", "installer.bin")
	if err := os.MkdirAll(filepath.Dir(cache), 0755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nmkdir -p \"$2/bin\"\nprintf executable > \"$2/bin/tlapm\"\nchmod +x \"$2/bin/tlapm\"\n"
	if err := os.WriteFile(cache, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := installTLAPSStable(t.Context(), "1.5", "1.5.0", home, "", "installer.bin", InstallOptions{}); err != nil {
		t.Fatal(err)
	}
}
