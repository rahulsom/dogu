package tools

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func installerFixtureURL(t *testing.T, script string) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(script))
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func formalJar(t *testing.T, name string) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	classNames := []string{"tool/Tool.class"}
	if name == "tla" {
		classNames = []string{"tlc2/TLC.class", "tla2sany/SANY.class"}
	} else {
		manifest, err := writer.Create("META-INF/MANIFEST.MF")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := manifest.Write([]byte("Manifest-Version: 1.0\r\nMain-Class: tool.Tool\r\n\r\n")); err != nil {
			t.Fatal(err)
		}
	}
	for _, className := range classNames {
		file, err := writer.Create(className)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte("fixture")); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func formalArchive(t *testing.T, name string) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	payload := []byte("#!/bin/sh\nexit 0\n")
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0755, Size: int64(len(payload))}); err != nil {
		t.Fatal(err)
	}

	if _, err := tw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestFormalAssetPlatforms(t *testing.T) {
	for _, tc := range []struct{ os, arch, want string }{
		{"linux", "amd64", "allium-x86_64-unknown-linux-gnu.tar.gz"},
		{"linux", "arm64", "allium-aarch64-unknown-linux-gnu.tar.gz"},
		{"darwin", "arm64", "allium-aarch64-apple-darwin.tar.gz"},
		{"darwin", "amd64", "allium-x86_64-apple-darwin.tar.gz"},
		{"windows", "amd64", "allium-x86_64-pc-windows-msvc.zip"},
	} {
		got, err := alliumAsset(tc.os, tc.arch)
		if err != nil || got != tc.want {
			t.Fatalf("%s/%s: %s %v", tc.os, tc.arch, got, err)
		}
	}
	if _, err := alliumAsset("windows", "arm64"); err == nil {
		t.Fatal("unsupported allium host accepted")
	}
	for _, tc := range []struct {
		asset, version, os, arch string
		want                     bool
	}{
		{"tlaps-1.5.0-x86_64-linux-gnu-inst.bin", "1.5.0", "linux", "amd64", true},
		{"tlaps-1.4.5-x86_64-linux-gnu-inst.bin", "1.4.5", "linux", "amd64", true},
		{"tlapm-1.6.0-pre-aarch64-linux-gnu.tar.gz", "1.6.0-pre", "linux", "arm64", true},
		{"tlapm-1.6.0-pre-arm64-darwin.tar.gz", "1.6.0-pre", "darwin", "arm64", true},
		{"tlapm-1.6.0-pre-x86_64-linux-gnu.tar.gz", "1.6.0-pre", "darwin", "amd64", false},
	} {
		if got := tlapsAssetMatches(tc.asset, tc.version, tc.os, tc.arch); got != tc.want {
			t.Fatalf("%+v: %v", tc, got)
		}
	}
}

func TestTLAPSLegacyVersionDiscovery(t *testing.T) {
	diagramHTTP(t, func(r *http.Request) (string, int) {
		if r.URL.Host == "api.github.com" {
			return `[{"tag_name":"v1.4.5","assets":[{"name":"tlaps-1.4.5-x86_64-linux-gnu-inst.bin"}]},{"tag_name":"v1.3.0","assets":[{"name":"tlaps-1.3.0-x86_64-linux-gnu-install"}]}]`, 200
		}
		if r.URL.Path != "/v1.4.5/tlaps-1.4.5-x86_64-linux-gnu-inst.bin" {
			t.Errorf("unexpected legacy installer URL: %s", r.URL)
		}
		return "#!/bin/sh\nmkdir -p \"$2/bin\"\nprintf legacy > \"$2/bin/tlapm\"\nchmod +x \"$2/bin/tlapm\"\n", 200
	})
	versions, err := ListVersions(t.Context(), "tlaps", "")
	if err != nil || !reflect.DeepEqual(versions, []string{"1.4.5"}) {
		t.Fatalf("versions %v: %v", versions, err)
	}
	if runtime.GOOS == "linux" && runtime.GOARCH == "amd64" {
		result, err := (tlapsTool{}).Install(t.Context(), "1.4.5", t.TempDir(), "https://mirror.invalid", InstallOptions{})
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(result.InstallDir, "bin", "tlapm"))
		if err != nil || string(data) != "legacy" {
			t.Fatalf("legacy installation: %q, %v", data, err)
		}
	}
}

func TestAlliumInstallation(t *testing.T) {
	tool, _ := formalDefinition("allium")
	asset, err := alliumAsset(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Skip(err)
	}
	binary := "allium"
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	payload := []byte("tool executable\n")
	archive := string(definitionArchive(t, asset, binary, payload))
	diagramHTTP(t, func(r *http.Request) (string, int) {
		if r.URL.Host == "api.github.com" {
			if strings.Contains(r.URL.RawQuery, "page=2") {
				return `[]`, 200
			}
			return `[{"tag_name":"v3.10.0","assets":[{}]}]`, 200
		}
		if r.URL.Path != "/v3.10.0/"+asset {
			t.Errorf("unexpected URL: %s", r.URL)
		}
		return archive, 200
	})
	home := t.TempDir()
	result, err := tool.Install(t.Context(), "", home, "https://mirror.invalid", InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if result.NormalizedVer != "3.10.0" {
		t.Fatal(result.NormalizedVer)
	}
	if got, err := os.ReadFile(filepath.Join(result.BinDirs[0], binary)); err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("installed executable: %q, %v", got, err)
	}
	reused, err := tool.Install(t.Context(), "3", home, "", InstallOptions{})
	if err != nil || !reflect.DeepEqual(reused.BinDirs, result.BinDirs) {
		t.Fatalf("reuse: %+v %v", reused, err)
	}
	if err := os.Remove(filepath.Join(result.InstallDir, binary)); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Install(t.Context(), "3", home, "https://mirror.invalid", InstallOptions{Force: true}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(result.BinDirs[0], binary)); err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("forced executable: %q, %v", got, err)
	}
}

func TestAlliumInvalidArchiveRetry(t *testing.T) {
	asset, err := alliumAsset(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Skip(err)
	}
	binary := "allium"
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	archive := string(definitionArchive(t, asset, "wrong", []byte("invalid")))
	diagramHTTP(t, func(r *http.Request) (string, int) {
		if r.URL.Host == "api.github.com" {
			if strings.Contains(r.URL.RawQuery, "page=2") {
				return `[]`, 200
			}
			return `[{"tag_name":"v3.10.0","assets":[{}]}]`, 200
		}
		return archive, 200
	})
	home := t.TempDir()
	tool, _ := formalDefinition("allium")
	if _, err := tool.Install(t.Context(), "3", home, "https://mirror.invalid", InstallOptions{}); err == nil {
		t.Fatal("expected invalid archive error")
	}
	if _, err := os.Stat(filepath.Join(home, "cache", "allium", "3.10.0", asset)); !os.IsNotExist(err) {
		t.Fatalf("invalid archive remains cached: %v", err)
	}
	archive = string(definitionArchive(t, asset, binary, []byte("valid")))
	if _, err := tool.Install(t.Context(), "3", home, "https://mirror.invalid", InstallOptions{Force: true}); err != nil {
		t.Fatal(err)
	}
}

func TestAlliumWindowsZipInstallation(t *testing.T) {
	const asset = "allium-x86_64-pc-windows-msvc.zip"
	payload := []byte("windows executable")
	archive := string(definitionArchive(t, asset, "wrong.exe", payload))
	diagramHTTP(t, func(r *http.Request) (string, int) {
		if r.URL.Host == "api.github.com" {
			if strings.Contains(r.URL.RawQuery, "page=2") {
				return `[]`, 200
			}
			return `[{"tag_name":"v3.10.0","assets":[{}]}]`, 200
		}
		if r.URL.Path != "/v3.10.0/"+asset {
			t.Errorf("unexpected URL: %s", r.URL)
		}
		return archive, 200
	})
	home := t.TempDir()
	tool, _ := formalDefinition("allium")
	install := func(opts InstallOptions) (*InstallResult, error) {
		return tool.install(t.Context(), "3", home, "https://mirror.invalid", opts, "windows", "amd64")
	}
	if _, err := install(InstallOptions{}); err == nil {
		t.Fatal("expected invalid archive error")
	}
	archive = string(definitionArchive(t, asset, "allium.exe", payload))
	fresh, err := install(InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(fresh.BinDirs[0], "allium.exe")
	if got, err := os.ReadFile(binary); err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("installed executable: %q, %v", got, err)
	}
	reused, err := install(InstallOptions{Offline: true})
	if err != nil || !reflect.DeepEqual(fresh, reused) {
		t.Fatalf("reuse: %+v, %v", reused, err)
	}
	if err := os.Remove(binary); err != nil {
		t.Fatal(err)
	}
	if _, err := install(InstallOptions{Force: true}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(binary); err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("forced executable: %q, %v", got, err)
	}
}

func TestAlliumRejectsSymlinkArchive(t *testing.T) {
	if _, err := alliumAsset(runtime.GOOS, runtime.GOARCH); err != nil {
		t.Skip(err)
	}
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("tar symlink fixture")
	}
	home := t.TempDir()
	target := filepath.Join(home, "private")
	if err := os.WriteFile(target, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "allium", Typeflag: tar.TypeSymlink, Linkname: target}); err != nil {
		t.Fatal(err)
	}
	if err := tw.WriteHeader(&tar.Header{Name: "allium", Typeflag: tar.TypeReg, Mode: 0755, Size: 7}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte("replace")); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	diagramHTTP(t, func(r *http.Request) (string, int) {
		if r.URL.Host == "api.github.com" {
			if strings.Contains(r.URL.RawQuery, "page=2") {
				return `[]`, 200
			}
			return `[{"tag_name":"v3.10.0","assets":[{}]}]`, 200
		}
		return buf.String(), 200
	})
	tool, _ := formalDefinition("allium")
	if _, err := tool.Install(t.Context(), "3", home, "https://mirror.invalid", InstallOptions{}); err == nil {
		t.Fatal("expected symlink rejection")
	}
	asset, err := alliumAsset(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(home, "cache", "allium", "3.10.0", asset)
	if err := os.MkdirAll(filepath.Dir(cache), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cache, buf.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Install(t.Context(), "3", home, "https://mirror.invalid", InstallOptions{}); err == nil {
		t.Fatal("expected cached symlink rejection")
	}
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Fatalf("invalid archive remains cached: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "private" {
		t.Fatalf("private file modified: %q, %v", got, err)
	}
	info, err := os.Stat(target)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("private file mode changed: %v, %v", info, err)
	}
}

func TestTLAPSInstallation(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("Linux x86-64 fixture")
	}
	release := `[{"tag_name":"202210041448","assets":[{"name":"tlaps-1.5.0-x86_64-linux-gnu-inst.bin"}]},{"tag_name":"1.6.0-pre","assets":[{"name":"tlapm-1.6.0-pre-x86_64-linux-gnu.tar.gz"}]}]`
	archive := formalArchive(t, "tlapm/bin/tlapm")
	installer := "#!/bin/sh\n[ \"$1\" = -d ] || exit 1\nmkdir -p \"$2/bin\"\nprintf '#!/bin/sh\\nexit 0\\n' > \"$2/bin/tlapm\"\nchmod +x \"$2/bin/tlapm\"\n"
	diagramHTTP(t, func(r *http.Request) (string, int) {
		if r.URL.Host == "api.github.com" {
			return release, 200
		}
		if strings.HasSuffix(r.URL.Path, ".tar.gz") {
			return archive, 200
		}
		if strings.HasSuffix(r.URL.Path, ".bin") {
			return installer, 200
		}
		return "", 404
	})
	versions, err := ListVersions(t.Context(), "tlaps", "")
	if err != nil || !reflect.DeepEqual(versions, []string{"1.6.0-pre", "1.5.0"}) {
		t.Fatalf("versions %v: %v", versions, err)
	}
	tool := tlapsTool{}
	home := t.TempDir()
	stable, err := tool.Install(t.Context(), "", home, "https://mirror.invalid", InstallOptions{})
	if err != nil || stable.NormalizedVer != "1.5.0" {
		t.Fatalf("stable: %+v %v", stable, err)
	}
	pre, err := tool.Install(t.Context(), "1.6.0-pre", home, "https://mirror.invalid", InstallOptions{})
	if err != nil || pre.NormalizedVer != "1.6.0-pre" {
		t.Fatalf("prerelease: %+v %v", pre, err)
	}
	if err := exec.Command(filepath.Join(pre.BinDirs[0], "tlapm")).Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Install(t.Context(), "1.5", home, "", InstallOptions{Offline: true}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(stable.InstallDir, "bin", "tlapm")); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Install(t.Context(), "1.5", home, "https://mirror.invalid", InstallOptions{Force: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(stable.InstallDir, "bin", "tlapm")); err != nil {
		t.Fatal(err)
	}
}

func TestTLAPSInstallerFailureCleanup(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("Linux x86-64 fixture")
	}
	diagramHTTP(t, func(r *http.Request) (string, int) {
		if r.URL.Host == "api.github.com" {
			return `[{"tag_name":"202210041448","assets":[{"name":"tlaps-1.5.0-x86_64-linux-gnu-inst.bin"}]}]`, 200
		}
		return "#!/bin/sh\nexit 1\n", 200
	})
	home := t.TempDir()
	if _, err := (tlapsTool{}).Install(t.Context(), "1.5", home, "https://mirror.invalid", InstallOptions{}); err == nil {
		t.Fatal("expected installer failure")
	}
	if _, err := os.Stat(filepath.Join(home, "candidates", "tlaps", "1.5.0")); !os.IsNotExist(err) {
		t.Fatalf("failed candidate remains: %v", err)
	}
	if _, err := installTLAPSStable(t.Context(), "1.5", "1.5.0", filepath.Join(home, "unsafe path"), "", "", InstallOptions{}); err == nil {
		t.Fatal("expected unsafe path rejection")
	}
}

func TestTLAPSForceFailureRestoresCandidate(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("Linux x86-64 fixture")
	}
	for _, cancelled := range []bool{false, true} {
		name := "failure"
		if cancelled {
			name = "cancellation"
		}
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			dest := filepath.Join(home, "candidates", "tlaps", "1.5.0")
			if err := os.MkdirAll(filepath.Join(dest, "bin"), 0755); err != nil {
				t.Fatal(err)
			}
			old := filepath.Join(dest, "bin", "tlapm")
			if err := os.WriteFile(old, []byte("previous"), 0755); err != nil {
				t.Fatal(err)
			}
			cache := filepath.Join(home, "cache", "tlaps", "1.5.0", "installer.bin")
			if err := os.MkdirAll(filepath.Dir(cache), 0755); err != nil {
				t.Fatal(err)
			}
			script := "#!/bin/sh\nexit 1\n"
			ready := filepath.Join(home, "ready")
			written := filepath.Join(home, "child-wrote")
			if cancelled {
				script = "#!/bin/sh\n(sleep 1; echo leaked > \"" + written + "\") &\n: > \"" + ready + "\"\nwait\n"
			}
			if err := os.WriteFile(cache, []byte(script), 0755); err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			if cancelled {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 10*time.Second)
				defer cancel()
				go func() {
					for {
						if _, err := os.Stat(ready); err == nil {
							cancel()
							return
						}
						select {
						case <-ctx.Done():
							return
						case <-time.After(10 * time.Millisecond):
						}
					}
				}()
			}
			if _, err := installTLAPSStable(ctx, "1.5", "1.5.0", home, installerFixtureURL(t, script), "installer.bin", InstallOptions{Force: true}); err == nil {
				t.Fatal("expected installer failure")
			}
			if cancelled {
				if _, err := os.Stat(ready); err != nil {
					t.Fatal("installer did not start before cancellation")
				}
				if _, err := os.Stat(cache); err != nil {
					t.Fatalf("cancelled installer removed from cache: %v", err)
				}
				time.Sleep(1200 * time.Millisecond)
				if _, err := os.Stat(written); !os.IsNotExist(err) {
					t.Fatalf("installer child survived cancellation: %v", err)
				}
			}
			got, err := os.ReadFile(old)
			if err != nil || string(got) != "previous" {
				t.Fatalf("previous candidate not restored: %q, %v", got, err)
			}
			if _, err := (tlapsTool{}).Install(t.Context(), "1.5", home, "", InstallOptions{Offline: true}); err != nil {
				t.Fatalf("restored candidate not reusable: %v", err)
			}
		})
	}
}

func TestTLAPSInstallerCacheRecovery(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("Linux x86-64 fixture")
	}
	for _, tc := range []struct {
		name, payload string
		evict         bool
	}{
		{"unexecutable", "not an executable", true},
		{"missing tool", "#!/bin/sh\nexit 0\n", true},
		{"non-executable tool", "#!/bin/sh\nmkdir -p \"$2/bin\"\nprintf invalid > \"$2/bin/tlapm\"\n", true},
		{"build failure", "#!/bin/sh\nexit 1\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := tc.payload
			diagramHTTP(t, func(r *http.Request) (string, int) {
				if r.URL.Host == "api.github.com" {
					return `[{"tag_name":"202210041448","assets":[{"name":"tlaps-1.5.0-x86_64-linux-gnu-inst.bin"}]}]`, 200
				}
				return payload, 200
			})
			home := t.TempDir()
			tool := tlapsTool{}
			if _, err := tool.Install(t.Context(), "1.5", home, "https://mirror.invalid", InstallOptions{}); err == nil {
				t.Fatal("expected installer error")
			}
			cache := filepath.Join(home, "cache", "tlaps", "1.5.0", "tlaps-1.5.0-x86_64-linux-gnu-inst.bin")
			_, err := os.Stat(cache)
			if tc.evict != os.IsNotExist(err) {
				t.Fatalf("cache eviction = %t, stat error %v", tc.evict, err)
			}
			if tc.evict {
				payload = "#!/bin/sh\nmkdir -p \"$2/bin\"\nprintf valid > \"$2/bin/tlapm\"\nchmod +x \"$2/bin/tlapm\"\n"
				if _, err := tool.Install(t.Context(), "1.5", home, "https://mirror.invalid", InstallOptions{Force: true}); err != nil {
					t.Fatalf("retry failed: %v", err)
				}
			}
		})
	}
}

func TestTLAPSArchiveRejectsUnsafeEntries(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("Linux x86-64 fixture")
	}
	for _, entry := range []struct {
		name, link string
		kind       byte
	}{
		{"tlapm/bin", "/outside", tar.TypeSymlink},
		{"tlapm/bin/tlapm", "/outside", tar.TypeLink},
		{"../outside", "", tar.TypeReg},
	} {
		t.Run(entry.name, func(t *testing.T) {
			home := t.TempDir()
			outside := filepath.Join(home, "outside")
			if err := os.WriteFile(outside, []byte("safe"), 0600); err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			gz := gzip.NewWriter(&buf)
			tw := tar.NewWriter(gz)
			link := entry.link
			if link != "" {
				link = home
			}
			if err := tw.WriteHeader(&tar.Header{Name: entry.name, Typeflag: entry.kind, Linkname: link, Mode: 0755}); err != nil {
				t.Fatal(err)
			}
			if err := tw.Close(); err != nil {
				t.Fatal(err)
			}
			if err := gz.Close(); err != nil {
				t.Fatal(err)
			}
			diagramHTTP(t, func(r *http.Request) (string, int) {
				if r.URL.Host == "api.github.com" {
					return `[{"tag_name":"1.6.0-pre","assets":[{"name":"tlapm-1.6.0-pre-x86_64-linux-gnu.tar.gz"}]}]`, 200
				}
				return buf.String(), 200
			})
			if _, err := (tlapsTool{}).Install(t.Context(), "1.6.0-pre", home, "https://mirror.invalid", InstallOptions{}); err == nil {
				t.Fatal("unsafe archive accepted")
			}
			data, err := os.ReadFile(outside)
			if err != nil || string(data) != "safe" {
				t.Fatalf("outside file changed: %q, %v", data, err)
			}
			cache := filepath.Join(home, "cache", "tlaps", "1.6.0-pre", "tlapm-1.6.0-pre-x86_64-linux-gnu.tar.gz")
			if _, err := os.Stat(cache); !os.IsNotExist(err) {
				t.Fatalf("unsafe archive remains cached: %v", err)
			}
		})
	}
}

func TestTLAPSArchiveRejectsNonExecutable(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("Linux x86-64 fixture")
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "tlapm/bin/tlapm", Mode: 0644, Size: 1}); err != nil {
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
	diagramHTTP(t, func(r *http.Request) (string, int) {
		if r.URL.Host == "api.github.com" {
			return `[{"tag_name":"1.6.0-pre","assets":[{"name":"tlapm-1.6.0-pre-x86_64-linux-gnu.tar.gz"}]}]`, 200
		}
		return buf.String(), 200
	})
	home := t.TempDir()
	if _, err := (tlapsTool{}).Install(t.Context(), "1.6.0-pre", home, "https://mirror.invalid", InstallOptions{}); err == nil {
		t.Fatal("non-executable tlapm accepted")
	}
	if _, err := os.Stat(filepath.Join(home, "candidates", "tlaps", "1.6.0-pre")); !os.IsNotExist(err) {
		t.Fatalf("invalid candidate remains: %v", err)
	}
}

func TestTLARollingRelease(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("POSIX launchers")
	}
	diagramHTTP(t, func(r *http.Request) (string, int) {
		if r.URL.Host == "api.github.com" {
			if strings.Contains(r.URL.RawQuery, "page=2") {
				return `[]`, 200
			}
			return `[{"tag_name":"rolling","assets":[{}]},{"tag_name":"v1.8.0","assets":[{}]}]`, 200
		}
		if r.URL.Path != "/rolling/tla2tools.jar" {
			t.Errorf("unexpected URL: %s", r.URL)
		}
		return string(formalJar(t, "tla")), 200
	})
	tool, _ := formalDefinition("tla")
	home := t.TempDir()
	result, err := tool.Install(t.Context(), "rolling", home, "https://mirror.invalid", InstallOptions{})
	if err != nil || result.NormalizedVer != "rolling" {
		t.Fatalf("rolling installation: %+v, %v", result, err)
	}
	if _, err := tool.Install(t.Context(), "rolling", home, "", InstallOptions{Offline: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Install(t.Context(), "", home, "", InstallOptions{Offline: true}); err == nil {
		t.Fatal("rolling snapshot reused without prereleases")
	}
	if _, err := tool.Install(t.Context(), "", home, "", InstallOptions{Offline: true, IncludePrerelease: true}); err != nil {
		t.Fatal(err)
	}
}

func TestFormalArchiveFailureCleanup(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("Linux x86-64 fixtures")
	}
	invalidArchive := formalArchive(t, "not-the-tool")
	validArchive := ""
	diagramHTTP(t, func(r *http.Request) (string, int) {
		if r.URL.Host == "api.github.com" {
			if strings.Contains(r.URL.Path, "/tlapm/") {
				return `[{"tag_name":"1.6.0-pre","assets":[{"name":"tlapm-1.6.0-pre-x86_64-linux-gnu.tar.gz"}]}]`, 200
			}
			if strings.Contains(r.URL.RawQuery, "page=2") {
				return `[]`, 200
			}
			return `[{"tag_name":"v3.10.0","assets":[{}]}]`, 200
		}
		if validArchive != "" {
			return validArchive, 200
		}
		return invalidArchive, 200
	})
	allium, _ := formalDefinition("allium")
	for _, tc := range []struct {
		tool    Tool
		spec    string
		version string
	}{
		{allium, "3", "3.10.0"},
		{tlapsTool{}, "1.6.0-pre", "1.6.0-pre"},
	} {
		t.Run(tc.tool.Name(), func(t *testing.T) {
			home := t.TempDir()
			if _, err := tc.tool.Install(t.Context(), tc.spec, home, "https://mirror.invalid", InstallOptions{}); err == nil {
				t.Fatal("expected invalid archive error")
			}
			if _, err := os.Stat(filepath.Join(home, "candidates", tc.tool.Name(), tc.version)); !os.IsNotExist(err) {
				t.Fatalf("failed candidate remains: %v", err)
			}
			binary := "allium"
			if tc.tool.Name() == "tlaps" {
				binary = "tlapm/bin/tlapm"
			}
			validArchive = formalArchive(t, binary)
			if _, err := tc.tool.Install(t.Context(), tc.spec, home, "https://mirror.invalid", InstallOptions{Force: true}); err != nil {
				t.Fatalf("retry with corrected archive failed: %v", err)
			}
			validArchive = ""
		})
	}
}

func TestFormalInvalidJarCacheRecovery(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("POSIX launchers")
	}
	valid := ""
	diagramHTTP(t, func(r *http.Request) (string, int) {
		if r.URL.Host == "api.github.com" {
			if strings.Contains(r.URL.RawQuery, "page=2") {
				return `[]`, 200
			}
			return `[{"tag_name":"v1.8.0","assets":[{}]}]`, 200
		}
		if valid != "" {
			return valid, 200
		}
		return "<html>not a jar</html>", 200
	})
	tool, _ := formalDefinition("tla")
	home := t.TempDir()
	if _, err := tool.Install(t.Context(), "1.8", home, "https://mirror.invalid", InstallOptions{}); err == nil {
		t.Fatal("expected invalid JAR error")
	}
	cache := filepath.Join(home, "cache", "tla", "1.8.0", "tla2tools.jar")
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Fatalf("invalid JAR remains cached: %v", err)
	}
	valid = string(formalJar(t, "tla"))
	if _, err := tool.Install(t.Context(), "1.8", home, "https://mirror.invalid", InstallOptions{Force: true}); err != nil {
		t.Fatal(err)
	}
}

func TestFormalJarInstallation(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("POSIX launchers")
	}
	for _, name := range []string{"tla", "alloy"} {
		t.Run(name, func(t *testing.T) {
			tool, _ := formalDefinition(name)
			requests := 0
			diagramHTTP(t, func(r *http.Request) (string, int) {
				requests++
				if r.URL.Host == "api.github.com" {
					if strings.Contains(r.URL.RawQuery, "page=2") {
						return `[]`, 200
					}
					return `[{"tag_name":"v1.2.3","assets":[{}]},{"tag_name":"v1.3.0","assets":[{}]}]`, 200
				}
				if r.URL.Path != "/v1.3.0/"+tool.asset {
					t.Errorf("unexpected download: %s", r.URL)
				}
				return string(formalJar(t, name)), 200
			})
			home := t.TempDir()
			versions, err := ListVersions(t.Context(), name, "")
			if err != nil || !reflect.DeepEqual(versions, []string{"v1.3.0", "v1.2.3"}) {
				t.Fatalf("versions %v: %v", versions, err)
			}
			result, err := tool.Install(t.Context(), "1", home, "https://mirror.invalid", InstallOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if result.NormalizedVer != "1.3.0" {
				t.Fatal(result.NormalizedVer)
			}
			bin := t.TempDir()
			log := filepath.Join(bin, "args")
			if err := os.WriteFile(filepath.Join(bin, "java"), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$FORMAL_LOG\"\n"), 0755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("FORMAL_LOG", log)
			t.Setenv("CLASSPATH", "")
			commands := map[string]string{"alloy": "-jar\n" + filepath.Join(result.InstallDir, tool.asset) + "\n--help\n"}
			if name == "tla" {
				commands = map[string]string{
					"tlc":  "-cp\n" + filepath.Join(result.InstallDir, tool.asset) + ":.\ntlc2.TLC\n--help\n",
					"sany": "-cp\n" + filepath.Join(result.InstallDir, tool.asset) + ":.\ntla2sany.SANY\n--help\n",
				}
			}
			for command, want := range commands {
				if output, err := exec.Command(filepath.Join(result.BinDirs[0], command), "--help").CombinedOutput(); err != nil {
					t.Fatalf("%s: %v: %s", command, err, output)
				}
				got, err := os.ReadFile(log)
				if err != nil || string(got) != want {
					t.Fatalf("%s arguments %q, want %q: %v", command, got, want, err)
				}
			}
			if name == "tla" {
				t.Setenv("CLASSPATH", "/project/classes")
				if output, err := exec.Command(filepath.Join(result.BinDirs[0], "tlc"), "--help").CombinedOutput(); err != nil {
					t.Fatalf("tlc: %v: %s", err, output)
				}
				got, err := os.ReadFile(log)
				want := "-cp\n" + filepath.Join(result.InstallDir, tool.asset) + ":/project/classes\ntlc2.TLC\n--help\n"
				if err != nil || string(got) != want {
					t.Fatalf("tlc inherited classpath %q, want %q: %v", got, want, err)
				}
			}
			before := requests
			reused, err := tool.Install(t.Context(), "1", home, "", InstallOptions{})
			if err != nil || requests != before || !reflect.DeepEqual(result.EnvVars, reused.EnvVars) || !reflect.DeepEqual(result.BinDirs, reused.BinDirs) {
				t.Fatalf("reuse: %+v, %v", reused, err)
			}
			if err := os.Remove(filepath.Join(result.InstallDir, tool.asset)); err != nil {
				t.Fatal(err)
			}
			if _, err := tool.Install(t.Context(), "1", home, "https://mirror.invalid", InstallOptions{Force: true}); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(result.InstallDir, tool.asset)); err != nil {
				t.Fatal(fmt.Errorf("forced installation did not restore jar: %w", err))
			}
		})
	}
}

func TestArchiveCancellationKeepsCache(t *testing.T) {
	home := t.TempDir()
	cache := filepath.Join(home, "cache", "fixture", "1", "fixture.tar.gz")
	if err := os.MkdirAll(filepath.Dir(cache), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cache, []byte("cached"), 0644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err := installArchiveTool(ctx, ArchiveInstallConfig{
		ToolName: "fixture", NormalizedVer: "1", DoguHome: home,
		DownloadURL: "https://example.test/fixture.tar.gz", FileName: "fixture.tar.gz",
		ValidateArchive: func(ctx context.Context, _ string) error {
			cancel()
			return ctx.Err()
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	if data, err := os.ReadFile(cache); err != nil || string(data) != "cached" {
		t.Fatalf("cache not preserved: %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(home, "candidates", "fixture", "1")); !os.IsNotExist(err) {
		t.Fatalf("candidate published: %v", err)
	}
}

func TestTLAJarRequiresBothTools(t *testing.T) {
	for _, class := range []string{"tlc2/TLC.class", "tla2sany/SANY.class"} {
		t.Run(class, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "partial.jar")
			file, err := os.Create(path)
			if err != nil {
				t.Fatal(err)
			}

			archive := zip.NewWriter(file)
			if _, err := archive.Create(class); err != nil {
				t.Fatal(err)
			}
			if err := archive.Close(); err != nil {
				t.Fatal(err)
			}
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}
			if err := validateFormalJar(t.Context(), path, "tla"); err == nil {
				t.Fatal("accepted partial TLA+ JAR")
			}
		})
	}
}
