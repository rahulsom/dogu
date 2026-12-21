package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type refreshTransaction struct {
	Asset, CacheStage, InstallStage string
	HadPrevious                     bool
}

var refreshStageName = regexp.MustCompile(`^\.dogu-refresh-[A-Za-z0-9]+$`)
var installStageName = regexp.MustCompile(`^\.dogu-install-[A-Za-z0-9]+$`)

func refreshTransactionDir(home, tool, version string) string {
	return filepath.Join(home, "candidates", ".dogu-refresh-transactions", tool, version)
}

func recoverRefreshTransactions(ctx context.Context, home, tool, spec string, includePrerelease bool) error {
	base := filepath.Join(home, "candidates", ".dogu-refresh-transactions", tool)
	entries, err := os.ReadDir(base)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read refresh transactions: %w", err)
	}
	for _, entry := range entries {
		version := entry.Name()
		if !entry.IsDir() {
			return fmt.Errorf("invalid refresh transaction %q", version)
		}
		_, isFormal := formalDefinition(tool)
		if isFormal && formalExactVersionRegex.MatchString(spec) {
			if version != strings.TrimPrefix(spec, "v") {
				continue
			}
		} else if !MatchVersion(version, spec) || (!includePrerelease && !IsRC(spec) && IsRC(version)) {
			continue
		}
		lockCtx := ctx
		cancel := func() {}
		if !isFormal || !formalExactVersionRegex.MatchString(spec) {
			lockCtx, cancel = context.WithCancel(ctx)
			cancel()
		}
		unlock, err := lockCandidate(lockCtx, home, tool, version)
		cancel()
		if errors.Is(err, context.Canceled) && ctx.Err() == nil {
			continue
		}
		if err != nil {
			return err
		}
		err = recoverRefreshTransaction(home, tool, version)
		unlock()
		if err != nil {
			return err
		}
	}
	return nil
}

func recoverRefreshTransaction(home, tool, version string) error {
	dir := refreshTransactionDir(home, tool, version)
	data, err := os.ReadFile(filepath.Join(dir, "journal"))
	if os.IsNotExist(err) {
		return os.RemoveAll(dir)
	}
	if err != nil {
		return fmt.Errorf("read refresh transaction: %w", err)
	}
	var tx refreshTransaction
	if err := json.Unmarshal(data, &tx); err != nil {
		return fmt.Errorf("decode refresh transaction: %w", err)
	}
	if filepath.Base(tx.Asset) != tx.Asset || tx.Asset == "." ||
		!refreshStageName.MatchString(tx.CacheStage) || !installStageName.MatchString(tx.InstallStage) {
		return fmt.Errorf("invalid refresh transaction")
	}
	dest := filepath.Join(home, "candidates", tool, version)
	backup := filepath.Join(dir, "backup")
	cacheDir := filepath.Join(home, "cache", tool, version)
	staged := filepath.Join(cacheDir, tx.CacheStage, tx.Asset)
	rollback := filepath.Join(dir, "rollback")
	_, rollbackErr := os.Stat(rollback)
	if rollbackErr != nil && !os.IsNotExist(rollbackErr) {
		return rollbackErr
	}
	_, stagedErr := os.Stat(staged)
	if stagedErr != nil && !os.IsNotExist(stagedErr) {
		return stagedErr
	}
	if rollbackErr == nil || stagedErr == nil {
		if err := os.WriteFile(rollback, nil, 0600); err != nil {
			return err
		}
		if tx.HadPrevious {
			if _, err := os.Lstat(backup); err == nil {
				if err := os.RemoveAll(dest); err != nil {
					return err
				}
				if err := os.Rename(backup, dest); err != nil {
					return err
				}
			} else if !os.IsNotExist(err) {
				return err
			} else if _, err := os.Lstat(dest); err != nil {
				return fmt.Errorf("missing previous candidate: %w", err)
			}
		} else if err := os.RemoveAll(dest); err != nil {
			return err
		}
	} else {
		if info, err := os.Stat(filepath.Join(cacheDir, tx.Asset)); err != nil {
			return fmt.Errorf("inspect committed cache: %w", err)
		} else if !info.Mode().IsRegular() {
			return fmt.Errorf("committed cache is not a regular file")
		}
		if !candidateComplete(dest) {
			if err := completeCandidate(dest); err != nil {
				return fmt.Errorf("complete recovered candidate: %w", err)
			}
		}
	}
	if err := os.RemoveAll(filepath.Join(cacheDir, tx.CacheStage)); err != nil {
		return err
	}
	if err := os.RemoveAll(filepath.Join(home, tx.InstallStage)); err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

func publishRefreshedCandidate(home, tool, version, stage, dest, stagedCache string, commit func() error) (bool, error) {
	if _, err := os.Stat(stagedCache); err != nil {
		return false, err
	}
	if err := os.WriteFile(filepath.Join(stage, ".dogu-incomplete"), nil, 0644); err != nil {
		return false, err
	}
	if err := prepareCandidateCompletion(stage); err != nil {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return false, err
	}
	hadPrevious := false
	if _, err := os.Lstat(dest); err == nil {
		hadPrevious = true
	} else if !os.IsNotExist(err) {
		return false, err
	}
	dir := refreshTransactionDir(home, tool, version)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return false, err
	}
	tx := refreshTransaction{filepath.Base(stagedCache), filepath.Base(filepath.Dir(stagedCache)), filepath.Base(stage), hadPrevious}
	data, err := json.Marshal(tx)
	if err != nil {
		return false, err
	}
	temp := filepath.Join(dir, "journal.tmp")
	if err := os.WriteFile(temp, data, 0600); err != nil {
		return false, err
	}
	if err := os.Rename(temp, filepath.Join(dir, "journal")); err != nil {
		return false, err
	}
	fail := func(cause error) (bool, error) {
		recoveryErr := recoverRefreshTransaction(home, tool, version)
		return recoveryErr != nil, errors.Join(cause, recoveryErr)
	}
	if hadPrevious {
		if err := os.Rename(dest, filepath.Join(dir, "backup")); err != nil {
			return fail(err)
		}
	}
	if err := os.Rename(stage, dest); err != nil {
		return fail(err)
	}
	if err := commit(); err != nil {
		return fail(err)
	}
	if err := os.Remove(filepath.Join(dest, ".dogu-incomplete")); err != nil {
		return fail(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		return true, fmt.Errorf("remove refresh transaction: %w", err)
	}
	return false, nil
}
