package tools

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestRefreshPublicationFailureRestoresCandidateAndCache(t *testing.T) {
	for _, kind := range []string{"archive", "binary"} {
		for _, failure := range []string{"candidate", "cache", "completion"} {
			t.Run(kind+"/"+failure, func(t *testing.T) {
				home := t.TempDir()
				name := "fixture"
				asset := "fixture.bin"
				body := "new"
				if kind == "archive" {
					asset = "fixture.tar.gz"
					body = formalArchive(t, "bin/tool")
				}
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					_, _ = w.Write([]byte(body))
				}))
				defer server.Close()
				dest := filepath.Join(home, "candidates", name, "1")
				cache := filepath.Join(home, "cache", name, "1", asset)
				for _, dir := range []string{dest, filepath.Dir(cache)} {
					if err := os.MkdirAll(dir, 0755); err != nil {
						t.Fatal(err)
					}
				}
				old := filepath.Join(dest, "old")
				for path, content := range map[string]string{old: "old candidate", cache: "old cache"} {
					if err := os.WriteFile(path, []byte(content), 0644); err != nil {
						t.Fatal(err)
					}
				}
				post := func(result *InstallResult) error {
					if failure == "candidate" {
						return os.RemoveAll(result.InstallDir)
					}
					if failure == "completion" {
						return os.Mkdir(filepath.Join(result.InstallDir, ".dogu-complete"), 0755)
					}
					matches, err := filepath.Glob(filepath.Join(filepath.Dir(cache), ".dogu-refresh-*", asset))
					if err != nil || len(matches) != 1 {
						t.Fatalf("staged cache: %v, %v", matches, err)
					}
					return os.Remove(matches[0])
				}
				var err error
				if kind == "archive" {
					_, err = installArchiveTool(t.Context(), ArchiveInstallConfig{
						ToolName: name, NormalizedVer: "1", DoguHome: home, DownloadURL: server.URL,
						FileName: asset, Opts: InstallOptions{Force: true}, RefreshCache: true, PostInstall: post,
					})
				} else {
					_, err = installBinaryTool(t.Context(), BinaryInstallConfig{
						ToolName: name, NormalizedVer: "1", DoguHome: home, DownloadURL: server.URL,
						CacheFileName: asset, TargetBin: asset, Opts: InstallOptions{Force: true},
						RefreshCache: true, PostInstall: post,
					})
				}
				if err == nil {
					t.Fatal("expected publication failure")
				}
				for path, want := range map[string]string{old: "old candidate", cache: "old cache"} {
					if data, err := os.ReadFile(path); err != nil || string(data) != want {
						t.Fatalf("previous file %s: %q, %v", path, data, err)
					}
				}
			})
		}
	}
}

func TestCanceledRefreshValidationPreservesCache(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("new"))
	}))
	defer server.Close()
	home := t.TempDir()
	cache := filepath.Join(home, "cache", "fixture", "1", "fixture.tar.gz")
	if err := os.MkdirAll(filepath.Dir(cache), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cache, []byte("previous"), 0644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := installArchiveTool(ctx, ArchiveInstallConfig{
		ToolName: "fixture", NormalizedVer: "1", DoguHome: home,
		DownloadURL: server.URL, FileName: "fixture.tar.gz", RefreshCache: true,
		ValidateArchive: func(ctx context.Context, _ string) error {
			cancel()
			return ctx.Err()
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation: %v", err)
	}
	if data, err := os.ReadFile(cache); err != nil || string(data) != "previous" {
		t.Fatalf("old cache changed: %q, %v", data, err)
	}
}
