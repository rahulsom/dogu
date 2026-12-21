//go:build windows

package downloader

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtractTarReportsUnavailableSymlinks(t *testing.T) {
	dir := t.TempDir()
	probe := filepath.Join(dir, "probe")
	if err := os.Symlink("target", probe); err == nil {
		t.Skip("symlink creation is available")
	}
	var data bytes.Buffer
	writer := tar.NewWriter(&data)
	if err := writer.WriteHeader(&tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "target"}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := extractTar(&data, dir); err == nil || !strings.Contains(err.Error(), "extract symlink link") {
		t.Fatalf("expected symlink creation failure, got %v", err)
	}
}
