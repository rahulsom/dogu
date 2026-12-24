package downloader

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestExtractTarSymlinkTargets(t *testing.T) {
	for _, tc := range []struct {
		name, target string
		valid        bool
	}{
		{"relative within archive", "../data", true},
		{"relative outside archive", "../../data", false},
		{"absolute target", filepath.Join(t.TempDir(), "data"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.valid {
				probe := filepath.Join(t.TempDir(), "probe")
				if err := os.Symlink("data", probe); err != nil {
					t.Skipf("cannot create a symlink: %v", err)
				}
			}
			var archive bytes.Buffer
			tw := tar.NewWriter(&archive)
			for _, header := range []*tar.Header{
				{Name: "bin/link", Linkname: tc.target, Typeflag: tar.TypeSymlink},
				{Name: "data", Typeflag: tar.TypeReg, Mode: 0644},
			} {
				if err := tw.WriteHeader(header); err != nil {
					t.Fatal(err)
				}
			}
			if err := tw.Close(); err != nil {
				t.Fatal(err)
			}
			dest := t.TempDir()
			err := extractTar(&archive, dest)
			if !tc.valid {
				if err == nil {
					t.Fatal("accepted an out-of-root target")
				}
				if _, err := os.Lstat(filepath.Join(dest, "bin", "link")); !os.IsNotExist(err) {
					t.Fatalf("rejected link was created: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(dest, "bin", "link")); err != nil {
				t.Fatalf("in-root link did not resolve: %v", err)
			}
		})
	}
}
