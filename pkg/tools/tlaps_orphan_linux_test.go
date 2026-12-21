//go:build linux

package tools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestTLAPSOrphanInstallerProtectsBackup(t *testing.T) {
	if os.Getenv("DOGU_TLAPS_ORPHAN_HELPER") == "1" {
		home := os.Getenv("DOGU_TLAPS_ORPHAN_HOME")
		_, err := installTLAPSStable(context.Background(), "1.5", "1.5.0", home, os.Getenv("DOGU_TLAPS_ORPHAN_URL"), "installer.bin", InstallOptions{Force: true})
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	home := t.TempDir()
	dest := filepath.Join(home, "candidates", "tlaps", "1.5.0", "bin", "tlapm")
	cache := filepath.Join(home, "cache", "tlaps", "1.5.0", "installer.bin")
	for _, path := range []string{dest, cache} {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(dest, []byte("old"), 0755); err != nil {
		t.Fatal(err)
	}
	ready, finished := filepath.Join(home, "ready"), filepath.Join(home, "finished")
	script := "#!/bin/sh\n: > " + ready + "\nsleep 2\nmkdir -p \"$2/bin\"\nprintf partial > \"$2/bin/tlapm\"\n: > " + finished + "\n"
	if err := os.WriteFile(cache, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestTLAPSOrphanInstallerProtectsBackup$")
	cmd.Env = append(os.Environ(), "DOGU_TLAPS_ORPHAN_HELPER=1", "DOGU_TLAPS_ORPHAN_HOME="+home, "DOGU_TLAPS_ORPHAN_URL="+installerFixtureURL(t, script))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatal("installer did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if _, err := (tlapsTool{}).Install(t.Context(), "1.5", home, "", InstallOptions{Offline: true}); err == nil {
		t.Fatal("restored candidate while orphaned installer was running")
	}
	for {
		if _, err := os.Stat(finished); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("orphaned installer did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
	for {
		_, err := (tlapsTool{}).Install(t.Context(), "1.5", home, "", InstallOptions{Offline: true})
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("recovery did not complete: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if data, err := os.ReadFile(dest); err != nil || string(data) != "old" {
		t.Fatalf("recovered candidate %q: %v", data, err)
	}
}
