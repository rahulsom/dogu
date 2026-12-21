//go:build linux

package tools

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTLAPSCancellationPreservesInstallerExitFailure(t *testing.T) {
	home := t.TempDir()
	marker := filepath.Join(home, "child-ready")
	dest := filepath.Join(home, "candidates", "tlaps", "1.5.0", "bin", "tlapm")
	cache := filepath.Join(home, "cache", "tlaps", "1.5.0", "installer.bin")
	for _, path := range []string{dest, cache} {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("old"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	script := "#!/bin/sh\n(sleep 0.2; : > '" + marker + "'; sleep 7) &\necho fixture-failure\nexit 23\n"
	url := installerFixtureURL(t, script)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := installTLAPSStable(ctx, "1.5", "1.5.0", home, url, "installer.bin", InstallOptions{Force: true})
		done <- err
	}()
	deadline := time.After(5 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("installer returned before cancellation: %v", err)
		case <-deadline:
			t.Fatal("installer child did not start")
		case <-time.After(10 * time.Millisecond):
		}
	}
	cancel()
	select {
	case err := <-done:
		var exitErr *exec.ExitError
		if !errors.Is(err, context.Canceled) || !errors.As(err, &exitErr) || exitErr.ExitCode() != 23 ||
			!strings.Contains(err.Error(), "fixture-failure") {
			t.Fatalf("lost installer failure: %v", err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("installer did not finish")
	}
	for _, path := range []string{dest, cache} {
		if data, err := os.ReadFile(path); err != nil || string(data) != "old" {
			t.Fatalf("previous file %s: %q, %v", path, data, err)
		}
	}
}
