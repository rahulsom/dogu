package downloader

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/progress"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/log"
	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"
)

var stderrMu sync.Mutex

func logProgress(format string, a ...any) {
	stderrMu.Lock()
	defer stderrMu.Unlock()
	fmt.Fprintf(os.Stderr, format, a...)
}

func formatBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}

func isStderrTerminal() bool {
	if os.Getenv("TERM") == "dumb" {
		return false
	}
	fi, err := os.Stderr.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}

type downloadTask struct {
	id          int
	name        string
	redirectURL string
	total       int64
	current     int64
	completed   bool
	lastPct     int
	lastReport  int64
}

type progressModel struct {
	tasks       []*downloadTask
	finished    []string
	spinner     spinner.Model
	progressBar progress.Model
	quitting    bool
}

func newProgressModel() progressModel {
	sp := spinner.New()
	sp.Spinner = spinner.Dot
	sp.Style = lipgloss.NewStyle().Foreground(lipgloss.Color("205"))

	pBar := progress.New(
		progress.WithGradient("#7D56F4", "#F25D94"),
		progress.WithoutPercentage(),
	)
	pBar.Full = '█'
	pBar.Empty = '░'
	pBar.Width = 20

	return progressModel{
		spinner:     sp,
		progressBar: pBar,
	}
}

type taskStartMsg struct {
	task *downloadTask
}

type taskUpdateMsg struct {
	id      int
	current int64
}

type taskFinishMsg struct {
	id  int
	msg string
}

type quitMsg struct{}

func (m progressModel) Init() tea.Cmd {
	return m.spinner.Tick
}

func (m progressModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			m.quitting = true
			return m, tea.Quit
		}
	case tea.WindowSizeMsg:
		w := msg.Width - 30
		if w < 10 {
			w = 10
		}
		if w > 40 {
			w = 40
		}
		m.progressBar.Width = w
		return m, nil
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd
	case taskStartMsg:
		m.tasks = append(m.tasks, msg.task)
		return m, nil
	case taskUpdateMsg:
		for _, t := range m.tasks {
			if t.id == msg.id {
				t.current = msg.current
				break
			}
		}
		return m, nil
	case taskFinishMsg:
		newTasks := make([]*downloadTask, 0, len(m.tasks))
		for _, t := range m.tasks {
			if t.id != msg.id {
				newTasks = append(newTasks, t)
			}
		}
		m.tasks = newTasks
		m.finished = append(m.finished, msg.msg)
		if len(m.tasks) == 0 {
			return m, tea.Quit
		}
		return m, nil
	case quitMsg:
		return m, tea.Quit
	}
	return m, nil
}

func (m progressModel) View() string {
	if m.quitting {
		return ""
	}
	return renderTasksView(m.spinner.View(), m.progressBar, m.tasks, m.finished)
}

func renderTasksView(spView string, pBar progress.Model, tasks []*downloadTask, finished []string) string {
	var sb strings.Builder

	checkStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("42")).Bold(true)
	boldStyle := lipgloss.NewStyle().Bold(true)
	infoStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("246"))
	urlStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("86"))

	for _, finishedMsg := range finished {
		sb.WriteString(checkStyle.Render("✔ ") + finishedMsg + "\n")
	}

	for _, task := range tasks {
		if task.redirectURL != "" {
			origName := truncateURL(task.name, 50)
			sb.WriteString(fmt.Sprintf("%s Downloading %s\033[K\n", spView, urlStyle.Render(origName)))

			targetName := truncateURL(task.redirectURL, 50)
			if task.total > 0 {
				pct := int((task.current * 100) / task.total)
				if pct > 100 {
					pct = 100
				}
				pctFrac := float64(task.current) / float64(task.total)
				if pctFrac > 1.0 {
					pctFrac = 1.0
				}
				bar := pBar.ViewAs(pctFrac)
				sb.WriteString(fmt.Sprintf("%s Downloading %s %d%% [%s] (%s / %s)\033[K\n",
					spView,
					urlStyle.Render(targetName),
					pct,
					bar,
					boldStyle.Render(formatBytes(task.current)),
					infoStyle.Render(formatBytes(task.total)),
				))
			} else {
				sb.WriteString(fmt.Sprintf("%s Downloading %s (%s downloaded)\033[K\n",
					spView,
					urlStyle.Render(targetName),
					boldStyle.Render(formatBytes(task.current)),
				))
			}
		} else {
			displayName := truncateURL(task.name, 50)
			if task.total > 0 {
				pct := int((task.current * 100) / task.total)
				if pct > 100 {
					pct = 100
				}
				pctFrac := float64(task.current) / float64(task.total)
				if pctFrac > 1.0 {
					pctFrac = 1.0
				}
				bar := pBar.ViewAs(pctFrac)
				sb.WriteString(fmt.Sprintf("%s Downloading %s %d%% [%s] (%s / %s)\033[K\n",
					spView,
					urlStyle.Render(displayName),
					pct,
					bar,
					boldStyle.Render(formatBytes(task.current)),
					infoStyle.Render(formatBytes(task.total)),
				))
			} else {
				sb.WriteString(fmt.Sprintf("%s Downloading %s (%s downloaded)\033[K\n",
					spView,
					urlStyle.Render(displayName),
					boldStyle.Render(formatBytes(task.current)),
				))
			}
		}
	}

	return sb.String()
}

type progressManager struct {
	mu            sync.Mutex
	tasks         []*downloadTask
	nextID        int
	isTTY         bool
	linesRendered int
	ticker        *time.Ticker
	doneChan      chan struct{}
	spinnerIdx    int
	teaProg       *tea.Program
}

var globalPM = newProgressManager()

func newProgressManager() *progressManager {
	return &progressManager{}
}

func (pm *progressManager) startTask(downloadURL string, redirectURL string, total int64) *downloadTask {
	pm.mu.Lock()
	defer pm.mu.Unlock()

	pm.isTTY = isStderrTerminal()

	pm.nextID++
	task := &downloadTask{
		id:          pm.nextID,
		name:        downloadURL,
		redirectURL: redirectURL,
		total:       total,
		current:     0,
	}

	if !pm.isTTY {
		if redirectURL != "" {
			logProgress("Downloading %s\n", downloadURL)
			if total > 0 {
				logProgress("Downloading %s (%s)...\n", redirectURL, formatBytes(total))
			} else {
				logProgress("Downloading %s...\n", redirectURL)
			}
		} else {
			if total > 0 {
				logProgress("Downloading %s (%s)...\n", downloadURL, formatBytes(total))
			} else {
				logProgress("Downloading %s...\n", downloadURL)
			}
		}
	} else {
		pm.tasks = append(pm.tasks, task)
		if pm.teaProg == nil {
			m := newProgressModel()
			pm.teaProg = tea.NewProgram(m, tea.WithOutput(os.Stderr), tea.WithoutSignalHandler(), tea.WithInput(nil))
			go pm.teaProg.Run()
		}
		snapshot := *task
		pm.teaProg.Send(taskStartMsg{task: &snapshot})
	}

	return task
}

func (pm *progressManager) updateTask(task *downloadTask, n int) {
	pm.mu.Lock()
	defer pm.mu.Unlock()

	task.current += int64(n)

	if !pm.isTTY {
		targetName := task.name
		if task.redirectURL != "" {
			targetName = task.redirectURL
		}
		if task.total > 0 {
			pct := int((task.current * 100) / task.total)
			if pct >= task.lastPct+25 && pct < 100 {
				task.lastPct = (pct / 25) * 25
				logProgress("Downloading %s: %d%% (%s / %s)\n", targetName, task.lastPct, formatBytes(task.current), formatBytes(task.total))
			}
		} else {
			if task.current-task.lastReport >= 5*1024*1024 {
				task.lastReport = task.current
				logProgress("Downloading %s: %s downloaded\n", targetName, formatBytes(task.current))
			}
		}
	} else if pm.teaProg != nil {
		pm.teaProg.Send(taskUpdateMsg{id: task.id, current: task.current})
	}
}

func (pm *progressManager) finishTask(task *downloadTask) {
	pm.mu.Lock()
	defer pm.mu.Unlock()

	if task.completed {
		return
	}
	task.completed = true

	targetName := task.name
	if task.redirectURL != "" {
		targetName = task.redirectURL
	}

	if !pm.isTTY {
		if task.total > 0 {
			logProgress("Downloaded %s (100%% - %s)\n", targetName, formatBytes(task.total))
		} else {
			logProgress("Downloaded %s (%s)\n", targetName, formatBytes(task.current))
		}
		return
	}

	var msg string
	if task.total > 0 {
		msg = fmt.Sprintf("Downloaded %s (100%% - %s)", targetName, formatBytes(task.total))
	} else {
		msg = fmt.Sprintf("Downloaded %s (%s)", targetName, formatBytes(task.current))
	}

	newTasks := make([]*downloadTask, 0, len(pm.tasks))
	for _, t := range pm.tasks {
		if t.id != task.id {
			newTasks = append(newTasks, t)
		}
	}
	pm.tasks = newTasks

	if pm.teaProg != nil {
		pm.teaProg.Send(taskFinishMsg{id: task.id, msg: msg})
		if len(pm.tasks) == 0 {
			pm.teaProg = nil
		}
	} else {
		pm.clearLines()
		fmt.Fprintf(os.Stderr, "%s\n", msg)
		if len(pm.tasks) > 0 {
			pm.renderLocked()
		}
	}
}

func (pm *progressManager) renderLoop(ticker *time.Ticker, doneChan chan struct{}) {
	for {
		select {
		case <-ticker.C:
			pm.mu.Lock()
			pm.renderLocked()
			pm.mu.Unlock()
		case <-doneChan:
			return
		}
	}
}

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func (pm *progressManager) clearLines() {
	if pm.linesRendered > 0 {
		fmt.Fprintf(os.Stderr, "\033[%dA\033[J", pm.linesRendered)
		pm.linesRendered = 0
	}
}

func (pm *progressManager) renderLocked() {
	if !pm.isTTY || len(pm.tasks) == 0 {
		return
	}

	pm.clearLines()

	pm.spinnerIdx = (pm.spinnerIdx + 1) % len(spinnerFrames)
	sp := spinnerFrames[pm.spinnerIdx]

	pBar := progress.New()
	pBar.Full = '█'
	pBar.Empty = '░'
	pBar.Width = 20

	viewStr := renderTasksView(sp, pBar, pm.tasks, nil)
	fmt.Fprint(os.Stderr, viewStr)

	lines := strings.Count(viewStr, "\n")
	pm.linesRendered = lines
}

func truncateURL(u string, maxLen int) string {
	if len(u) <= maxLen {
		return u
	}
	if maxLen < 10 {
		return u[:maxLen]
	}
	half := (maxLen - 3) / 2
	return u[:half] + "..." + u[len(u)-half:]
}

type RewriteRule interface {
	RewriteURL(url string) string
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

type options struct {
	rewriteRules    RewriteRule
	validateArchive func(context.Context, string) error
}

// WithArchiveValidator validates a downloaded archive before it is extracted.
func WithArchiveValidator(validate func(context.Context, string) error) DownloadOption {
	return func(o *options) {
		o.validateArchive = validate
	}
}

// DownloadOption modifies download behavior.
type DownloadOption func(*options)

// WithRewriteRule sets a URL rewrite rule/rules provider for downloader functions.
func WithRewriteRule(rule RewriteRule) DownloadOption {
	return func(o *options) {
		o.rewriteRules = rule
	}
}

type progressReader struct {
	reader io.Reader
	task   *downloadTask
}

func (pr *progressReader) Read(p []byte) (int, error) {
	n, err := pr.reader.Read(p)
	if n > 0 {
		globalPM.updateTask(pr.task, n)
	}
	return n, err
}

func downloadFile(ctx context.Context, downloadURL string, cacheFile string, opts ...DownloadOption) error {
	var o options
	for _, opt := range opts {
		opt(&o)
	}

	if o.rewriteRules != nil {
		rewritten := o.rewriteRules.RewriteURL(downloadURL)
		if rewritten != downloadURL {
			log.Debug("Rewrote initial download URL", "original", downloadURL, "rewritten", rewritten)
			downloadURL = rewritten
		}
	}

	log.Debug("Starting download task", "url", downloadURL, "cacheFile", cacheFile)
	tmpCache := cacheFile + ".tmp"
	req, err := http.NewRequestWithContext(ctx, "GET", downloadURL, nil)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}

	client := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("stopped after 10 redirects")
			}
			if o.rewriteRules != nil {
				targetURL := req.URL.String()
				rewritten := o.rewriteRules.RewriteURL(targetURL)
				if rewritten != targetURL {
					log.Debug("Rewrote redirect URL", "original", targetURL, "rewritten", rewritten)
					if newReqURL, err := req.URL.Parse(rewritten); err == nil {
						req.URL = newReqURL
					}
				}
			}
			if len(via) > 0 {
				initialURL := via[0].URL
				firstSeg := strings.SplitN(strings.TrimPrefix(initialURL.Path, "/"), "/", 2)[0]
				if strings.Contains(firstSeg, ".") && firstSeg != initialURL.Host {
					targetHost := req.URL.Host
					if targetHost != "" && targetHost != initialURL.Host {
						req.URL.Scheme = initialURL.Scheme
						req.URL.Host = initialURL.Host
						req.URL.Path = "/" + targetHost + req.URL.Path
					}
				}
			}
			return nil
		},
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to download %s: %w", downloadURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed with status %s from %s", resp.Status, downloadURL)
	}

	out, err := os.Create(tmpCache)
	if err != nil {
		return fmt.Errorf("failed to create temp file: %w", err)
	}

	total := resp.ContentLength
	var redirectURL string
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL := resp.Request.URL.String()
		if finalURL != "" && finalURL != downloadURL {
			redirectURL = finalURL
			log.Debug("Followed redirect", "original", downloadURL, "redirect", redirectURL)
		}
	}
	task := globalPM.startTask(downloadURL, redirectURL, total)

	pr := &progressReader{
		reader: resp.Body,
		task:   task,
	}

	_, copyErr := io.Copy(out, pr)
	err = errors.Join(copyErr, out.Close(), ctx.Err())
	if err != nil {
		if cleanupErr := os.Remove(tmpCache); cleanupErr != nil && !os.IsNotExist(cleanupErr) {
			err = errors.Join(err, fmt.Errorf("remove incomplete download: %w", cleanupErr))
		}
		globalPM.finishTask(task)
		return fmt.Errorf("failed to write download stream: %w", err)
	}

	if err := os.Rename(tmpCache, cacheFile); err != nil {
		globalPM.finishTask(task)
		if cleanupErr := os.Remove(tmpCache); cleanupErr != nil && !os.IsNotExist(cleanupErr) {
			err = errors.Join(err, fmt.Errorf("remove incomplete download: %w", cleanupErr))
		}
		return fmt.Errorf("failed to save cache file: %w", err)
	}

	globalPM.finishTask(task)
	log.Debug("Download finished", "url", downloadURL)
	return nil
}

// DownloadAndExtract downloads archive from downloadURL (or checks cache) and extracts it into targetDir.
func DownloadAndExtract(ctx context.Context, downloadURL string, cacheFile string, targetDir string, opts ...DownloadOption) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	// If targetDir already exists and is non-empty, assume already installed
	if entries, err := os.ReadDir(targetDir); err == nil && len(entries) > 0 {
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(cacheFile), 0755); err != nil {
		return fmt.Errorf("failed to create cache dir: %w", err)
	}

	var o options
	for _, opt := range opts {
		opt(&o)
	}
	// Download to cacheFile if not present.
	if _, err := os.Stat(cacheFile); os.IsNotExist(err) {
		if err := downloadFile(ctx, downloadURL, cacheFile, opts...); err != nil {
			return err
		}
	}
	if o.validateArchive != nil {
		if err := o.validateArchive(ctx, cacheFile); err != nil {
			return fmt.Errorf("invalid archive: %w", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// Extract cacheFile to targetDir
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		return fmt.Errorf("failed to create target dir: %w", err)
	}
	defer func() {
		if err == nil {
			return
		}
		entries, readErr := os.ReadDir(targetDir)
		if readErr != nil {
			err = errors.Join(err, fmt.Errorf("read failed extraction directory: %w", readErr))
			return
		}
		for _, entry := range entries {
			if cleanupErr := os.RemoveAll(filepath.Join(targetDir, entry.Name())); cleanupErr != nil {
				err = errors.Join(err, fmt.Errorf("clean failed extraction: %w", cleanupErr))
			}
		}
	}()

	lowerURL := strings.ToLower(downloadURL)
	lowerCache := strings.ToLower(cacheFile)

	log.Debug("Extracting archive", "cacheFile", cacheFile, "targetDir", targetDir)

	if strings.HasSuffix(lowerCache, ".zip") || strings.HasSuffix(lowerURL, ".zip") {
		return extractZip(ctx, cacheFile, targetDir)
	} else if strings.HasSuffix(lowerCache, ".tar.gz") || strings.HasSuffix(lowerCache, ".tgz") || strings.HasSuffix(lowerURL, ".tar.gz") || strings.HasSuffix(lowerURL, ".tgz") {
		return extractTarGz(ctx, cacheFile, targetDir)
	} else if strings.HasSuffix(lowerCache, ".tar.xz") || strings.HasSuffix(lowerURL, ".tar.xz") {
		return extractTarXz(ctx, cacheFile, targetDir)
	} else {
		return extractTarGz(ctx, cacheFile, targetDir)
	}
}

// SaveSingleBinary saves a single binary file to targetDir/binName
func SaveSingleBinary(ctx context.Context, downloadURL string, cacheFile string, targetDir string, binName string, opts ...DownloadOption) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	destPath := filepath.Join(targetDir, binName)
	if _, err := os.Stat(destPath); err == nil {
		return nil
	}

	if err := os.MkdirAll(targetDir, 0755); err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(cacheFile), 0755); err != nil {
		return err
	}

	if _, err := os.Stat(cacheFile); os.IsNotExist(err) {
		if err := downloadFile(ctx, downloadURL, cacheFile, opts...); err != nil {
			return err
		}
	}

	in, err := os.Open(cacheFile)
	if err != nil {
		return err
	}
	defer in.Close()

	tempDir, err := os.MkdirTemp(targetDir, ".dogu-binary-*")
	if err != nil {
		return err
	}
	defer func() {
		if cleanupErr := os.RemoveAll(tempDir); cleanupErr != nil {
			err = errors.Join(err, fmt.Errorf("remove temporary binary: %w", cleanupErr))
		}
	}()
	out, err := os.OpenFile(filepath.Join(tempDir, "binary"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0755)
	if err != nil {
		return err
	}

	var reader io.Reader = &contextReader{ctx: ctx, reader: in}
	if strings.HasSuffix(strings.ToLower(cacheFile), ".zst") || strings.HasSuffix(strings.ToLower(downloadURL), ".zst") {
		zr, err := zstd.NewReader(reader)
		if err != nil {
			out.Close()
			return err
		}
		defer zr.Close()
		reader = &contextReader{ctx: ctx, reader: zr}
	} else if strings.HasSuffix(strings.ToLower(cacheFile), ".gz") && !strings.HasSuffix(strings.ToLower(cacheFile), ".tar.gz") {
		zr, err := gzip.NewReader(reader)
		if err != nil {
			out.Close()
			return err
		}
		defer zr.Close()
		reader = &contextReader{ctx: ctx, reader: zr}
	}
	_, copyErr := io.Copy(out, reader)
	closeErr := out.Close()
	if err := errors.Join(copyErr, closeErr); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(out.Name(), destPath)
}

func sanitizeExtractPath(dest string, filePath string) (string, error) {
	target := filepath.Join(dest, filePath)
	cleanDest := filepath.Clean(dest)
	cleanTarget := filepath.Clean(target)

	if !strings.HasPrefix(cleanTarget, cleanDest+string(os.PathSeparator)) && cleanTarget != cleanDest {
		return "", fmt.Errorf("illegal file path in archive: %s", filePath)
	}
	return cleanTarget, nil
}

func ExtractTarGz(archive string, dest string) error {
	return extractTarGz(context.Background(), archive, dest)
}

func extractTarGz(ctx context.Context, archive string, dest string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()

	gzr, err := gzip.NewReader(&contextReader{ctx: ctx, reader: f})
	if err != nil {
		return err
	}
	defer gzr.Close()

	return extractTarContext(ctx, gzr, dest)
}

func ExtractTarXz(archive string, dest string) error {
	return extractTarXz(context.Background(), archive, dest)
}

func extractTarXz(ctx context.Context, archive string, dest string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()

	xzr, err := xz.NewReader(&contextReader{ctx: ctx, reader: f})
	if err != nil {
		return err
	}

	return extractTarContext(ctx, xzr, dest)
}

func extractTar(r io.Reader, dest string) error {
	return extractTarContext(context.Background(), r, dest)
}

func extractTarContext(ctx context.Context, r io.Reader, dest string) error {
	if err := os.MkdirAll(dest, 0755); err != nil {
		return err
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer root.Close()
	tr := tar.NewReader(&contextReader{ctx: ctx, reader: r})

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}

		target, err := sanitizeExtractPath(dest, header.Name)
		if err != nil {
			return err
		}
		name, err := filepath.Rel(dest, target)
		if err != nil {
			return err
		}

		switch header.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(name, 0755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := root.MkdirAll(filepath.Dir(name), 0755); err != nil {
				return err
			}
			info, err := root.Lstat(name)
			if err == nil && !info.Mode().IsRegular() {
				return fmt.Errorf("archive entry is not a regular file: %s", header.Name)
			}
			if err != nil && !os.IsNotExist(err) {
				return err
			}
			out, err := root.OpenFile(name, os.O_CREATE|os.O_RDWR|os.O_TRUNC, header.FileInfo().Mode().Perm())
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
			// Source distributions rely on modification times to avoid
			// rebuilding generated files with bootstrap tools.
			if !header.ModTime.IsZero() {
				if err := root.Chtimes(name, header.ModTime, header.ModTime); err != nil {
					return err
				}
			}
		case tar.TypeLink:
			// Hard-link names are relative to the archive root, not the link's
			// directory. Root confines both paths, including symlinked parents.
			info, err := root.Lstat(header.Linkname)
			if err == nil && !info.Mode().IsRegular() {
				err = fmt.Errorf("hard link source is not a regular file: %s", header.Linkname)
			}
			if err == nil {
				err = root.MkdirAll(filepath.Dir(name), 0755)
			}
			if err == nil {
				err = root.Link(header.Linkname, name)
			}
			if err != nil {
				return fmt.Errorf("extract hard link %s: %w", header.Name, err)
			}
		case tar.TypeSymlink:
			if err := root.MkdirAll(filepath.Dir(name), 0755); err != nil {
				return err
			}
			if err := root.Remove(name); err != nil && !os.IsNotExist(err) {
				return err
			}
			if err := root.Symlink(header.Linkname, name); err != nil {
				return fmt.Errorf("extract symlink %s: %w", header.Name, err)
			}
		}
	}
	return nil
}

func ExtractZip(archive string, dest string) error {
	return extractZip(context.Background(), archive, dest)
}

func extractZip(ctx context.Context, archive string, dest string) error {
	r, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer r.Close()

	if err := os.MkdirAll(dest, 0755); err != nil {
		return err
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, f := range r.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		target, err := sanitizeExtractPath(dest, f.Name)
		if err != nil {
			return err
		}
		name, err := filepath.Rel(dest, target)
		if err != nil {
			return err
		}

		if f.FileInfo().IsDir() {
			if err := root.MkdirAll(name, 0755); err != nil {
				return err
			}
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 || !f.Mode().IsRegular() {
			return fmt.Errorf("archive contains unsafe entry: %s", f.Name)
		}

		if err := root.MkdirAll(filepath.Dir(name), 0755); err != nil {
			return err
		}

		rc, err := f.Open()
		if err != nil {
			return err
		}

		info, err := root.Lstat(name)
		if err == nil && !info.Mode().IsRegular() {
			rc.Close()
			return fmt.Errorf("archive entry is not a regular file: %s", f.Name)
		}
		if err != nil && !os.IsNotExist(err) {
			rc.Close()
			return err
		}
		out, err := root.OpenFile(name, os.O_CREATE|os.O_RDWR|os.O_TRUNC, f.Mode().Perm())
		if err != nil {
			rc.Close()
			return err
		}

		_, err = io.Copy(out, &contextReader{ctx: ctx, reader: rc})
		out.Close()
		rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func FindSubDirWithDir(candidateDir string, targetSub string) string {
	if fi, err := os.Stat(filepath.Join(candidateDir, targetSub)); err == nil && fi.IsDir() {
		return candidateDir
	}

	var foundParent string
	_ = filepath.WalkDir(candidateDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && d.Name() == targetSub && path != candidateDir {
			foundParent = filepath.Dir(path)
			return filepath.SkipAll
		}
		return nil
	})

	if foundParent != "" {
		return foundParent
	}

	return candidateDir
}
