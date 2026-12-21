package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestRefreshTransactionRecoversBeforeOfflineReuse(t *testing.T) {
	for _, tc := range []struct {
		name, cache, candidate string
		staged, rollback       bool
		previous, backup       bool
	}{
		{"before commit", "old cache", "old candidate", true, false, true, true},
		{"after commit", "new cache", "new candidate", false, false, true, true},
		{"rollback restored", "old cache", "old candidate", false, true, true, false},
		{"rollback without previous", "old cache", "", false, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, tool, version, asset := t.TempDir(), "tla", "1.8.0", "tla2tools.jar"
			dir := refreshTransactionDir(home, tool, version)
			dest := filepath.Join(home, "candidates", tool, version)
			cacheDir := filepath.Join(home, "cache", tool, version)
			stage := filepath.Join(cacheDir, ".dogu-refresh-123")
			for _, path := range []string{dir, dest, stage} {
				if err := os.MkdirAll(path, 0755); err != nil {
					t.Fatal(err)
				}
			}
			candidate := "new candidate"
			if tc.rollback {
				candidate = "old candidate"
			}
			if err := os.WriteFile(filepath.Join(dest, "jar"), []byte(candidate), 0644); err != nil {
				t.Fatal(err)
			}
			if !tc.rollback {
				if err := os.WriteFile(filepath.Join(dest, ".dogu-incomplete"), nil, 0644); err != nil {
					t.Fatal(err)
				}
			}
			if tc.backup {
				if err := os.MkdirAll(filepath.Join(dir, "backup"), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "backup", "jar"), []byte("old candidate"), 0644); err != nil {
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
				if err := os.WriteFile(filepath.Join(dir, "rollback"), nil, 0600); err != nil {
					t.Fatal(err)
				}
				if !tc.previous {
					if err := os.RemoveAll(dest); err != nil {
						t.Fatal(err)
					}
				}
			}
			tx := refreshTransaction{Asset: asset, CacheStage: filepath.Base(stage), InstallStage: ".dogu-install-123", HadPrevious: tc.previous}
			data, err := json.Marshal(tx)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "journal"), data, 0600); err != nil {
				t.Fatal(err)
			}
			_, ok, err := checkExistingCandidate(t.Context(), home, tool, version, InstallOptions{Offline: true}, nil)
			if tc.candidate == "" {
				if err == nil || ok {
					t.Fatal("expected no reusable candidate")
				}
			} else if err != nil || !ok {
				t.Fatalf("offline recovery: %v, %v", ok, err)
			}
			data, err = os.ReadFile(filepath.Join(dest, "jar"))
			if tc.candidate == "" {
				if !os.IsNotExist(err) {
					t.Fatalf("candidate remains: %v", err)
				}
			} else if err != nil || string(data) != tc.candidate {
				t.Fatalf("candidate = %q, %v", data, err)
			}
			data, err = os.ReadFile(filepath.Join(cacheDir, asset))
			if err != nil || string(data) != tc.cache {
				t.Fatalf("cache = %q, %v", data, err)
			}
			for _, path := range []string{dir, stage} {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("transaction artifact remains %s: %v", path, err)
				}
			}
		})
	}
}
