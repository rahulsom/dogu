package tools

import (
	"archive/zip"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCorruptFormalJarCacheIsEvicted(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("POSIX launchers")
	}
	valid := formalJar(t, "tla")
	diagramHTTP(t, func(r *http.Request) (string, int) {
		if r.URL.Host == "api.github.com" {
			if strings.Contains(r.URL.RawQuery, "page=2") {
				return `[]`, 200
			}
			return `[{"tag_name":"v1.8.0","assets":[{}]}]`, 200
		}
		return string(valid), 200
	})
	home := t.TempDir()
	cache := filepath.Join(home, "cache", "tla", "1.8.0", "tla2tools.jar")
	if err := os.MkdirAll(filepath.Dir(cache), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cache, valid, 0644); err != nil {
		t.Fatal(err)
	}
	archive, err := zip.OpenReader(cache)
	if err != nil {
		t.Fatal(err)
	}
	offset, err := archive.File[0].DataOffset()
	if err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(cache, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	if _, err := f.ReadAt(b[:], offset); err != nil {
		t.Fatal(err)
	}
	b[0] ^= 0xff
	if _, err := f.WriteAt(b[:], offset); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	tool, _ := formalDefinition("tla")
	if _, err := tool.Install(t.Context(), "1.8", home, "https://mirror.invalid", InstallOptions{}); err == nil {
		t.Fatal("accepted corrupt cached JAR")
	}
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Fatalf("corrupt cached JAR remains: %v", err)
	}
	if _, err := tool.Install(t.Context(), "1.8", home, "https://mirror.invalid", InstallOptions{}); err != nil {
		t.Fatalf("retry failed: %v", err)
	}
}
