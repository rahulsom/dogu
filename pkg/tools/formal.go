package tools

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/dogu-dev/dogu/pkg/downloader"
)

type formalTool struct {
	name, owner, repo, base, asset string
}

var formalExactVersionRegex = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`)

var formalTools = []formalTool{
	{"tla", "tlaplus", "tlaplus", "https://github.com/tlaplus/tlaplus/releases/download", "tla2tools.jar"},
	{"alloy", "AlloyTools", "org.alloytools.alloy", "https://github.com/AlloyTools/org.alloytools.alloy/releases/download", "org.alloytools.alloy.dist.jar"},
	{"allium", "juxt", "allium-tools", "https://github.com/juxt/allium-tools/releases/download", ""},
}

func init() {
	for _, tool := range formalTools {
		Register(tool)
	}
	Register(tlapsTool{})
}

func (t formalTool) Name() string { return t.name }

func formalDefinition(name string) (formalTool, bool) {
	for _, tool := range formalTools {
		if tool.name == name {
			return tool, true
		}
	}
	return formalTool{}, false
}

func (t formalTool) versions(ctx context.Context) ([]string, error) {
	return FetchGitHubReleases(ctx, t.owner, t.repo)
}

func (t formalTool) Install(ctx context.Context, spec, home, mirror string, opts InstallOptions) (*InstallResult, error) {
	return t.install(ctx, spec, home, mirror, opts, runtime.GOOS, runtime.GOARCH)
}

func (t formalTool) install(ctx context.Context, spec, home, mirror string, opts InstallOptions, goos, goarch string) (*InstallResult, error) {
	if t.name != "allium" && goos != "linux" && goos != "darwin" {
		return nil, fmt.Errorf("%s installation currently supports Linux and macOS", t.name)
	}
	if t.name == "tla" {
		if err := validateTLAClasspathPath(filepath.Join(home, "candidates", "tla")); err != nil {
			return nil, err
		}
	}
	asset := t.asset
	if t.name == "allium" {
		var err error
		asset, err = alliumAsset(goos, goarch)
		if err != nil {
			return nil, err
		}
	}
	if result, ok, err := checkExistingCandidate(ctx, home, t.name, spec, opts, nil); ok || err != nil {
		if err == nil && t.name == "tla" {
			err = validateTLAClasspathPath(result.InstallDir)
			if err != nil {
				return nil, err
			}
		}
		return result, err
	}
	versions, err := t.versions(ctx)
	var tag string
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("resolve %s: %w", t.name, ctx.Err())
		}
		if !formalExactVersionRegex.MatchString(spec) && !(t.name == "tla" && spec == "rolling") {
			return nil, fmt.Errorf("resolve %s: %w", t.name, err)
		}
		tag = spec
		if tag != "rolling" && !strings.HasPrefix(tag, "v") {
			tag = "v" + tag
		}
	} else {
		if formalExactVersionRegex.MatchString(spec) {
			var exact []string
			for _, candidate := range versions {
				if strings.TrimPrefix(candidate, "v") == strings.TrimPrefix(spec, "v") {
					exact = append(exact, candidate)
				}
			}
			versions = exact
		}
		tag, err = SelectBestVersion(versions, spec, opts.IncludePrerelease)
		if err != nil {
			if !formalExactVersionRegex.MatchString(spec) && !(t.name == "tla" && spec == "rolling") {
				return nil, err
			}
			tag = spec
			if tag != "rolling" && !strings.HasPrefix(tag, "v") {
				tag = "v" + tag
			}
		}
	}
	version := CleanVersion(tag)
	if idx := strings.IndexByte(tag, '+'); idx >= 0 {
		version += tag[idx:]
	}
	if !validFormalVersion(version, tag) && !(t.name == "tla" && version == "rolling" && tag == "rolling") {
		return nil, fmt.Errorf("invalid %s release tag %q", t.name, tag)
	}
	if t.name == "tla" {
		if err := validateTLAClasspathPath(filepath.Join(home, "candidates", "tla", version)); err != nil {
			return nil, err
		}
	}
	download := resolveBaseURL(t.base, mirror) + "/" + url.PathEscape(tag) + "/" + asset
	if t.name == "allium" {
		binary := "allium"
		if goos == "windows" {
			binary += ".exe"
		}
		return installArchiveTool(ctx, ArchiveInstallConfig{
			ToolName: t.name, VersionSpec: spec, NormalizedVer: version,
			DownloadURL: download, FileName: asset, DoguHome: home, Opts: opts,
			FindDirs:        func(dir string) (string, []string) { return dir, []string{dir} },
			RefreshCache:    opts.Force,
			ValidateArchive: func(ctx context.Context, cache string) error { return validateAlliumArchive(ctx, cache, binary) },
			PostInstall: func(result *InstallResult) error {
				info, err := os.Lstat(filepath.Join(result.InstallDir, binary))
				if err != nil {
					err = fmt.Errorf("allium archive has no %s: %w", binary, err)
					if !opts.Force {
						err = invalidFormalArchive(home, t.name, version, asset, err)
					}
					return err
				}
				if !info.Mode().IsRegular() {
					err := fmt.Errorf("allium archive has no executable %s", binary)
					if !opts.Force {
						err = invalidFormalArchive(home, t.name, version, asset, err)
					}
					return err
				}
				return os.Chmod(filepath.Join(result.InstallDir, binary), info.Mode().Perm()|0100)
			},
		})
	}
	return installBinaryTool(ctx, BinaryInstallConfig{
		ToolName: t.name, VersionSpec: spec, NormalizedVer: version,
		DownloadURL:   download,
		CacheFileName: t.asset, TargetBin: t.asset, DoguHome: home, Opts: opts,
		RefreshCache: opts.Force,
		PostInstall: func(result *InstallResult) error {
			if err := validateFormalJar(ctx, filepath.Join(result.InstallDir, t.asset), t.name); err != nil {
				if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					return err
				}
				if opts.Force {
					return err
				}
				if removeErr := os.Remove(filepath.Join(home, "cache", t.name, version, t.asset)); removeErr != nil && !os.IsNotExist(removeErr) {
					return errors.Join(err, fmt.Errorf("remove invalid JAR cache: %w", removeErr))
				}
				return err
			}
			launchers := map[string]string{"alloy": "-jar"}
			if t.name == "tla" {
				launchers = map[string]string{"tlc": "-cp", "sany": "-cp"}
			}
			for name, mode := range launchers {
				script := fmt.Sprintf("#!/bin/sh\nDIR=$(CDPATH= cd -- \"$(dirname -- \"$0\")\" && pwd)\nCLASSPATH=\"$DIR/%s:${CLASSPATH:-.}\"\nexec java %s \"$CLASSPATH\"", t.asset, mode)
				if name == "tlc" {
					script += " tlc2.TLC"
				} else if name == "sany" {
					script += " tla2sany.SANY"
				} else if name == "alloy" {
					script = fmt.Sprintf("#!/bin/sh\nDIR=$(CDPATH= cd -- \"$(dirname -- \"$0\")\" && pwd)\nexec java -jar \"$DIR/%s\" \"$@\"\n", t.asset)
					if err := os.WriteFile(filepath.Join(result.InstallDir, name), []byte(script), 0755); err != nil {
						return err
					}
					continue
				}
				script += " \"$@\"\n"
				if err := os.WriteFile(filepath.Join(result.InstallDir, name), []byte(script), 0755); err != nil {
					return err
				}
			}
			return nil
		},
	})
}

func validateTLAClasspathPath(path string) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if strings.Contains(path, ":") {
		return fmt.Errorf("TLA+ installation path cannot contain a colon: %s", path)
	}
	current, suffix := path, ""
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			resolved = filepath.Join(resolved, suffix)
			if strings.Contains(resolved, ":") {
				return fmt.Errorf("TLA+ installation path cannot contain a colon: %s", resolved)
			}
			return nil
		}
		if !os.IsNotExist(err) || filepath.Dir(current) == current {
			return fmt.Errorf("resolve TLA+ installation path: %w", err)
		}
		suffix = filepath.Join(filepath.Base(current), suffix)
		current = filepath.Dir(current)
	}
}

func validateAlliumArchive(ctx context.Context, path, binary string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.HasSuffix(path, ".zip") {
		archive, err := zip.OpenReader(path)
		if err != nil {
			return err
		}
		defer archive.Close()
		if len(archive.File) != 1 || archive.File[0].Name != binary || !archive.File[0].Mode().IsRegular() {
			return fmt.Errorf("expected a single regular %s file", binary)
		}
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	gz, err := gzip.NewReader(&formalContextReader{ctx: ctx, reader: file})
	if err != nil {
		return err
	}
	defer gz.Close()
	reader := tar.NewReader(&formalContextReader{ctx: ctx, reader: gz})
	header, err := reader.Next()
	if err != nil {
		return err
	}
	if header.Name != binary || (header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeRegA) {
		return fmt.Errorf("expected a single regular %s file", binary)
	}
	if _, err := reader.Next(); err != io.EOF {
		if err == nil {
			return fmt.Errorf("expected a single regular %s file", binary)
		}
		return err
	}
	_, err = io.Copy(io.Discard, &formalContextReader{ctx: ctx, reader: gz})
	return err
}

type formalContextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *formalContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

func validateTLAPSArchive(ctx context.Context, path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	gz, err := gzip.NewReader(&formalContextReader{ctx: ctx, reader: file})
	if err != nil {
		return err
	}
	defer gz.Close()
	reader := tar.NewReader(&formalContextReader{ctx: ctx, reader: gz})
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		header, err := reader.Next()
		if err == io.EOF {
			_, err = io.Copy(io.Discard, &formalContextReader{ctx: ctx, reader: gz})
			return err
		}
		if err != nil {
			return err
		}
		name := filepath.FromSlash(header.Name)
		clean := filepath.Clean(name)
		if filepath.IsAbs(name) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) ||
			(header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeRegA && header.Typeflag != tar.TypeDir) {
			return fmt.Errorf("unsafe TLAPS archive entry %q", header.Name)
		}
	}
}

func validFormalVersion(version, tag string) bool {
	return regexp.MustCompile(`^[0-9][0-9A-Za-z._-]*(?:\+[0-9A-Za-z.-]+)?$`).MatchString(version) &&
		regexp.MustCompile(`^[0-9A-Za-z._-]+(?:\+[0-9A-Za-z.-]+)?$`).MatchString(tag)
}

func validateFormalJar(ctx context.Context, path, name string) error {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return fmt.Errorf("invalid %s JAR: %w", name, err)
	}
	defer archive.Close()
	if len(archive.File) == 0 {
		return fmt.Errorf("invalid %s JAR: archive is empty", name)
	}
	for _, file := range archive.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		entry, err := file.Open()
		if err != nil {
			return fmt.Errorf("invalid %s JAR entry %s: %w", name, file.Name, err)
		}
		_, readErr := io.Copy(io.Discard, &formalContextReader{ctx: ctx, reader: entry})
		closeErr := entry.Close()
		if err := errors.Join(readErr, closeErr); err != nil {
			return fmt.Errorf("invalid %s JAR entry %s: %w", name, file.Name, err)
		}
	}
	if name == "tla" {
		var tlc, sany bool
		for _, file := range archive.File {
			tlc = tlc || file.Name == "tlc2/TLC.class"
			sany = sany || file.Name == "tla2sany/SANY.class"
		}
		if tlc && sany {
			return nil
		}
		return fmt.Errorf("invalid TLA+ JAR: required tool classes are missing")
	}
	for _, file := range archive.File {
		if strings.EqualFold(file.Name, "META-INF/MANIFEST.MF") {
			manifest, err := file.Open()
			if err != nil {
				return fmt.Errorf("invalid %s JAR manifest: %w", name, err)
			}
			main, err := manifestMainClass(&formalContextReader{ctx: ctx, reader: manifest})
			manifest.Close()
			if err != nil {
				return fmt.Errorf("invalid %s JAR manifest: %w", name, err)
			}
			if main == "" {
				break
			}
			class := strings.ReplaceAll(main, ".", "/") + ".class"
			for _, entry := range archive.File {
				if entry.Name == class {
					return nil
				}
			}
			return fmt.Errorf("invalid %s JAR: main class %s is missing", name, main)
		}
	}
	return fmt.Errorf("invalid %s JAR: executable manifest is missing", name)
}

func manifestMainClass(r io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(r, 1024*1024+1))
	if err != nil {
		return "", err
	}
	if len(data) > 1024*1024 {
		return "", fmt.Errorf("manifest exceeds size limit")
	}
	var name, main string
	var value []byte
	save := func() {
		if strings.EqualFold(name, "Main-Class") {
			main = string(value)
		}
	}
	remaining := string(data)
	for len(remaining) > 0 {
		end := strings.IndexAny(remaining, "\r\n")
		if end < 0 {
			if !strings.HasPrefix(remaining, " ") {
				save()
			}
			return main, nil
		}
		line := remaining[:end]
		delimiter := remaining[end]
		remaining = remaining[end+1:]
		if delimiter == '\r' && strings.HasPrefix(remaining, "\n") {
			remaining = remaining[1:]
		}
		if line == "" {
			save()
			return main, nil
		}
		if strings.HasPrefix(line, " ") {
			if name == "" {
				return "", fmt.Errorf("manifest continuation without a header")
			}
			value = append(value, line[1:]...)
			continue
		}
		save()
		key, content, ok := strings.Cut(line, ": ")
		if !ok || key == "" {
			return "", fmt.Errorf("invalid manifest header")
		}
		name = key
		value = append(value[:0], content...)
	}
	save()
	return main, nil
}

func invalidFormalArchive(home, name, version, asset string, cause error) error {
	cache := filepath.Join(home, "cache", name, version, asset)
	if err := os.Remove(cache); err != nil && !os.IsNotExist(err) {
		return errors.Join(cause, fmt.Errorf("remove invalid archive cache: %w", err))
	}
	return cause
}

func alliumAsset(goos, goarch string) (string, error) {
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[goarch]
	target := map[string]string{"linux": "unknown-linux-gnu.tar.gz", "darwin": "apple-darwin.tar.gz", "windows": "pc-windows-msvc.zip"}[goos]
	if arch == "" || target == "" || (goos == "windows" && goarch != "amd64") {
		return "", fmt.Errorf("no allium binary for %s/%s", goos, goarch)
	}
	return "allium-" + arch + "-" + target, nil
}

type tlapsTool struct{}

func (tlapsTool) Name() string { return "tlaps" }

type tlapsRelease struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name string `json:"name"`
	} `json:"assets"`
}

var tlapsAssetVersion = regexp.MustCompile(`^tlap[sm]-([0-9][0-9A-Za-z._-]*)-(?:x86_64|aarch64|arm64|i386)-`)

func tlapsReleases(ctx context.Context) ([]tlapsRelease, error) {
	var releases []tlapsRelease
	for page := 1; page <= 3; page++ {
		data, err := fetchReleaseData(ctx, fmt.Sprintf("https://api.github.com/repos/tlaplus/tlapm/releases?per_page=100&page=%d", page))
		if err != nil {
			return nil, err
		}
		var entries []tlapsRelease
		if err := json.Unmarshal(data, &entries); err != nil {
			return nil, err
		}
		releases = append(releases, entries...)
		if len(entries) < 100 {
			break
		}
	}
	return releases, nil
}

func tlapsVersions(releases []tlapsRelease) []string {
	var versions []string
	for _, release := range releases {
		for _, asset := range release.Assets {
			if match := tlapsAssetVersion.FindStringSubmatch(asset.Name); match != nil {
				version := match[1]
				if tlapsAssetMatches(asset.Name, version, "linux", "amd64") ||
					tlapsAssetMatches(asset.Name, version, "linux", "arm64") ||
					tlapsAssetMatches(asset.Name, version, "darwin", "arm64") {
					versions = append(versions, version)
				}
			}
		}
	}
	return versions
}

func tlapsVersionsForHost(releases []tlapsRelease, goos, goarch string) []string {
	var versions []string
	for _, release := range releases {
		for _, asset := range release.Assets {
			if match := tlapsAssetVersion.FindStringSubmatch(asset.Name); match != nil &&
				tlapsAssetMatches(asset.Name, match[1], goos, goarch) {
				versions = append(versions, match[1])
			}
		}
	}
	return versions
}

func (tlapsTool) Install(ctx context.Context, spec, home, mirror string, opts InstallOptions) (*InstallResult, error) {
	if err := recoverTLAPSBackups(ctx, home, spec, opts.IncludePrerelease); err != nil {
		return nil, err
	}
	if res, ok, err := checkExistingCandidate(ctx, home, "tlaps", spec, opts, nil); ok || err != nil {
		return res, err
	}
	releases, err := tlapsReleases(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolve tlaps: %w", err)
	}
	version, err := SelectBestVersion(tlapsVersionsForHost(releases, runtime.GOOS, runtime.GOARCH), spec, opts.IncludePrerelease)
	if err != nil {
		return nil, err
	}
	var releaseTag, asset string
	for _, release := range releases {
		for _, a := range release.Assets {
			if tlapsAssetMatches(a.Name, version, runtime.GOOS, runtime.GOARCH) {
				releaseTag, asset = release.TagName, a.Name
				break
			}
		}
		if asset != "" {
			break
		}
	}
	if asset == "" {
		return nil, fmt.Errorf("no tlaps %s binary for %s/%s", version, runtime.GOOS, runtime.GOARCH)
	}
	if !validFormalVersion(version, releaseTag) {
		return nil, fmt.Errorf("invalid tlaps release tag %q", releaseTag)
	}
	base := resolveBaseURL("https://github.com/tlaplus/tlapm/releases/download", mirror)
	download := base + "/" + url.PathEscape(releaseTag) + "/" + asset
	if strings.HasSuffix(asset, ".tar.gz") {
		return installArchiveTool(ctx, ArchiveInstallConfig{
			ToolName: "tlaps", VersionSpec: spec, NormalizedVer: version, DownloadURL: download,
			FileName: asset, DoguHome: home, Opts: opts,
			RefreshCache:    opts.Force,
			ValidateArchive: validateTLAPSArchive,
			PostInstall: func(result *InstallResult) error {
				info, err := os.Stat(filepath.Join(result.HomeDir, "bin", "tlapm"))
				if err != nil {
					err = fmt.Errorf("tlaps archive has no tlapm: %w", err)
					if opts.Force {
						return err
					}
					return invalidFormalArchive(home, "tlaps", version, asset, err)
				}
				if !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
					err := fmt.Errorf("tlaps archive has no executable tlapm")
					if opts.Force {
						return err
					}
					return invalidFormalArchive(home, "tlaps", version, asset, err)
				}
				return nil
			},
		})
	}
	return installTLAPSStable(ctx, spec, version, home, download, asset, opts)
}

func recoverTLAPSBackups(ctx context.Context, home, spec string, includePrerelease bool) error {
	versions := make(map[string]bool)
	for _, directory := range []string{".dogu-tlaps-backups", ".dogu-tlaps-work"} {
		entries, err := os.ReadDir(filepath.Join(home, "candidates", directory))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("read TLAPS recovery directory: %w", err)
		}
		for _, entry := range entries {
			version := entry.Name()
			if !entry.IsDir() || !validFormalVersion(version, version) {
				return fmt.Errorf("unexpected TLAPS recovery entry %q", version)
			}
			versions[version] = true
		}
	}
	for version := range versions {
		if !MatchVersion(version, spec) || (!includePrerelease && !IsRC(spec) && IsRC(version)) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		tryCtx, cancel := context.WithCancel(ctx)
		cancel()
		unlock, err := lockCandidate(tryCtx, home, "tlaps", version)
		if errors.Is(err, context.Canceled) && ctx.Err() == nil {
			continue
		}
		if err != nil {
			return err
		}
		lifetime, err := acquireTLAPSLifetimeLock(tryCtx, home, version)
		if errors.Is(err, context.Canceled) && ctx.Err() == nil {
			unlock()
			continue
		}
		if err != nil {
			unlock()
			return err
		}
		err = recoverTLAPSBackup(home, version)
		closeErr := lifetime.Close()
		unlock()
		if err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func recoverTLAPSBackup(home, version string) error {
	backup := filepath.Join(home, "candidates", ".dogu-tlaps-backups", version)
	dest := filepath.Join(home, "candidates", "tlaps", version)
	work := filepath.Join(home, "candidates", ".dogu-tlaps-work", version)
	journal := filepath.Join(work, ".dogu-refresh.json")
	data, err := os.ReadFile(journal)
	if err == nil {
		var transaction tlapsRefreshTransaction
		if err := json.Unmarshal(data, &transaction); err != nil {
			return fmt.Errorf("read TLAPS refresh transaction: %w", err)
		}
		if filepath.Base(transaction.Asset) != transaction.Asset || transaction.Asset == "." ||
			!regexp.MustCompile(`^\.dogu-refresh-[A-Za-z0-9]+$`).MatchString(transaction.StagingDir) {
			return fmt.Errorf("invalid TLAPS refresh transaction")
		}
		cacheDir := filepath.Join(home, "cache", "tlaps", version)
		stagingDir := filepath.Join(cacheDir, transaction.StagingDir)
		staged := filepath.Join(stagingDir, transaction.Asset)
		rollbackMarker := filepath.Join(work, ".dogu-refresh-rollback")
		_, rollbackErr := os.Stat(rollbackMarker)
		if rollbackErr != nil && !os.IsNotExist(rollbackErr) {
			return rollbackErr
		}
		_, stagedErr := os.Stat(staged)
		if stagedErr != nil && !os.IsNotExist(stagedErr) {
			return stagedErr
		}
		if rollbackErr == nil || stagedErr == nil {
			if err := os.WriteFile(rollbackMarker, nil, 0600); err != nil {
				return err
			}
			if transaction.HadPrevious {
				if _, err := os.Lstat(backup); err == nil {
					if err := os.RemoveAll(dest); err != nil {
						return err
					}
					if err := os.Rename(backup, dest); err != nil {
						return err
					}
				} else if !os.IsNotExist(err) {
					return err
				} else if !candidateComplete(dest) {
					return fmt.Errorf("missing previous TLAPS candidate during rollback")
				}
			} else if err := os.RemoveAll(dest); err != nil {
				return err
			}
		} else {
			cacheInfo, err := os.Stat(filepath.Join(cacheDir, transaction.Asset))
			if err != nil {
				return fmt.Errorf("cannot recover committed TLAPS cache: %w", err)
			}
			if !cacheInfo.Mode().IsRegular() {
				return fmt.Errorf("cannot recover committed TLAPS cache: not a regular file")
			}
			if !candidateComplete(dest) {
				if err := completeCandidate(dest); err != nil {
					return fmt.Errorf("complete recovered TLAPS candidate: %w", err)
				}
			}
			if err := os.RemoveAll(backup); err != nil {
				return err
			}
		}
		if err := cleanupTLAPSRefreshStaging(home, version); err != nil {
			return err
		}
		if err := os.RemoveAll(work); err != nil {
			return err
		}
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("read TLAPS refresh transaction: %w", err)
	}
	if _, err := os.Lstat(backup); err == nil {
		if candidateComplete(dest) {
			err = os.RemoveAll(backup)
		} else if err = os.RemoveAll(dest); err == nil {
			err = os.Rename(backup, dest)
		}
		if err != nil {
			return fmt.Errorf("recover TLAPS backup %s: %w", backup, err)
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect TLAPS backup %s: %w", backup, err)
	}
	if err := cleanupTLAPSRefreshStaging(home, version); err != nil {
		return err
	}
	if err := os.RemoveAll(work); err != nil {
		return fmt.Errorf("remove recovered TLAPS work directory %s: %w", work, err)
	}
	return nil
}

func cleanupTLAPSRefreshStaging(home, version string) error {
	cacheDir := filepath.Join(home, "cache", "tlaps", version)
	entries, err := os.ReadDir(cacheDir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read TLAPS cache: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() && regexp.MustCompile(`^\.dogu-refresh-[A-Za-z0-9]+$`).MatchString(entry.Name()) {
			if err := os.RemoveAll(filepath.Join(cacheDir, entry.Name())); err != nil {
				return fmt.Errorf("remove orphaned TLAPS refresh: %w", err)
			}
		}
	}
	return nil
}

type tlapsRefreshTransaction struct {
	Asset       string
	StagingDir  string
	HadPrevious bool
}

func tlapsAssetMatches(asset, version, goos, goarch string) bool {
	if goos == "linux" && goarch == "amd64" && asset == "tlaps-"+version+"-x86_64-linux-gnu-inst.bin" {
		return true
	}
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[goarch]
	osName := "linux-gnu"
	if goos == "darwin" && goarch == "arm64" {
		arch, osName = "arm64", "darwin"
	} else if goos != "linux" {
		return false
	}
	return arch != "" && asset == fmt.Sprintf("tlapm-%s-%s-%s.tar.gz", version, arch, osName)
}

func installTLAPSStable(ctx context.Context, spec, version, home, download, asset string, opts InstallOptions) (res *InstallResult, err error) {
	dest, err := filepath.Abs(filepath.Join(home, "candidates", "tlaps", version))
	if err != nil {
		return nil, err
	}
	if !regexp.MustCompile(`^/[A-Za-z0-9_./+-]+$`).MatchString(dest) {
		return nil, fmt.Errorf("TLAPS installer requires a path without spaces or shell-special characters: %s", dest)
	}
	unlock, err := lockCandidate(ctx, home, "tlaps", version)
	if err != nil {
		return nil, err
	}
	defer unlock()
	lifetime, err := acquireTLAPSLifetimeLock(ctx, home, version)
	if err != nil {
		return nil, err
	}
	defer func() {
		if lifetime != nil {
			_ = lifetime.Close()
		}
	}()
	if err = recoverTLAPSBackup(home, version); err != nil {
		return nil, err
	}
	if !opts.Force && candidateComplete(dest) {
		return buildResultFromDir("tlaps", spec, dest), nil
	}
	work := filepath.Join(home, "candidates", ".dogu-tlaps-work", version)
	if err = os.MkdirAll(work, 0755); err != nil {
		return nil, err
	}
	preserveWork := false
	defer func() {
		if !preserveWork {
			if cleanupErr := os.RemoveAll(work); cleanupErr != nil {
				err = errors.Join(err, fmt.Errorf("remove TLAPS temporary files: %w", cleanupErr))
			}
		}
	}()
	cacheFile := filepath.Join(home, "cache", "tlaps", version, asset)
	sourceCache, commitCache, cleanupCache, err := prepareRefreshCache(cacheFile, opts.Force)
	if err != nil {
		return nil, err
	}
	defer func() {
		if !preserveWork {
			err = errors.Join(err, cleanupCache())
		}
	}()
	if err = downloader.SaveSingleBinary(ctx, download, sourceCache, work, asset, downloader.WithRewriteRule(opts.RewriteRules)); err != nil {
		return nil, err
	}
	invalidInstaller := func(cause error) error {
		if opts.Force {
			return cause
		}
		return invalidFormalArchive(home, "tlaps", version, asset, cause)
	}
	backup := filepath.Join(home, "candidates", ".dogu-tlaps-backups", version)
	if err = os.MkdirAll(filepath.Dir(backup), 0755); err != nil {
		return nil, err
	}
	hadPrevious := false
	committed := false
	safeRollback := true
	if _, statErr := os.Lstat(dest); statErr == nil {
		if err = os.Rename(dest, backup); err != nil {
			return nil, err
		}
		hadPrevious = true
	} else if !os.IsNotExist(statErr) {
		return nil, statErr
	}
	defer func() {
		if err != nil && !committed && safeRollback {
			journal := filepath.Join(work, ".dogu-refresh.json")
			if _, statErr := os.Stat(journal); statErr == nil {
				if markerErr := os.WriteFile(filepath.Join(work, ".dogu-refresh-rollback"), nil, 0600); markerErr != nil {
					err = errors.Join(err, fmt.Errorf("mark TLAPS refresh rollback: %w", markerErr))
					preserveWork = true
					return
				}
			} else if !os.IsNotExist(statErr) {
				err = errors.Join(err, fmt.Errorf("inspect TLAPS refresh transaction: %w", statErr))
				preserveWork = true
				return
			}
			if cleanupErr := os.RemoveAll(dest); cleanupErr != nil {
				err = errors.Join(err, fmt.Errorf("remove failed TLAPS candidate: %w", cleanupErr))
				preserveWork = true
			}
			if hadPrevious {
				if restoreErr := os.Rename(backup, dest); restoreErr != nil {
					err = errors.Join(err, fmt.Errorf("restore previous TLAPS candidate from %s: %w", backup, restoreErr))
					preserveWork = true
				}
			}
		}
	}()
	if err = os.MkdirAll(dest, 0755); err != nil {
		return nil, err
	}
	if err = os.WriteFile(filepath.Join(dest, ".dogu-incomplete"), nil, 0644); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, filepath.Join(work, asset), "-d", dest)
	independentFailure := configureToolProcess(cmd)
	cmd.ExtraFiles = append(cmd.ExtraFiles, lifetime)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err = cmd.Start(); err != nil {
		err = fmt.Errorf("start tlaps installer: %w", err)
		if ctx.Err() == nil {
			err = invalidInstaller(err)
		}
		return nil, err
	}
	waitErr := cmd.Wait()
	stopErr := stopToolProcessGroup(cmd)
	closeErr := lifetime.Close()
	lifetime = nil
	waitCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	lifetime, err = acquireTLAPSLifetimeLock(waitCtx, home, version)
	cancel()
	if err != nil {
		safeRollback = false
		preserveWork = true
		return nil, errors.Join(waitErr, stopErr, closeErr, fmt.Errorf("wait for TLAPS installer descendants before recovery: %w", err))
	}
	err = errors.Join(waitErr, stopErr, closeErr)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("tlaps installer canceled: %w\n%s", errors.Join(ctxErr, independentFailure(waitErr), stopErr, closeErr), output.String())
		}
		return nil, fmt.Errorf("tlaps installer failed: %w\n%s", err, output.String())
	}
	info, err := os.Stat(filepath.Join(dest, "bin", "tlapm"))
	if err != nil {
		return nil, invalidInstaller(fmt.Errorf("tlaps installer did not create tlapm: %w", err))
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return nil, invalidInstaller(fmt.Errorf("tlaps installer did not create an executable tlapm file"))
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if err = prepareCandidateCompletion(dest); err != nil {
		return nil, err
	}
	if opts.Force {
		transaction := tlapsRefreshTransaction{Asset: asset, StagingDir: filepath.Base(filepath.Dir(sourceCache)), HadPrevious: hadPrevious}
		var data []byte
		data, err = json.Marshal(transaction)
		if err != nil {
			return nil, err
		}
		tempJournal := filepath.Join(work, ".dogu-refresh.tmp")
		if err = os.WriteFile(tempJournal, data, 0600); err != nil {
			return nil, err
		}
		if err = os.Rename(tempJournal, filepath.Join(work, ".dogu-refresh.json")); err != nil {
			return nil, err
		}
	}
	if err = commitCache(); err != nil {
		return nil, err
	}
	if opts.Force {
		safeRollback = false
	}
	if err = os.Remove(filepath.Join(dest, ".dogu-incomplete")); err != nil {
		if opts.Force {
			preserveWork = true
		}
		return nil, err
	}
	committed = true
	if hadPrevious {
		if err = os.RemoveAll(backup); err != nil {
			return nil, fmt.Errorf("remove previous TLAPS backup: %w", err)
		}
	}
	return buildResultFromDir("tlaps", spec, dest), nil
}
