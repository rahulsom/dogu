//go:build !linux && !darwin

package tools

import (
	"context"
	"errors"
	"os/exec"
	"sync/atomic"
	"time"
)

func configureToolProcess(cmd *exec.Cmd) func(error) error {
	cmd.WaitDelay = 5 * time.Second
	var killed atomic.Bool
	cancel := cmd.Cancel
	if cancel != nil {
		cmd.Cancel = func() error {
			err := cancel()
			if err == nil {
				killed.Store(true)
			}
			return err
		}
	}
	return func(err error) error {
		if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() != 0 &&
			(!killed.Load() || cmd.ProcessState.ExitCode() != 1) {
			return err
		}
		if cmd.ProcessState == nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return nil
	}
}

func stopToolProcessGroup(cmd *exec.Cmd) error { return nil }
