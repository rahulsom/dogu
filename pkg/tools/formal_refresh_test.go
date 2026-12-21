package tools

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestFormalTarValidatorsCheckGzipFooter(t *testing.T) {
	for _, tc := range []struct {
		name     string
		entry    string
		validate func(string) error
	}{
		{"allium", "allium", func(path string) error { return validateAlliumArchive(t.Context(), path, "allium") }},
		{"tlaps", "bin/tlapm", func(path string) error { return validateTLAPSArchive(t.Context(), path) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			gz := gzip.NewWriter(&buf)
			tw := tar.NewWriter(gz)
			if err := tw.WriteHeader(&tar.Header{Name: tc.entry, Mode: 0755, Size: 1}); err != nil {
				t.Fatal(err)
			}
			if _, err := tw.Write([]byte("x")); err != nil {
				t.Fatal(err)
			}
			if err := tw.Close(); err != nil {
				t.Fatal(err)
			}
			if err := gz.Close(); err != nil {
				t.Fatal(err)
			}
			valid := buf.Bytes()
			corrupt := append([]byte(nil), valid...)
			corrupt[len(corrupt)-8] ^= 0xff
			for _, fixture := range []struct {
				name string
				data []byte
				want error
			}{
				{"valid", valid, nil},
				{"bad checksum", corrupt, gzip.ErrChecksum},
				{"truncated footer", valid[:len(valid)-1], io.ErrUnexpectedEOF},
			} {
				t.Run(fixture.name, func(t *testing.T) {
					path := filepath.Join(t.TempDir(), "archive.tar.gz")
					if err := os.WriteFile(path, fixture.data, 0600); err != nil {
						t.Fatal(err)
					}
					if err := tc.validate(path); !errors.Is(err, fixture.want) {
						t.Fatalf("validation error = %v, want %v", err, fixture.want)
					}
				})
			}
		})
	}
}

func TestForceRefreshesMutableFormalArtifacts(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("POSIX fixtures")
	}
	for _, tc := range []struct{ name, spec, tag string }{
		{"tla", "rolling", "rolling"},
		{"tla", "1.8.0", "v1.8.0"},
		{"alloy", "1.8.0", "v1.8.0"},
		{"allium", "3.10.0", "v3.10.0"},
		{"tlaps", "1.6.0-pre", "1.6.0-pre"},
	} {
		t.Run(tc.name+"/"+tc.spec, func(t *testing.T) {
			name, spec, tag := tc.name, tc.spec, tc.tag
			asset := "tla2tools.jar"
			if name == "alloy" {
				asset = "org.alloytools.alloy.dist.jar"
			}
			if name == "allium" {
				var err error
				asset, err = alliumAsset(runtime.GOOS, runtime.GOARCH)
				if err != nil {
					t.Skip(err)
				}
			}
			if name == "tlaps" {
				arch, osName := "", "linux-gnu"
				switch runtime.GOARCH {
				case "amd64":
					arch = "x86_64"
				case "arm64":
					arch = "aarch64"
				}
				if runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" {
					arch, osName = "arm64", "darwin"
				}
				asset = "tlapm-" + spec + "-" + arch + "-" + osName + ".tar.gz"
				if !tlapsAssetMatches(asset, spec, runtime.GOOS, runtime.GOARCH) {
					t.Skip("unsupported TLAPS platform")
				}
			}
			payload := func(content string) []byte {
				var buf bytes.Buffer
				if name == "tla" || name == "alloy" {
					w := zip.NewWriter(&buf)
					entries := []string{"tlc2/TLC.class", "tla2sany/SANY.class"}
					if name == "alloy" {
						manifest, err := w.Create("META-INF/MANIFEST.MF")
						if err != nil {
							t.Fatal(err)
						}
						if _, err := manifest.Write([]byte("Manifest-Version: 1.0\r\nMain-Class: tool.Tool\r\n\r\n")); err != nil {
							t.Fatal(err)
						}
						entries = []string{"tool/Tool.class"}
					}
					for _, entry := range entries {
						f, err := w.Create(entry)
						if err != nil {
							t.Fatal(err)
						}
						if _, err := f.Write([]byte(content)); err != nil {
							t.Fatal(err)
						}
					}
					if err := w.Close(); err != nil {
						t.Fatal(err)
					}
				} else {
					gz := gzip.NewWriter(&buf)
					w := tar.NewWriter(gz)
					entry := "bin/tlapm"
					if name == "allium" {
						entry = "allium"
					}
					if err := w.WriteHeader(&tar.Header{Name: entry, Mode: 0755, Size: int64(len(content))}); err != nil {
						t.Fatal(err)
					}
					if _, err := w.Write([]byte(content)); err != nil {
						t.Fatal(err)
					}
					if err := w.Close(); err != nil {
						t.Fatal(err)
					}
					if err := gz.Close(); err != nil {
						t.Fatal(err)
					}
				}
				return buf.Bytes()
			}
			download := payload("first")
			downloads := 0
			fail := false
			diagramHTTP(t, func(r *http.Request) (string, int) {
				if r.URL.Host == "api.github.com" {
					return `[{"tag_name":"` + tag + `","assets":[{"name":"` + asset + `"}]}]`, 200
				}
				downloads++
				if fail {
					return "unavailable", http.StatusServiceUnavailable
				}
				return string(download), http.StatusOK
			})
			tool, err := FindTool(name)
			if err != nil {
				t.Fatal(err)
			}
			home := t.TempDir()
			first, err := tool.Install(t.Context(), spec, home, "https://mirror.invalid", InstallOptions{})
			if err != nil {
				t.Fatal(err)
			}
			download = payload("second")
			if _, err := tool.Install(t.Context(), spec, home, "https://mirror.invalid", InstallOptions{}); err != nil || downloads != 1 {
				t.Fatalf("reuse: downloads=%d, error=%v", downloads, err)
			}
			if _, err := tool.Install(t.Context(), spec, home, "https://mirror.invalid", InstallOptions{Force: true}); err != nil || downloads != 2 {
				t.Fatalf("force refresh: downloads=%d, error=%v", downloads, err)
			}
			cache := filepath.Join(home, "cache", name, spec, asset)
			if data, err := os.ReadFile(cache); err != nil || !bytes.Equal(data, download) {
				t.Fatalf("refreshed cache: %v", err)
			}
			installed := filepath.Join(first.InstallDir, asset)
			expected := download
			if name == "tlaps" {
				installed = filepath.Join(first.InstallDir, "bin", "tlapm")
				expected = []byte("second")
			}
			if name == "allium" {
				installed = filepath.Join(first.InstallDir, "allium")
				expected = []byte("second")
			}
			if data, err := os.ReadFile(installed); err != nil || !bytes.Equal(data, expected) {
				t.Fatalf("refreshed installation: %v", err)
			}
			previous := download
			fail = true
			if _, err := tool.Install(t.Context(), spec, home, "https://mirror.invalid", InstallOptions{Force: true}); err == nil {
				t.Fatal("expected refresh failure")
			}
			if data, err := os.ReadFile(cache); err != nil || !bytes.Equal(data, download) {
				t.Fatalf("failed refresh discarded cache: %v", err)
			}
			if data, err := os.ReadFile(installed); err != nil || !bytes.Equal(data, expected) {
				t.Fatalf("failed refresh changed candidate: %v", err)
			}
			fail = false
			download = []byte("corrupt artifact")
			if name == "tlaps" {
				download = append([]byte(nil), previous...)
				download[len(download)-8] ^= 0xff
			}
			if _, err := tool.Install(t.Context(), spec, home, "https://mirror.invalid", InstallOptions{Force: true}); err == nil {
				t.Fatal("expected invalid refresh failure")
			}
			if data, err := os.ReadFile(cache); err != nil || !bytes.Equal(data, previous) {
				t.Fatalf("invalid refresh discarded cache: %v", err)
			}
			if data, err := os.ReadFile(installed); err != nil || !bytes.Equal(data, expected) {
				t.Fatalf("invalid refresh changed candidate: %v", err)
			}
		})
	}
}
