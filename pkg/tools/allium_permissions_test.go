//go:build linux || darwin

package tools

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestAlliumPreservesArchivePermissions(t *testing.T) {
	asset, err := alliumAsset(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Skip(err)
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	archive := tar.NewWriter(gz)
	if err := archive.WriteHeader(&tar.Header{Name: "allium", Mode: 0600, Size: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := archive.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	diagramHTTP(t, func(r *http.Request) (string, int) {
		if r.URL.Host == "api.github.com" {
			return `[{"tag_name":"v3.10.0","assets":[{}]}]`, 200
		}
		if r.URL.Path != "/v3.10.0/"+asset {
			t.Errorf("unexpected asset: %s", r.URL)
		}
		return buf.String(), 200
	})
	tool, _ := formalDefinition("allium")
	res, err := tool.Install(t.Context(), "3.10.0", t.TempDir(), "https://mirror.invalid", InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(res.InstallDir, "allium"))
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("allium permissions %v: %v", info, err)
	}
}
