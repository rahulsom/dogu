//go:build windows

package cli_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dogu-dev/dogu/pkg/cli"
)

func TestWindowsBatchLaunchers(t *testing.T) {
	home := filepath.Join(t.TempDir(), "dogu home & tools")
	t.Setenv("DOGU_HOME", home)
	t.Setenv("DOGU_CONFIGURATION", "")
	for _, tc := range []struct {
		tool, script, command string
	}{
		{"tla", "tlc.bat", "tlc"},
		{"alloy", "alloy.bat", "alloy.bat"},
		{"apalache", "bin/apalache-mc.cmd", "apalache-mc"},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			script := filepath.Join(home, "candidates", tc.tool, "1.2.3", filepath.FromSlash(tc.script))
			if err := os.MkdirAll(filepath.Dir(script), 0755); err != nil {
				t.Fatal(err)
			}
			const launcher = "@echo off\r\n> \"%~dp0result.txt\" echo %*\r\nexit /b 23\r\n"
			if err := os.WriteFile(script, []byte(launcher), 0644); err != nil {
				t.Fatal(err)
			}
			args := []string{"--offline", "--" + tc.tool, "1.2.3", "--", tc.command}
			err := cli.Run(append(args, "a b & (c) | <d> ^ !", "", "tail"))
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 23 {
				t.Fatalf("expected exit status 23, got %v", err)
			}
			got, err := os.ReadFile(filepath.Join(filepath.Dir(script), "result.txt"))
			if err != nil {
				t.Fatal(err)
			}
			if want := `"a b & (c) | <d> ^ !" "" "tail"`; strings.TrimSpace(string(got)) != want {
				t.Fatalf("batch received %q, want %q", got, want)
			}
			for _, unsupported := range []string{`double"quote`, "%PATH%", "line\nbreak"} {
				if err := cli.Run(append(args, unsupported)); err == nil || !strings.Contains(err.Error(), "batch argument 1") {
					t.Errorf("expected rejected batch argument, got %v", err)
				}
			}
		})
	}
}

func TestWindowsBatchLookup(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work)
	t.Setenv("DOGU_HOME", filepath.Join(work, "dogu-home"))
	t.Setenv("DOGU_CONFIGURATION", "")
	t.Setenv("GODEBUG", "execerrdot=1")
	t.Setenv("PATHEXT", ".EXE;.BAT;.CMD")
	t.Setenv("NoDefaultCurrentDirectoryInExePath", "1")
	if err := os.WriteFile("local-tool.bat", []byte("@exit /b 23\r\n"), 0644); err != nil {
		t.Fatal(err)
	}
	err := cli.Run([]string{"--offline", "--", `.\local-tool`})
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 23 {
		t.Fatalf("explicit suffixless batch path returned %v", err)
	}

	// A relative PATH entry is subject to exec.LookPath's ErrDot check.
	t.Setenv("PATH", ".")
	if err := cli.Run([]string{"--offline", "--", "local-tool.bat"}); !errors.Is(err, exec.ErrDot) {
		t.Fatalf("implicit batch lookup returned %v, want ErrDot", err)
	}
}

func TestWindowsIntegration(t *testing.T) {
	if os.Getenv("DOGU_INTEGRATION") != "1" {
		t.Skip("set DOGU_INTEGRATION=1 to download live Go and Maven releases")
	}

	work := t.TempDir()
	home := filepath.Join(work, "dogu-home")
	binary := filepath.Join(work, "dogu.exe")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", binary, "github.com/dogu-dev/dogu/cmd/dogu")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build dogu: %v\n%s", err, output)
	}
	if err := os.Mkdir(home, 0755); err != nil {
		t.Fatal(err)
	}
	config := []byte(`{"baseUrls":{"maven":"https://dlcdn.apache.org/maven/maven-3"}}`)
	if err := os.WriteFile(filepath.Join(home, "config.json"), config, 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOGU_HOME", home)
	t.Setenv("DOGU_CONFIGURATION", "")
	t.Setenv("GOTOOLCHAIN", "local")

	for _, tc := range []struct {
		tool, version string
		command       []string
		want          string
	}{
		{"go", "1.25.0", []string{"go", "version"}, "go version go1.25.0 windows/" + runtime.GOARCH},
		{"maven", "3.9.16", []string{"mvn", "-version"}, "Apache Maven 3.9.16"},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			args := append([]string{"--" + tc.tool, tc.version, "--"}, tc.command...)
			cmd := exec.CommandContext(t.Context(), binary, args...)
			cmd.Dir = work
			output, err := cmd.CombinedOutput()
			if err != nil || !strings.Contains(string(output), tc.want) {
				t.Fatalf("dogu %v: expected %q, got %v\n%s", args, tc.want, err, output)
			}
			if tc.tool == "maven" {
				candidate := filepath.Join(home, "candidates", tc.tool, tc.version)
				if !strings.Contains(strings.ToLower(string(output)), strings.ToLower("Maven home: "+candidate)) {
					t.Fatalf("Maven did not launch from %s:\n%s", candidate, output)
				}
			}
		})
	}
}
