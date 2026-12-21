//go:build linux

package cli_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dogu-dev/dogu/pkg/cli"
	"github.com/dogu-dev/dogu/pkg/config"
)

type tlapsReleaseTransport struct{}

func (tlapsReleaseTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	body := `[{"tag_name":"202210041448","assets":[{"name":"tlaps-1.5.0-x86_64-linux-gnu-inst.bin"}]}]`
	if req.URL.Host != "api.github.com" {
		path := filepath.Join(os.Getenv("DOGU_HOME"), "cache", "tlaps", "1.5.0", "tlaps-1.5.0-x86_64-linux-gnu-inst.bin")
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		body = string(data)
	}
	return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
}

func TestTLAPSProvisioningInterrupt(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("stable TLAPS supports Linux x86-64")
	}
	if os.Getenv("DOGU_INTERRUPT_HELPER") == "1" {
		http.DefaultTransport = tlapsReleaseTransport{}
		cfg, err := config.DefaultConfig()
		if err != nil {
			t.Fatal(err)
		}
		err = cli.RunWithConfig([]string{"--force", "--tlaps", "1.5", "--", "true"}, cfg)
		if err == nil || !strings.Contains(err.Error(), "interrupted") {
			t.Fatalf("expected interruption, got %v", err)
		}
		var interrupted *cli.InterruptedError
		if !errors.As(err, &interrupted) || interrupted.ExitCode() != 128+int(interrupted.Signal.(syscall.Signal)) {
			t.Fatalf("unexpected interruption exit code: %v", err)
		}
		return
	}
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT, 0} {
		t.Run(fmt.Sprint(sig), func(t *testing.T) {
			home := t.TempDir()
			candidate := filepath.Join(home, "candidates", "tlaps", "1.5.0", "bin", "tlapm")
			cache := filepath.Join(home, "cache", "tlaps", "1.5.0", "tlaps-1.5.0-x86_64-linux-gnu-inst.bin")
			for _, dir := range []string{filepath.Dir(candidate), filepath.Dir(cache)} {
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(candidate, []byte("previous"), 0755); err != nil {
				t.Fatal(err)
			}
			ready, leaked := filepath.Join(home, "ready"), filepath.Join(home, "leaked")
			script := fmt.Sprintf("#!/bin/sh\n(sleep 1; echo leaked > %q) &\n: > %q\nwait\n", leaked, ready)
			if err := os.WriteFile(cache, []byte(script), 0755); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestTLAPSProvisioningInterrupt$")
			stopFallback := configureExampleProcess(cmd)
			defer stopFallback()
			cmd.Env = append(os.Environ(), "DOGU_INTERRUPT_HELPER=1", "DOGU_HOME="+home)
			var output strings.Builder
			cmd.Stdout, cmd.Stderr = &output, &output
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			for {
				if _, err := os.Stat(ready); err == nil {
					break
				}
				select {
				case err := <-done:
					stopFallback()
					t.Fatalf("helper exited before installer started: %v\n%s", err, output.String())
				case <-ctx.Done():
					t.Fatal("installer did not start")
				case <-time.After(10 * time.Millisecond):
				}
			}
			if sig == 0 {
				cancel()
			} else {
				if err := cmd.Process.Signal(sig); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case err := <-done:
				if sig != 0 && err != nil {
					t.Fatalf("helper failed: %v\n%s", err, output.String())
				}
				if sig == 0 && err == nil {
					t.Fatal("canceled helper unexpectedly succeeded")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("interrupted provisioning did not finish")
			}
			data, err := os.ReadFile(candidate)
			if err != nil || string(data) != "previous" {
				t.Fatalf("candidate not restored: %q, %v", data, err)
			}
			time.Sleep(1200 * time.Millisecond)
			if _, err := os.Stat(leaked); !os.IsNotExist(err) {
				t.Fatalf("installer descendant survived: %v", err)
			}
		})
	}
}
