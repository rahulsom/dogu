package downloader

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestExtractTarConfinesSymlinkPaths(t *testing.T) {
	for _, tc := range []struct {
		name, link, entry string
		success           bool
	}{
		{"in-tree", "real", "alias/file", true},
		{"outside", "../../outside", "alias/file", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dest := t.TempDir()
			probe := filepath.Join(dest, "probe")
			if err := os.Symlink("real", probe); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			if err := os.Remove(probe); err != nil {
				t.Fatal(err)
			}
			var data bytes.Buffer
			w := tar.NewWriter(&data)
			for _, h := range []*tar.Header{
				{Name: "real", Typeflag: tar.TypeDir, Mode: 0755},
				{Name: "alias", Typeflag: tar.TypeSymlink, Linkname: tc.link},
				{Name: tc.entry, Typeflag: tar.TypeReg, Mode: 0644, Size: 1},
			} {
				if err := w.WriteHeader(h); err != nil {
					t.Fatal(err)
				}
				if h.Typeflag == tar.TypeReg {
					if _, err := w.Write([]byte("x")); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			err := extractTar(&data, dest)
			if (err == nil) != tc.success {
				t.Fatalf("extraction error = %v", err)
			}
			if tc.success {
				if content, err := os.ReadFile(filepath.Join(dest, "real", "file")); err != nil || string(content) != "x" {
					t.Fatalf("content %q: %v", content, err)
				}
			}
		})
	}
}

func TestExtractTarNormalizesSymlinkEntry(t *testing.T) {
	dest := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("safe"), 0600); err != nil {
		t.Fatal(err)
	}
	before := time.Unix(1000000000, 0)
	if err := os.Chtimes(outside, before, before); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dest, "foo")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	var data bytes.Buffer
	w := tar.NewWriter(&data)
	for _, h := range []*tar.Header{
		{Name: "nested/inner", Typeflag: tar.TypeDir, Mode: 0755},
		{Name: "a", Typeflag: tar.TypeSymlink, Linkname: "nested/inner"},
		{Name: "a/../foo", Typeflag: tar.TypeReg, Mode: 0644, Size: 1, ModTime: time.Now()},
	} {
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := w.Write([]byte("x")); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := extractTar(&data, dest); err == nil {
		t.Fatal("accepted symlink as regular-file target")
	}
	info, err := os.Stat(outside)
	if err != nil || !info.ModTime().Equal(before) {
		t.Fatalf("outside timestamp changed: %v, %v", info, err)
	}
}
