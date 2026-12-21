package tools

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestTLAPSRecoveryOnOfflineReuse(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("TLAPS stable installer is not supported")
	}

	for _, tc := range []struct {
		name, current, expected string
		incomplete              bool
	}{
		{"missing candidate", "", "old", false},
		{"incomplete candidate", "partial", "old", true},
		{"completed candidate", "new", "new", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			backup := filepath.Join(home, "candidates", ".dogu-tlaps-backups", "1.5.0")
			dest := filepath.Join(home, "candidates", "tlaps", "1.5.0")
			if err := os.MkdirAll(filepath.Join(backup, "bin"), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(backup, "bin", "tlapm"), []byte("old"), 0755); err != nil {
				t.Fatal(err)
			}
			if tc.current != "" {
				if err := os.MkdirAll(filepath.Join(dest, "bin"), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dest, "bin", "tlapm"), []byte(tc.current), 0755); err != nil {
					t.Fatal(err)
				}
			}
			if tc.incomplete {
				if err := os.WriteFile(filepath.Join(dest, ".dogu-incomplete"), nil, 0644); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := (tlapsTool{}).Install(t.Context(), "1.5", home, "", InstallOptions{Offline: true}); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(dest, "bin", "tlapm"))
			if err != nil || string(data) != tc.expected {
				t.Fatalf("recovered candidate %q: %v", data, err)
			}
			if _, err := os.Stat(backup); !os.IsNotExist(err) {
				t.Fatalf("backup remains: %v", err)
			}
		})
	}
}

func TestTLAPSRecoverySkipsBusyUnrelatedVersion(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("TLAPS stable installer is not supported")
	}
	home := t.TempDir()
	backup := filepath.Join(home, "candidates", ".dogu-tlaps-backups", "1.5.0")
	dest := filepath.Join(home, "candidates", "tlaps", "1.6.0")
	for _, path := range []string{backup, dest} {
		if err := os.MkdirAll(filepath.Join(path, "bin"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "bin", "tlapm"), []byte("valid"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	unlock, err := lockCandidate(t.Context(), home, "tlaps", "1.5.0")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	for _, spec := range []string{"1.6", ""} {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		_, err := (tlapsTool{}).Install(ctx, spec, home, "", InstallOptions{Offline: true})
		cancel()
		if err != nil {
			t.Fatalf("unrelated busy backup blocked %q: %v", spec, err)
		}
	}
}
