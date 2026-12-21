package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestTLAPSRefreshTransactionRecovery(t *testing.T) {
	for _, tc := range []struct {
		name, cache, candidate string
		staged, rollback       bool
		previous, backup       bool
	}{
		{"before cache publication", "old cache", "old candidate", true, false, true, true},
		{"after cache publication", "new cache", "new candidate", false, false, true, true},
		{"rollback already restored", "old cache", "old candidate", false, true, true, false},
		{"rollback completed without previous candidate", "old cache", "", false, true, false, false},
		{"new candidate before publication", "old cache", "", true, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			version, asset := "1.5.0", "installer.bin"
			work := filepath.Join(home, "candidates", ".dogu-tlaps-work", version)
			dest := filepath.Join(home, "candidates", "tlaps", version)
			backup := filepath.Join(home, "candidates", ".dogu-tlaps-backups", version)
			cacheDir := filepath.Join(home, "cache", "tlaps", version)
			stage := filepath.Join(cacheDir, ".dogu-refresh-123")
			for _, dir := range []string{work, filepath.Join(dest, "bin"), stage} {
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
			}
			candidate := "new candidate"
			if tc.rollback {
				candidate = "old candidate"
			}
			if err := os.WriteFile(filepath.Join(dest, "bin", "tlapm"), []byte(candidate), 0755); err != nil {
				t.Fatal(err)
			}
			if !tc.rollback {
				if err := os.WriteFile(filepath.Join(dest, ".dogu-incomplete"), nil, 0644); err != nil {
					t.Fatal(err)
				}
			}
			if tc.backup {
				if err := os.MkdirAll(filepath.Join(backup, "bin"), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(backup, "bin", "tlapm"), []byte("old candidate"), 0755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(cacheDir, asset), []byte(tc.cache), 0644); err != nil {
				t.Fatal(err)
			}
			if tc.staged {
				if err := os.WriteFile(filepath.Join(stage, asset), []byte("new cache"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if tc.rollback {
				if err := os.WriteFile(filepath.Join(work, ".dogu-refresh-rollback"), nil, 0600); err != nil {
					t.Fatal(err)
				}
				if !tc.previous {
					if err := os.RemoveAll(dest); err != nil {
						t.Fatal(err)
					}
				}
			}
			data, err := json.Marshal(tlapsRefreshTransaction{Asset: asset, StagingDir: filepath.Base(stage), HadPrevious: tc.previous})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(work, ".dogu-refresh.json"), data, 0600); err != nil {
				t.Fatal(err)
			}
			if err := recoverTLAPSBackup(home, version); err != nil {
				t.Fatal(err)
			}
			data, err = os.ReadFile(filepath.Join(dest, "bin", "tlapm"))
			if tc.candidate == "" {
				if !os.IsNotExist(err) {
					t.Fatalf("new candidate remains: %v", err)
				}
			} else if err != nil || string(data) != tc.candidate {
				t.Fatalf("recovered candidate %q: %v", data, err)
			}
			data, err = os.ReadFile(filepath.Join(cacheDir, asset))
			if err != nil || string(data) != tc.cache {
				t.Fatalf("recovered cache %q: %v", data, err)
			}
			for _, path := range []string{work, backup, stage} {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("recovery artifact remains %s: %v", path, err)
				}
			}
		})
	}
}
