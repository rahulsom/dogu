package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/dogu-dev/dogu/pkg/downloader"
)

func TestArchiveDownloadCancellationIsCancellationOnly(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("partial"))
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done()
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	dir := t.TempDir()
	done := make(chan error, 1)
	go func() {
		done <- downloader.DownloadAndExtract(ctx, server.URL, filepath.Join(dir, "cache.tar.gz"), filepath.Join(dir, "target"))
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("download did not start")
	}
	cancel()
	if err := <-done; err == nil || !isCancellationOnlyError(err) {
		t.Fatalf("expected cancellation-only error: %v", err)
	}
}
