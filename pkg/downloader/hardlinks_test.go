package downloader

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestExtractTarHardLinks(t *testing.T) {
	for _, tc := range []struct {
		name, link string
		valid      bool
	}{
		{"source archive", "source/redhat/spec.in", true},
		{"traversal", "../../outside", false},
		{"missing source", "source/missing", false},
		{"symlinked source", "source/escape/outside", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dest := t.TempDir()
			outside := t.TempDir()
			if err := os.WriteFile(filepath.Join(outside, "outside"), []byte("private"), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.name == "symlinked source" {
				probe := filepath.Join(dest, "probe")
				if err := os.Symlink(outside, probe); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
				if err := os.Remove(probe); err != nil {
					t.Fatal(err)
				}
			}

			var archive bytes.Buffer
			tw := tar.NewWriter(&archive)
			headers := []*tar.Header{{Name: "source/redhat/spec.in", Typeflag: tar.TypeReg, Mode: 0644, Size: 4}}
			if tc.name == "symlinked source" {
				headers = append(headers, &tar.Header{Name: "source/escape", Typeflag: tar.TypeSymlink, Linkname: outside})
			}
			headers = append(headers, &tar.Header{Name: "source/redhat/alias.in", Typeflag: tar.TypeLink, Linkname: tc.link})
			for _, h := range headers {
				if err := tw.WriteHeader(h); err != nil {
					t.Fatal(err)
				}
				if h.Typeflag == tar.TypeReg {
					if _, err := tw.Write([]byte("spec")); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := tw.Close(); err != nil {
				t.Fatal(err)
			}
			err := extractTar(&archive, dest)
			if !tc.valid {
				if err == nil {
					t.Fatal("accepted invalid hard link")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			source, err := os.Stat(filepath.Join(dest, "source/redhat/spec.in"))
			if err != nil {
				t.Fatal(err)
			}
			alias, err := os.Stat(filepath.Join(dest, "source/redhat/alias.in"))
			if err != nil {
				t.Fatal(err)
			}
			if !os.SameFile(source, alias) {
				t.Fatal("archive hard link was not preserved")
			}
			data, err := os.ReadFile(filepath.Join(dest, "source/redhat/alias.in"))
			if err != nil || string(data) != "spec" {
				t.Fatalf("hard link content %q: %v", data, err)
			}
		})
	}
}

func TestExtractTarRejectsSymlinkTarget(t *testing.T) {
	dest := t.TempDir()
	probe := filepath.Join(dest, "probe")
	if err := os.Symlink("target", probe); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Remove(probe); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("safe"), 0600); err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	tw := tar.NewWriter(&archive)
	if err := tw.WriteHeader(&tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: outside}); err != nil {
		t.Fatal(err)
	}
	if err := tw.WriteHeader(&tar.Header{Name: "link", Typeflag: tar.TypeReg, Mode: 0644, Size: 4}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte("evil")); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := extractTar(&archive, dest); err == nil {
		t.Fatal("accepted symlink as regular file")
	}
	if data, err := os.ReadFile(outside); err != nil || string(data) != "safe" {
		t.Fatalf("outside file changed: %q, %v", data, err)
	}
}

func TestExtractTarRootEntryUnderSymlink(t *testing.T) {
	base := t.TempDir()
	dest := filepath.Join(base, "dest")
	if err := os.Mkdir(dest, 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(dest, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	var archive bytes.Buffer
	tw := tar.NewWriter(&archive)
	if err := tw.WriteHeader(&tar.Header{Name: "./", Typeflag: tar.TypeDir, Mode: 0755}); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := extractTar(&archive, link); err != nil {
		t.Fatal(err)
	}
}

type cancelAfterRead struct {
	reader io.Reader
	cancel context.CancelFunc
	read   int
}

func (r *cancelAfterRead) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	r.read += n
	if r.read > 512 {
		r.cancel()
	}
	return n, err
}

func TestExtractTarCancelsDuringEntry(t *testing.T) {
	var archive bytes.Buffer
	tw := tar.NewWriter(&archive)
	if err := tw.WriteHeader(&tar.Header{Name: "large", Size: 65536, Mode: 0644}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(make([]byte, 65536)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := extractTarContext(ctx, &cancelAfterRead{reader: &archive, cancel: cancel}, t.TempDir())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation during extraction, got %v", err)
	}
}
