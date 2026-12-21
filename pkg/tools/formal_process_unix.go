//go:build linux || darwin

package tools

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
)

func configureToolProcess(cmd *exec.Cmd) func(error) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}

		return err
	}
	cmd.WaitDelay = 5 * time.Second
	return func(err error) error { return independentToolFailure(cmd, err) }
}

func stopToolProcessGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

func independentToolFailure(cmd *exec.Cmd, err error) error {
	if cmd.ProcessState == nil {
		return err
	}
	status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus)
	if !ok {
		return err
	}
	if status.Exited() && status.ExitStatus() != 0 {
		return err
	}
	if status.Signaled() && status.Signal() != syscall.SIGKILL {
		return err
	}
	return nil
}
