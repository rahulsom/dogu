//go:build linux || darwin

package tools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestRunToolCommandStopsWorkersAfterWaitDelay(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "survived")
	cmd := exec.CommandContext(context.Background(), "sh", "-c", `(sleep 7; echo survived > "$1") & exit 1`, "test", marker)
	if _, err := runToolCommand(t.Context(), cmd); err == nil {
		t.Fatal("expected command failure")
	}
	time.Sleep(2300 * time.Millisecond)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("worker survived: %v", err)
	}
}
