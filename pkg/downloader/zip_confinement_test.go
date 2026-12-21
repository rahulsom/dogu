package downloader

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func TestExtractZipRejectsUnsafeEntries(t *testing.T) {
	for _, kind := range []string{"symlink member", "escaping parent", "traversal"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			dest := filepath.Join(dir, "dest")
			outside := filepath.Join(dir, "outside")
			if err := os.MkdirAll(dest, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(outside, 0755); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(outside, "file")
			if err := os.WriteFile(target, []byte("safe"), 0600); err != nil {
				t.Fatal(err)
			}
			name := "link"
			mode := os.ModeSymlink | 0777
			if kind == "escaping parent" {
				if err := os.Symlink(outside, filepath.Join(dest, "link")); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
				name, mode = "link/file", 0644
			} else if kind == "traversal" {
				name, mode = "../outside/file", 0644
			}
			path := filepath.Join(dir, "archive.zip")
			file, err := os.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			writer := zip.NewWriter(file)
			header := &zip.FileHeader{Name: name, Method: zip.Deflate}
			header.SetMode(mode)
			entry, err := writer.CreateHeader(header)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := entry.Write([]byte("modified")); err != nil {
				t.Fatal(err)
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}
			if err := ExtractZip(path, dest); err == nil {
				t.Fatal("expected unsafe archive rejection")
			}
			if data, err := os.ReadFile(target); err != nil || string(data) != "safe" {
				t.Fatalf("outside file changed: %q, %v", data, err)
			}
		})
	}
}
