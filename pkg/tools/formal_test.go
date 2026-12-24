package tools

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func TestFormalReleaseAssets(t *testing.T) {
	for _, tc := range []struct {
		tool, tag, goos, arch, asset string
	}{
		{"tla", "v1.8.0", "linux", "arm64", "tla2tools.jar"},
		{"allium", "v3.9.0", "linux", "amd64", "allium-x86_64-unknown-linux-gnu.tar.gz"},
		{"allium", "v3.9.0", "darwin", "arm64", "allium-aarch64-apple-darwin.tar.gz"},
		{"allium", "v3.9.0", "windows", "amd64", "allium-x86_64-pc-windows-msvc.zip"},
		{"alloy", "v6.2.0", "windows", "amd64", "org.alloytools.alloy.dist.jar"},
		{"lean", "v4.37.1", "linux", "amd64", "lean-4.37.1-linux.tar.zst"},
		{"lean", "v4.37.1", "darwin", "arm64", "lean-4.37.1-darwin_aarch64.tar.zst"},
		{"lean", "v4.37.1", "windows", "amd64", "lean-4.37.1-windows.zip"},
		{"quint", "v0.35.0", "linux", "arm64", "quint-linux-arm64"},
		{"quint", "v0.35.0", "darwin", "amd64", "quint-macos-amd64"},
		{"quint", "v0.35.0", "windows", "amd64", "quint-pc-amd64.exe"},
		{"apalache", "v0.63.0", "linux", "amd64", "apalache.tgz"},
		{"apalache", "v0.63.0", "windows", "amd64", "apalache.zip"},
		{"tlaps", "1.6.0-pre", "linux", "amd64", "tlapm-1.6.0-pre-x86_64-linux-gnu.tar.gz"},
		{"tlaps", "1.6.0-pre", "linux", "arm64", "tlapm-1.6.0-pre-aarch64-linux-gnu.tar.gz"},
		{"tlaps", "1.6.0-pre", "darwin", "arm64", "tlapm-1.6.0-pre-arm64-darwin.tar.gz"},
		{"tlaps", "1.6.0-pre", "windows", "amd64", ""},
		{"lean", "v4.37.1", "windows", "arm64", ""},
	} {
		t.Run(tc.tool+"/"+tc.goos+"/"+tc.arch, func(t *testing.T) {
			provider, ok := Get(tc.tool)
			if !ok {
				t.Fatalf("missing provider %s", tc.tool)
			}
			tool := provider.(formalTool)
			if got := tool.supports(tc.goos, tc.arch); got != (tc.asset != "") {
				t.Fatalf("supports %s/%s = %v", tc.goos, tc.arch, got)
			}
			if tc.asset != "" {
				release := formalRelease{Tag: tc.tag}
				release.Assets = append(release.Assets, struct {
					Name string `json:"name"`
				}{tc.asset})
				if got := tool.assetFor(release, tc.goos, tc.arch); got != tc.asset {
					t.Errorf("asset = %q, want %q", got, tc.asset)
				}
			}
		})
	}
}

func TestFormalInstall(t *testing.T) {
	for _, tool := range formalTools {
		t.Run(tool.name, func(t *testing.T) {
			goos, arch := runtime.GOOS, runtime.GOARCH
			if !tool.supports(goos, arch) {
				t.Skip("no distribution for this host")
			}

			version, tag, spec := "1.2.3", "v1.2.3", "1.2"
			if tool.name == "tlaps" {
				version, tag, spec = "1.6.0-pre", "1.6.0-pre", "1.6.0-pre"
			}
			asset, _, binary, _, _ := tool.expand(version, goos, arch)
			if tool.name == "tlaps" && goos == "darwin" {
				asset = "tlapm-" + version + "-arm64-darwin.tar.gz"
			}
			command := tool.command
			if goos == "windows" {
				command += ".exe"
				switch tool.name {
				case "tla", "alloy", "apalache":
					command = tool.command + ".bat"
				}
			}
			payload := []byte("fixture executable")
			switch {
			case strings.HasSuffix(asset, ".jar"):
				payload = formalJarFixture(t)
			case binary == "":
				entry := "distribution/bin/" + command
				if tool.name == "allium" {
					entry = command
				}
				payload = definitionArchive(t, asset, entry, payload)
				if strings.HasSuffix(asset, ".tar.zst") {
					payload = formalZstdFixture(t, payload)
				}
			}

			var downloads atomic.Int32
			var badArchive atomic.Bool
			var refreshArchive atomic.Bool
			invalidPayload := definitionArchive(t, asset, "README", []byte("missing executable"))
			refreshed := []byte("updated release executable")
			refreshedPayload := definitionArchive(t, asset, "distribution/bin/"+command, refreshed)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/mirror/"+tag+"/"+asset {
					t.Errorf("unexpected download path: %s", r.URL.Path)
					http.NotFound(w, r)
					return
				}
				downloads.Add(1)
				if badArchive.Load() {
					_, _ = w.Write(invalidPayload)
					return
				}
				if refreshArchive.Load() {
					_, _ = w.Write(refreshedPayload)
					return
				}
				_, _ = w.Write(payload)
			}))
			defer server.Close()
			original := http.DefaultTransport
			var laterPageRequests int
			http.DefaultTransport = definitionTransport(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Host {
				case "api.github.com":
					if r.URL.Path != "/repos/"+tool.repo+"/releases" {
						return nil, fmt.Errorf("unexpected release endpoint: %s", r.URL)
					}
					if tool.name == "tlaps" && r.URL.Query().Get("page") == "2" {
						laterPageRequests++
						return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("[]")), Request: r}, nil
					}
					index := fmt.Sprintf(`[
						{"tag_name":"v9.0.0","assets":[{"name":"source.tar.gz"}]},
						{"tag_name":"rolling","prerelease":true,"assets":[{"name":%q}]},
						{"tag_name":%q,"prerelease":%t,"assets":[{"name":%q}]}
					]`, asset, tag, tool.name == "tlaps", asset)
					if tool.name == "tlaps" {
						index = strings.TrimSuffix(index, "]") + strings.Repeat(",{}", 97) + "]"
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(index)), Request: r}, nil
				case strings.TrimPrefix(server.URL, "http://"):
					return original.RoundTrip(r)
				default:
					return nil, fmt.Errorf("unexpected external request: %s", r.URL)
				}
			})
			defer func() { http.DefaultTransport = original }()

			versions, err := ListVersions(t.Context(), tool.name, "")
			if err != nil || !reflect.DeepEqual(versions, []string{version}) {
				t.Fatalf("available versions = %v, %v, want %s", versions, err, version)
			}
			home := t.TempDir()
			mirror := server.URL + "/mirror"
			if tool.name == "tlaps" {
				if laterPageRequests != 1 {
					t.Fatalf("list-versions requested page 2 %d times, want 1", laterPageRequests)
				}
				if _, err := tool.Install(t.Context(), "", home, mirror, InstallOptions{}); err == nil {
					t.Fatal("selected a prerelease without an opt-in")
				}
			}
			laterPagesBeforeInstall := laterPageRequests
			fresh, err := tool.Install(t.Context(), spec, home, mirror, InstallOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if fresh.NormalizedVer != version || downloads.Load() != 1 {
				t.Fatalf("fresh install = %+v, downloads = %d", fresh, downloads.Load())
			}
			if laterPageRequests != laterPagesBeforeInstall {
				t.Fatal("exact install requested another page after finding the release")
			}
			reused, err := tool.Install(t.Context(), spec, home, "", InstallOptions{Offline: true})
			if err != nil || !reflect.DeepEqual(fresh, reused) {
				t.Fatalf("offline reuse = %+v, %v; fresh = %+v", reused, err, fresh)
			}
			if tool.name == "lean" {
				if _, err := tool.Install(t.Context(), "v1.2.3-rc1", home, "", InstallOptions{Offline: true}); err == nil {
					t.Fatal("a cached stable release satisfied an exact prerelease request")
				}
			}

			installed := filepath.Join(fresh.BinDirs[0], command)
			initial, err := os.ReadFile(installed)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(installed, []byte("changed"), 0755); err != nil {
				t.Fatal(err)
			}
			want := initial
			if tool.name == "tlaps" {
				refreshArchive.Store(true)
				want = refreshed
			}
			if _, err := tool.Install(t.Context(), spec, home, mirror, InstallOptions{Force: true}); err != nil {
				t.Fatal(err)
			}
			restored, err := os.ReadFile(installed)
			if err != nil || !bytes.Equal(want, restored) {
				t.Fatalf("forced install of %s = %q, %v, want %q", command, restored, err, want)
			}
			if tool.name == "tlaps" && downloads.Load() != 2 {
				t.Fatalf("rolling archive downloaded %d times, want 2", downloads.Load())
			}

			if tool.name == "allium" {
				emptyHome := t.TempDir()
				badArchive.Store(true)
				if _, err := tool.Install(t.Context(), spec, emptyHome, mirror, InstallOptions{}); err == nil {
					t.Fatal("an archive without the launcher installed successfully")
				}
				if _, err := tool.Install(t.Context(), spec, emptyHome, mirror, InstallOptions{Offline: true}); err == nil {
					t.Fatal("failed installation left a reusable candidate")
				}
				badArchive.Store(false)
				if _, err := tool.Install(t.Context(), spec, emptyHome, mirror, InstallOptions{}); err != nil {
					t.Fatalf("retry after invalid archive: %v", err)
				}
			}
		})
	}
}

func formalJarFixture(t *testing.T) []byte {
	t.Helper()
	var output bytes.Buffer
	jar := zip.NewWriter(&output)
	for _, entry := range []string{"META-INF/MANIFEST.MF", "tlc2/TLC.class", "tla2sany/SANY.class", "pcal/trans.class"} {
		if _, err := jar.Create(entry); err != nil {
			t.Fatal(err)
		}
	}
	if err := jar.Close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func formalZstdFixture(t *testing.T, archive []byte) []byte {
	t.Helper()
	reader, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	tarball, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	writer, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	return writer.EncodeAll(tarball, nil)
}
