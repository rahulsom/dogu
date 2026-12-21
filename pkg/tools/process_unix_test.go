//go:build linux || darwin

package tools

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunToolCommandCancellationPreservesLookupError(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cmd := exec.CommandContext(ctx, "dogu-missing-prerequisite-test")
	cancel()
	_, err := runToolCommand(ctx, cmd)
	if !errors.Is(err, context.Canceled) || !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("expected cancellation and lookup error: %v", err)
	}
}

func TestRunToolCommandCancellationPreservesExitFailure(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "child-ready")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", `(sleep 0.2; : > "$1"; sleep 7) & echo setup-failure; exit 23`, "test", marker)
	type result struct {
		output []byte
		err    error
	}
	done := make(chan result, 1)
	go func() {
		output, err := runToolCommand(ctx, cmd)
		done <- result{output, err}
	}()
	deadline := time.After(5 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		select {
		case result := <-done:
			t.Fatalf("command returned before cancellation: %v", result.err)
		case <-deadline:
			t.Fatal("child did not start")
		case <-time.After(10 * time.Millisecond):
		}
	}
	cancel()
	select {
	case result := <-done:
		var exitErr *exec.ExitError
		if !errors.Is(result.err, context.Canceled) || !errors.As(result.err, &exitErr) || exitErr.ExitCode() != 23 ||
			!strings.Contains(string(result.output), "setup-failure") {
			t.Fatalf("lost setup failure: %q, %v", result.output, result.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("command did not finish")
	}
}

func TestRunToolCommandCancellationKillsDescendants(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "survived")
	started := filepath.Join(dir, "started")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", `: > "$2"; (sleep 1; echo survived > "$1") & wait`, "test", marker, started)
	output := make(chan error, 1)
	go func() {
		_, err := runToolCommand(ctx, cmd)
		output <- err
	}()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case err := <-output:
			t.Fatalf("command exited before cancellation: %v", err)
		case <-deadline:
			t.Fatal("command did not start")
		case <-time.After(10 * time.Millisecond):
		}
		if _, err := os.Stat(started); err == nil {
			break
		}
	}
	cancel()
	select {
	case err := <-output:
		if err == nil || !strings.Contains(err.Error(), "context canceled") {
			t.Fatalf("expected context cancellation, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancellation waited for a descendant holding output pipes")
	}
	time.Sleep(1100 * time.Millisecond)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("descendant survived cancellation: %v", err)
	}
}
