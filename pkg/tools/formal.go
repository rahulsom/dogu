package tools

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/dogu-dev/dogu/pkg/downloader"
)

type formalTool struct {
	toolDefinition
	repo, command string
}

func init() {
	for _, tool := range formalTools {
		Register(tool)
	}
}

func (t formalTool) Name() string { return t.name }

type formalRelease struct {
	Tag        string `json:"tag_name"`
	Prerelease bool   `json:"prerelease"`
	Assets     []struct {
		Name string `json:"name"`
	} `json:"assets"`
}

var formalReleaseTag = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?$`)

func (t formalTool) supports(goos, goarch string) bool {
	switch goos {
	case "linux":
		return goarch == "amd64" || goarch == "arm64"
	case "darwin":
		return goarch == "arm64" || (goarch == "amd64" && t.name != "tlaps")
	case "windows":
		return t.name != "tlaps" && (goarch == "amd64" ||
			(goarch == "arm64" && (t.name == "tla" || t.name == "alloy" || t.name == "apalache")))
	default:
		return false
	}
}

func (t formalTool) assetFor(release formalRelease, goos, goarch string) string {
	version := CleanVersion(release.Tag)
	asset, _, _, _, _ := t.expand(version, goos, goarch)
	if t.name == "tlaps" && goos == "darwin" {
		asset = "tlapm-" + version + "-arm64-darwin.tar.gz"
	}
	for _, candidate := range release.Assets {
		if candidate.Name == asset {
			return asset
		}
	}
	return ""
}

func (t formalTool) releases(ctx context.Context, goos, goarch, exactVersion string) ([]formalRelease, error) {
	if !t.supports(goos, goarch) {
		return nil, fmt.Errorf("%s has no distribution for %s/%s", t.name, goos, goarch)
	}

	var releases []formalRelease
	for page := 1; ; page++ {
		endpoint := fmt.Sprintf("https://api.github.com/repos/%s/releases?per_page=100&page=%d", t.repo, page)
		data, err := fetchReleaseData(ctx, endpoint)
		if err != nil {
			return nil, err
		}
		var entries []formalRelease
		if err := json.Unmarshal(data, &entries); err != nil {
			return nil, err
		}
		for _, release := range entries {
			if !formalReleaseTag.MatchString(release.Tag) || t.assetFor(release, goos, goarch) == "" {
				continue
			}
			if exactVersion != "" {
				if CleanVersion(release.Tag) == exactVersion {
					return []formalRelease{release}, nil
				}
				continue
			}
			releases = append(releases, release)
		}
		if len(entries) < 100 {
			return releases, nil
		}
	}
}

func (t formalTool) versions(ctx context.Context) ([]string, error) {
	releases, err := t.releases(ctx, runtime.GOOS, runtime.GOARCH, "")
	if err != nil {
		return nil, err
	}
	var versions []string
	for _, release := range releases {
		versions = append(versions, CleanVersion(release.Tag))
	}
	return versions, nil
}

func (t formalTool) installDirs(dir string) (string, []string) {
	if t.binary != "" || t.name == "allium" {
		return dir, []string{dir}
	}
	home := downloader.FindSubDirWithDir(dir, "bin")
	return home, []string{filepath.Join(home, "bin")}
}

func (t formalTool) Install(ctx context.Context, spec, home, mirror string, opts InstallOptions) (*InstallResult, error) {
	goos, goarch := runtime.GOOS, runtime.GOARCH
	if !t.supports(goos, goarch) {
		return nil, fmt.Errorf("%s has no distribution for %s/%s", t.name, goos, goarch)
	}
	exact := formalReleaseTag.MatchString(spec)
	candidateSpec := spec
	if exact {
		candidateSpec = CleanVersion(spec)
	}
	result, reused, err := checkExistingCandidate(ctx, home, t.name, candidateSpec, opts, func(result *InstallResult) error {
		result.RequestedVer = spec
		result.HomeDir, result.BinDirs = t.installDirs(result.InstallDir)
		result.EnvVars = buildEnvVars(t.name, result.NormalizedVer, result.HomeDir, nil, nil)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if reused && (!exact || result.NormalizedVer == candidateSpec) {
		return result, nil
	}
	if opts.Offline {
		return nil, offlineCandidateError(t.name, spec)
	}

	var exactVersion string
	if exact {
		exactVersion = candidateSpec
	}
	releases, err := t.releases(ctx, goos, goarch, exactVersion)
	if err != nil {
		return nil, fmt.Errorf("resolve %s: %w", t.name, err)
	}
	var tags []string
	assets := make(map[string]string)
	for _, release := range releases {
		sameVersion := CleanVersion(release.Tag) == candidateSpec
		if !opts.IncludePrerelease && release.Prerelease && !sameVersion {
			continue
		}
		tags = append(tags, release.Tag)
		assets[release.Tag] = t.assetFor(release, goos, goarch)
	}
	tag, err := SelectBestVersion(tags, spec, opts.IncludePrerelease)
	if err != nil {
		if t.name == "tlaps" && spec == "" && !opts.IncludePrerelease {
			return nil, fmt.Errorf("resolve tlaps: %w (use --prerelease to include upstream prerelease archives)", err)
		}
		return nil, fmt.Errorf("resolve %s: %w", t.name, err)
	}

	version := CleanVersion(tag)
	asset := assets[tag]
	download := resolveBaseURL("https://github.com/"+t.repo+"/releases/download", mirror) + "/" + url.PathEscape(tag) + "/" + asset
	cache := filepath.Join(home, "cache", t.name, version, asset)
	if t.binary != "" {
		_, _, binary, _, _ := t.expand(version, goos, goarch)
		return installBinaryTool(ctx, BinaryInstallConfig{
			ToolName: t.name, VersionSpec: spec, NormalizedVer: version, DownloadURL: download,
			CacheFileName: asset, TargetBin: binary, DoguHome: home, Opts: opts,
			PostInstall: func(result *InstallResult) error {
				if !strings.HasSuffix(asset, ".jar") {
					return nil
				}
				if err := t.validateJar(filepath.Join(result.InstallDir, asset)); err != nil {
					return discardFormalCache(cache, err)
				}
				return t.writeLaunchers(result.InstallDir, asset, goos)
			},
		})
	}

	command := t.command
	if goos == "windows" {
		command += ".exe"
		if t.name == "apalache" {
			command = "apalache-mc.bat"
		}
	}
	return installArchiveTool(ctx, ArchiveInstallConfig{
		ToolName: t.name, VersionSpec: spec, NormalizedVer: version, DownloadURL: download,
		FileName: asset, DoguHome: home, Opts: opts, FindDirs: t.installDirs,
		RefreshOnForce: t.name == "tlaps",
		PostInstall: func(result *InstallResult) error {
			binary := filepath.Join(result.BinDirs[0], command)
			info, err := os.Stat(binary)
			if err != nil || !info.Mode().IsRegular() {
				return discardFormalCache(cache, fmt.Errorf("%s archive has no %s launcher", t.name, command))
			}
			if goos != "windows" && info.Mode()&0111 == 0 {
				return os.Chmod(binary, info.Mode().Perm()|0100)
			}
			return nil
		},
	})
}

func discardFormalCache(cache string, cause error) error {
	if err := os.Remove(cache); err != nil && !os.IsNotExist(err) {
		return errors.Join(cause, err)
	}
	return cause
}

func (t formalTool) validateJar(path string) error {
	jar, err := zip.OpenReader(path)
	if err != nil {
		return fmt.Errorf("invalid %s JAR: %w", t.name, err)
	}
	defer jar.Close()
	required := []string{"META-INF/MANIFEST.MF"}
	if t.name == "tla" {
		required = []string{"tlc2/TLC.class", "tla2sany/SANY.class"}
	}
	for _, entry := range required {
		file, err := jar.Open(entry)
		if err != nil {
			return fmt.Errorf("invalid %s JAR: missing %s", t.name, entry)
		}
		file.Close()
	}
	return nil
}

func (t formalTool) writeLaunchers(dir, jar, goos string) error {
	launchers := map[string]string{"alloy": ""}
	if t.name == "tla" {
		launchers = map[string]string{"tlc": "tlc2.TLC", "sany": "tla2sany.SANY", "pcal": "pcal.trans"}
	}
	for name, class := range launchers {
		args := fmt.Sprintf("-jar \"$DIR/%s\"", jar)
		if class != "" {
			args = fmt.Sprintf("-cp \"$DIR/%s:${CLASSPATH:-.}\" %s", jar, class)
		}
		script := "#!/bin/sh\nDIR=$(CDPATH= cd -- \"$(dirname -- \"$0\")\" && pwd) || exit\nexec java " + args + " \"$@\"\n"
		if goos == "windows" {
			name += ".bat"
			args = fmt.Sprintf("-jar \"%%~dp0%s\"", jar)
			if class != "" {
				args = fmt.Sprintf("-cp \"%%~dp0%s;.;%%CLASSPATH%%\" %s", jar, class)
			}
			script = "@echo off\r\njava " + args + " %*\r\n"
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0755); err != nil {
			return err
		}
	}
	return nil
}
