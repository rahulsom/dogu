//go:build linux

package downloader

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/log"
)

func TestProgressTTYInterrupt(t *testing.T) {
	if os.Getenv("DOGU_TTY_HELPER") == "1" {
		log.SetDefault(log.New(io.Discard))
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		go func() {
			for ctx.Err() == nil {
				globalPM.mu.Lock()
				started := globalPM.teaProg != nil
				globalPM.mu.Unlock()
				if started {
					if err := os.WriteFile(os.Getenv("DOGU_TTY_READY"), nil, 0600); err != nil {
						panic(err)
					}
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
		}()
		err := SaveSingleBinary(ctx, os.Getenv("DOGU_TTY_URL"), os.Getenv("DOGU_TTY_CACHE"), os.Getenv("DOGU_TTY_DEST"), "binary")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected interrupt cancellation: %v", err)
		}
		return
	}
	script, err := exec.LookPath("script")
	if err != nil {
		t.Skip("script is required for a pseudo-terminal")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("started"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	dir := t.TempDir()
	ready := filepath.Join(dir, "ready")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, script, "-q", "-e", "-c", strconv.Quote(os.Args[0])+" -test.run=^TestProgressTTYInterrupt$", "/dev/null")
	cmd.Env = append(os.Environ(), "TERM=xterm", "COLORFGBG=15;0", "DOGU_TTY_HELPER=1", "DOGU_TTY_URL="+server.URL,
		"DOGU_TTY_READY="+ready, "DOGU_TTY_CACHE="+filepath.Join(dir, "cache"), "DOGU_TTY_DEST="+filepath.Join(dir, "dest"))
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "output")
	log, err := os.Create(output)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd.Stdout, cmd.Stderr = log, log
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
			data, _ := os.ReadFile(output)
			t.Fatalf("terminal helper exited early: %v: %s", err, data)
		case <-ctx.Done():
			data, _ := os.ReadFile(output)
			t.Fatalf("terminal helper did not start: %s", data)
		case <-time.After(10 * time.Millisecond):
		}
	}
	if _, err := fmt.Fprint(input, "\x03"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		data, _ := os.ReadFile(output)
		var exitErr *exec.ExitError
		if !strings.Contains(string(data), "PASS") || (err != nil && (!errors.As(err, &exitErr) || exitErr.ExitCode() != 130)) {
			t.Fatalf("terminal helper failed: %v: %s", err, data)
		}
	case <-ctx.Done():
		t.Fatal("Ctrl-C did not cancel terminal download")
	}
}
