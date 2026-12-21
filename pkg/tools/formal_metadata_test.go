package tools

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFormalBuildMetadataIdentity(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("POSIX launchers")
	}
	for _, discovery := range []bool{true, false} {
		name := "fallback"
		if discovery {
			name = "discovery"
		}
		t.Run(name, func(t *testing.T) {
			payload := formalJar(t, "tla")
			downloads := map[string]int{}
			diagramHTTP(t, func(r *http.Request) (string, int) {
				if r.URL.Host == "mirror.invalid" {
					downloads[r.URL.Path]++
					if strings.Contains(r.URL.Path, "build.3") || strings.Contains(r.URL.Path, "1.8.1") {
						return "not found", http.StatusNotFound
					}
					return string(payload), http.StatusOK
				}
				if discovery && r.URL.Host == "api.github.com" {
					return `[{"tag_name":"v1.8.1-rc1","assets":[{}]},{"tag_name":"v1.8.0+build.2","assets":[{}]},{"tag_name":"v1.8.0-rc1+build.1","assets":[{}]},{"tag_name":"v1.8.0+build.1","assets":[{}]},{"tag_name":"v1.8.0","assets":[{}]}]`, http.StatusOK
				}
				return "unavailable", http.StatusServiceUnavailable
			})
			tool, _ := formalDefinition("tla")
			home := t.TempDir()
			for _, spec := range []string{"v1.8.0", "v1.8.0+build.1", "v1.8.0+build.2", "v1.8.0-rc1+build.1"} {
				version := strings.TrimPrefix(spec, "v")
				result, err := tool.Install(t.Context(), spec, home, "https://mirror.invalid", InstallOptions{})
				if err != nil {
					t.Fatal(err)
				}
				if result.NormalizedVer != version || result.InstallDir != filepath.Join(home, "candidates", "tla", version) {
					t.Fatalf("unexpected result for %s: %+v", spec, result)
				}
				if _, err := os.Stat(filepath.Join(home, "cache", "tla", version, "tla2tools.jar")); err != nil {
					t.Fatal(err)
				}
				reused, err := tool.Install(t.Context(), spec, home, "https://mirror.invalid", InstallOptions{Offline: true})
				if err != nil || reused.InstallDir != result.InstallDir || reused.RequestedVer != spec {
					t.Fatalf("offline reuse for %s: %+v, %v", spec, reused, err)
				}
				if downloads["/"+spec+"/tla2tools.jar"] != 1 {
					t.Fatalf("wrong download for %s: %v", spec, downloads)
				}
			}
			reused, err := tool.Install(t.Context(), "v1.8.0", home, "https://mirror.invalid", InstallOptions{Offline: true})
			if err != nil || reused.NormalizedVer != "1.8.0" {
				t.Fatalf("plain release reuse: %+v, %v", reused, err)
			}
			if discovery {
				if _, err := tool.Install(t.Context(), "rolling", home, "https://mirror.invalid", InstallOptions{}); err != nil {
					t.Fatalf("rolling fallback for incomplete discovery: %v", err)
				}
				if _, err := tool.Install(t.Context(), "v1.8.0+build.4", home, "https://mirror.invalid", InstallOptions{}); err != nil {
					t.Fatalf("exact-tag fallback for incomplete discovery: %v", err)
				}
				if _, err := tool.Install(t.Context(), "v1.8.0+build.3", home, "https://mirror.invalid", InstallOptions{}); err == nil {
					t.Fatal("selected a different build for an exact metadata spec")
				}
				missing := t.TempDir()
				if _, err := tool.Install(t.Context(), "v1.8.0+build.1", missing, "https://mirror.invalid", InstallOptions{}); err != nil {
					t.Fatal(err)
				}
				if _, err := tool.Install(t.Context(), "1.8.0", missing, "https://mirror.invalid", InstallOptions{Offline: true}); err == nil {
					t.Fatal("reused metadata build for plain release")
				}
				if _, err := tool.Install(t.Context(), "1.8.1", missing, "https://mirror.invalid", InstallOptions{IncludePrerelease: true}); err == nil {
					t.Fatal("selected another release for complete version")
				}
			}
		})
	}
}

func TestTLARejectsColonInResolvedInstallPath(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("POSIX launchers")
	}
	root := t.TempDir()
	colon := filepath.Join(root, "has:colon")
	if err := os.MkdirAll(colon, 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(colon, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	clean := filepath.Join(root, "clean")
	if err := os.MkdirAll(clean, 0755); err != nil {
		t.Fatal(err)
	}
	colonLink := filepath.Join(root, "link:colon")
	if err := os.Symlink(clean, colonLink); err != nil {
		t.Fatal(err)
	}
	tool, _ := formalDefinition("tla")
	for _, home := range []string{colon, link, colonLink} {
		if _, err := tool.Install(t.Context(), "rolling", home, "", InstallOptions{Offline: true}); err == nil || !strings.Contains(err.Error(), "colon") {
			t.Fatalf("expected colon path rejection for %s: %v", home, err)
		}
	}
	home := filepath.Join(root, "home")
	candidates := filepath.Join(home, "candidates", "tla")
	if err := os.MkdirAll(candidates, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(colon, "existing"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(colon, filepath.Join(candidates, "1.8.0")); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Install(t.Context(), "1.8.0", home, "", InstallOptions{Offline: true}); err == nil || !strings.Contains(err.Error(), "colon") {
		t.Fatalf("expected colon path rejection on reuse: %v", err)
	}
}
