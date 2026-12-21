package tools

import (
	"archive/zip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestFormalJarRejectsCorruptEntries(t *testing.T) {
	for _, name := range []string{"tla", "alloy"} {
		for _, damaged := range []string{"required", "other"} {
			t.Run(name+"/"+damaged, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "tool.jar")
				f, err := os.Create(path)
				if err != nil {
					t.Fatal(err)
				}
				w := zip.NewWriter(f)
				entries := map[string]string{"extra/resource": "resource"}
				required := "tlc2/TLC.class"
				if name == "tla" {
					entries[required] = "TLC class"
					entries["tla2sany/SANY.class"] = "SANY class"
				} else {
					required = "tool/Main.class"
					entries[required] = "Alloy class"
					entries["META-INF/MANIFEST.MF"] = "Main-Class: tool.Main\r\n\r\n"
				}
				for entryName, content := range entries {
					entry, err := w.CreateHeader(&zip.FileHeader{Name: entryName, Method: zip.Store})
					if err != nil {
						t.Fatal(err)
					}
					if _, err := entry.Write([]byte(content)); err != nil {
						t.Fatal(err)
					}
				}
				if err := w.Close(); err != nil {
					t.Fatal(err)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
				if err := validateFormalJar(t.Context(), path, name); err != nil {
					t.Fatal(err)
				}
				if damaged == "other" {
					required = "extra/resource"
				}
				reader, err := zip.OpenReader(path)
				if err != nil {
					t.Fatal(err)
				}
				var offset int64
				for _, entry := range reader.File {
					if entry.Name == required {
						offset, err = entry.DataOffset()
						if err != nil {
							t.Fatal(err)
						}
					}
				}
				if err := reader.Close(); err != nil {
					t.Fatal(err)
				}
				if offset == 0 {
					t.Fatal("entry not found")
				}
				f, err = os.OpenFile(path, os.O_RDWR, 0)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := f.WriteAt([]byte("!"), offset); err != nil {
					t.Fatal(err)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
				if err := validateFormalJar(t.Context(), path, name); err == nil {
					t.Fatal("accepted corrupt JAR")
				}
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				if err := validateFormalJar(ctx, path, name); !errors.Is(err, context.Canceled) {
					t.Fatalf("expected cancellation: %v", err)
				}
			})
		}
	}
}
