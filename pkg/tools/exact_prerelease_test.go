package tools

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExactPrereleaseNeverMatchesStable(t *testing.T) {
	for _, tc := range []struct {
		candidate, spec string
		match           bool
	}{
		{"1.8.0", "1.8.0-rc1", false},
		{"1.8.0-rc2", "1.8.0-rc1", false},
		{"4.0.0-rc-4", "4.0.0-rc", true},
		{"4.0.0-rc1+build.1", "4.0.0-rc1", true},
		{"4.0.0-rc2", "4.0.0-rc1", false},
		{"1.2.3-rc1.1", "1.2.3-rc1", false},
		{"1.2.3+4-rc1", "1.2.3-rc1", false},
		{"4.0.0", "4.0.0-rc", false},
		{"v1.8.0-rc1", "1.8.0-rc1", true},
		{"17", "17-tem", true},
		{"17.0.2", "17.0.2-tem", true},
		{"17.0.2", "17.0.2-temurin", true},
		{"17.0.2-temurin", "17.0.2-tem", true},
		{"17.0.2-zulu", "17.0.2-tem", false},
		{"17.0.2-tem", "17.0.2-temurin", true},
		{"21.0.1+12-kona", "21.0.1-kona", true},
		{"21.0.1+12-kona", "21.0.1-mandrel", false},
		{"21.0.2+12-kona", "21.0.1-kona", false},
		{"17.0.2", "17.0.2-rc1-temurin", false},
		{"17.0.2-rc2-temurin", "17.0.2-rc1-temurin", false},
		{"17.0.2-rc1-temurin", "17.0.2-rc1-temurin", true},
	} {
		if got := MatchVersion(tc.candidate, tc.spec); got != tc.match {
			t.Errorf("MatchVersion(%q, %q) = %t", tc.candidate, tc.spec, got)
		}
	}
	if _, err := SelectBestVersion([]string{"v1.8.0"}, "1.8.0-rc1", false); err == nil {
		t.Fatal("selected stable for exact prerelease")
	}
	home := t.TempDir()
	dir := filepath.Join(home, "candidates", "tla", "1.8.0")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "installed"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	if _, ok := findExistingCandidate(home, "tla", "1.8.0-rc1", false); ok {
		t.Fatal("reused stable for exact prerelease")
	}
}
