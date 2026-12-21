//go:build linux

package tools

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestTLAPSStableForceRefreshPreservesPreviousOnFailure(t *testing.T) {
	home := t.TempDir()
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
	good := "#!/bin/sh\nmkdir -p \"$2/bin\"\nprintf new > \"$2/bin/tlapm\"\nchmod +x \"$2/bin/tlapm\"\n"
	var response atomic.Value
	response.Store(good)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(response.Load().(string)))
	}))
	defer server.Close()
	install := func() error {
		_, err := installTLAPSStable(t.Context(), "1.5", "1.5.0", home, server.URL, "installer.bin", InstallOptions{Force: true})
		return err
	}
	if err := install(); err != nil {
		t.Fatal(err)
	}
	response.Store("#!/bin/sh\nmkdir -p \"$2/bin\" \"$2/.dogu-complete\"\nprintf broken > \"$2/bin/tlapm\"\nchmod +x \"$2/bin/tlapm\"\n")
	if err := install(); err == nil {
		t.Fatal("expected completion marker failure")
	}
	for path, want := range map[string]string{dest: "new", cache: good} {
		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Fatalf("previous file %s: %q, %v", path, data, err)
		}
	}
	response.Store("#!/bin/sh\nexit 1\n")
	if err := install(); err == nil {
		t.Fatal("expected installer failure")
	}
	for path, want := range map[string]string{dest: "new", cache: good} {
		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Fatalf("previous file %s: %q, %v", path, data, err)
		}
	}
}

func TestTLAPSRetryRecoversBackupAfterLifetimeLock(t *testing.T) {
	home := t.TempDir()
	dest := filepath.Join(home, "candidates", "tlaps", "1.5.0")
	backup := filepath.Join(home, "candidates", ".dogu-tlaps-backups", "1.5.0")
	cache := filepath.Join(home, "cache", "tlaps", "1.5.0", "installer.bin")
	for _, path := range []string{filepath.Join(dest, "bin"), filepath.Join(backup, "bin"), filepath.Dir(cache)} {
		if err := os.MkdirAll(path, 0755); err != nil {
			t.Fatal(err)
		}
	}
	for path, content := range map[string]string{
		filepath.Join(dest, ".dogu-incomplete"): "",
		filepath.Join(dest, "bin", "tlapm"):     "partial",
		filepath.Join(backup, "bin", "tlapm"):   "old",
		cache:                                   "#!/bin/sh\nexit 1\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0755); err != nil {
			t.Fatal(err)
		}
	}
	lifetime, err := acquireTLAPSLifetimeLock(t.Context(), home, "1.5.0")
	if err != nil {
		t.Fatal(err)
	}
	url := installerFixtureURL(t, "#!/bin/sh\nexit 1\n")
	done := make(chan error, 1)
	go func() {
		_, err := installTLAPSStable(context.Background(), "1.5", "1.5.0", home, url, "installer.bin", InstallOptions{Force: true})
		done <- err
	}()
	time.Sleep(100 * time.Millisecond)
	if err := lifetime.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected installer failure")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("retry did not finish")
	}
	if data, err := os.ReadFile(filepath.Join(dest, "bin", "tlapm")); err != nil || string(data) != "old" {
		t.Fatalf("previous candidate not restored: %q, %v", data, err)
	}
}

func TestTLAPSWaitDelayStopsWorkersBeforeRollback(t *testing.T) {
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
	script := "#!/bin/sh\n(sleep 7; echo corrupt > \"$2/bin/tlapm\") &\nexit 1\n"
	if err := os.WriteFile(cache, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := installTLAPSStable(t.Context(), "1.5", "1.5.0", home, installerFixtureURL(t, script), "installer.bin", InstallOptions{Force: true}); err == nil {
		t.Fatal("expected installer failure")
	}
	time.Sleep(2300 * time.Millisecond)
	if data, err := os.ReadFile(dest); err != nil || string(data) != "old" {
		t.Fatalf("previous candidate corrupted: %q, %v", data, err)
	}
}
