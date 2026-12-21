package tools

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAlloyJarRequiresExecutableManifest(t *testing.T) {
	for _, tc := range []struct {
		name, manifest, class string
		valid                 bool
	}{
		{"missing manifest", "", "tool/Tool.class", false},
		{"missing main class", "Manifest-Version: 1.0\r\n\r\n", "tool/Tool.class", false},
		{"missing class entry", "Main-Class: tool.Missing\r\n\r\n", "tool/Tool.class", false},
		{"valid", "Main-Class: tool.Tool\r\n\r\n", "tool/Tool.class", true},
		{"folded", "Main-Class: tool.To\r\n ol\r\n\r\n", "tool/Tool.class", true},
		{"EOF terminated", "Main-Class: tool.Tool", "tool/Tool.class", false},
		{"newline terminated", "Main-Class: tool.Tool\n", "tool/Tool.class", true},
		{"unterminated continuation", "Main-Class: tool.To\n ol", "tool/Tool.class", false},
		{"unterminated later header", "Main-Class: tool.Tool\nOther: x", "tool/Tool.class", true},
		{"continuation without header", " bad\r\n\r\n", "tool/Tool.class", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "alloy.jar")
			file, err := os.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			archive := zip.NewWriter(file)
			if tc.manifest != "" {
				manifest, err := archive.Create("META-INF/MANIFEST.MF")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := manifest.Write([]byte(tc.manifest)); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := archive.Create(tc.class); err != nil {
				t.Fatal(err)
			}
			if err := archive.Close(); err != nil {
				t.Fatal(err)
			}
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}
			err = validateFormalJar(t.Context(), path, "alloy")
			if (err == nil) != tc.valid {
				t.Fatalf("validation error = %v", err)
			}
		})
	}
}

func TestFormalExactTagWhenDiscoveryFails(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("POSIX launchers")
	}
	diagramHTTP(t, func(r *http.Request) (string, int) {
		if r.URL.Host == "api.github.com" || r.URL.Host == "github.com" {
			return "unavailable", http.StatusServiceUnavailable
		}
		if r.URL.Path != "/v1.8.0/tla2tools.jar" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		return string(formalJar(t, "tla")), http.StatusOK
	})
	tool, _ := formalDefinition("tla")
	for _, spec := range []string{"", "1", "1.8"} {
		if _, err := tool.Install(t.Context(), spec, t.TempDir(), "https://mirror.invalid", InstallOptions{}); err == nil {
			t.Fatalf("unexpected success for %q", spec)
		}
	}
	for _, spec := range []string{"v1.8.0", "1.8.0"} {
		if _, err := tool.Install(t.Context(), spec, t.TempDir(), "https://mirror.invalid", InstallOptions{}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBinaryCancellationBeforePublication(t *testing.T) {
	home := t.TempDir()
	candidate := filepath.Join(home, "candidates", "fixture", "1")
	cache := filepath.Join(home, "cache", "fixture", "1", "binary")
	for _, dir := range []string{candidate, filepath.Dir(cache)} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(candidate, "binary"), []byte("old"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cache, []byte("new"), 0755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err := installBinaryTool(ctx, BinaryInstallConfig{
		ToolName: "fixture", NormalizedVer: "1", DoguHome: home, TargetBin: "binary", CacheFileName: "binary",
		Opts: InstallOptions{Force: true},
		PostInstall: func(*InstallResult) error {
			cancel()
			return nil
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(candidate, "binary"))
	if err != nil || string(data) != "old" {
		t.Fatal(fmt.Errorf("previous candidate: %q, %v", strings.TrimSpace(string(data)), err))
	}
}
