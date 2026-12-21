package downloader

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestFailedExtractionCanRetry(t *testing.T) {
	dir := t.TempDir()
	cache := filepath.Join(dir, "archive.tar.gz")
	writeArchive := func(valid bool) {
		f, err := os.Create(cache)
		if err != nil {
			t.Fatal(err)
		}
		gz := gzip.NewWriter(f)
		tw := tar.NewWriter(gz)
		if err := tw.WriteHeader(&tar.Header{Name: "first", Mode: 0644, Size: 1}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte("x")); err != nil {
			t.Fatal(err)
		}
		if !valid {
			if err := tw.WriteHeader(&tar.Header{Name: "../escape", Mode: 0644}); err != nil {
				t.Fatal(err)
			}
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	dest := filepath.Join(dir, "target")
	writeArchive(false)
	if err := DownloadAndExtract(t.Context(), "", cache, dest); err == nil {
		t.Fatal("expected extraction failure")
	}
	if entries, err := os.ReadDir(dest); err != nil || len(entries) != 0 {
		t.Fatalf("partial extraction remains: %v, %v", entries, err)
	}
	writeArchive(true)
	if err := DownloadAndExtract(t.Context(), "", cache, dest); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dest, "first")); err != nil || string(data) != "x" {
		t.Fatalf("retry content %q: %v", data, err)
	}
}

func TestFailedBinaryCopyCanRetry(t *testing.T) {
	dir := t.TempDir()
	cache := filepath.Join(dir, "binary.gz")
	dest := filepath.Join(dir, "target")
	if err := os.WriteFile(cache, []byte("broken"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := SaveSingleBinary(context.Background(), "", cache, dest, "binary"); err == nil {
		t.Fatal("expected invalid gzip error")
	}
	if entries, err := os.ReadDir(dest); err != nil || len(entries) != 0 {
		t.Fatalf("partial binary remains: %v, %v", entries, err)
	}
	f, err := os.Create(cache)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	if _, err := gz.Write([]byte("complete")); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := SaveSingleBinary(context.Background(), "", cache, dest, "binary"); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dest, "binary")); err != nil || string(data) != "complete" {
		t.Fatalf("retry content %q: %v", data, err)
	}
}
