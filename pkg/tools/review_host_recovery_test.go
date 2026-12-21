package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTLAPSSelectsVersionAvailableForHost(t *testing.T) {
	var releases []tlapsRelease
	if err := json.Unmarshal([]byte(`[
		{"assets":[{"name":"tlapm-1.6.1-pre-aarch64-linux-gnu.tar.gz"}]},
		{"assets":[{"name":"tlapm-1.6.0-pre-x86_64-linux-gnu.tar.gz"}]}
	]`), &releases); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ arch, want string }{{"amd64", "1.6.0-pre"}, {"arm64", "1.6.1-pre"}} {
		got, err := SelectBestVersion(tlapsVersionsForHost(releases, "linux", tc.arch), "1.6", true)
		if err != nil || got != tc.want {
			t.Fatalf("%s: got %q, %v; want %q", tc.arch, got, err, tc.want)
		}
	}
}

func TestRefreshRecoverySkipsBusyUnrelatedCandidate(t *testing.T) {
	home, tool := t.TempDir(), "tla"
	busy := refreshTransactionDir(home, tool, "1.8.0")
	candidate := filepath.Join(home, "candidates", tool, "1.9.0")
	for _, dir := range []string{busy, candidate} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(candidate, "jar"), []byte("valid"), 0644); err != nil {
		t.Fatal(err)
	}
	unlock, err := lockCandidate(t.Context(), home, tool, "1.8.0")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	for _, spec := range []string{"1", ""} {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		result, ok, err := checkExistingCandidate(ctx, home, tool, spec, InstallOptions{Offline: true}, nil)
		cancel()
		if err != nil || !ok || result.InstallDir != candidate {
			t.Fatalf("offline %q: result=%+v, ok=%t, err=%v", spec, result, ok, err)
		}
	}
}
