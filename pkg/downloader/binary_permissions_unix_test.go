//go:build unix

package downloader

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

func TestBinaryRespectsUmask(t *testing.T) {
	if os.Getenv("DOGU_UMASK_HELPER") == "1" {
		syscall.Umask(0077)
		dir := t.TempDir()
		cache := filepath.Join(dir, "cache")
		if err := os.WriteFile(cache, []byte("binary"), 0600); err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(dir, "dest")
		if err := SaveSingleBinary(t.Context(), "", cache, dest, "binary"); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(filepath.Join(dest, "binary"))
		if err != nil || info.Mode().Perm() != 0700 {
			t.Fatalf("binary permissions %v: %v", info, err)
		}
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestBinaryRespectsUmask$")
	cmd.Env = append(os.Environ(), "DOGU_UMASK_HELPER=1")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("umask helper: %v: %s", err, output)
	}
}
