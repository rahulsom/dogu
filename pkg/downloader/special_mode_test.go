package downloader

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestExtractRegularFileWithSpecialMode(t *testing.T) {
	t.Run("tar", func(t *testing.T) {
		var data bytes.Buffer
		w := tar.NewWriter(&data)
		if err := w.WriteHeader(&tar.Header{Name: "tool", Typeflag: tar.TypeReg, Mode: 04755, Size: 1}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte("x")); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if err := extractTar(&data, t.TempDir()); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("zip", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "archive.zip")
		file, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		w := zip.NewWriter(file)
		h := &zip.FileHeader{Name: "tool"}
		h.SetMode(os.ModeSetuid | 0755)
		entry, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte("x")); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		if err := ExtractZip(path, t.TempDir()); err != nil {
			t.Fatal(err)
		}
	})
}
