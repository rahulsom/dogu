//go:build !windows

package cli_test

import (
	"errors"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

func configureExampleProcess(cmd *exec.Cmd) func() {
	var mu sync.Mutex
	var timer *time.Timer
	stopped := false
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		mu.Lock()
		timer = time.AfterFunc(3*time.Second, func() {
			mu.Lock()
			defer mu.Unlock()
			if !stopped {
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			}
		})
		mu.Unlock()
		return err
	}
	cmd.WaitDelay = 5 * time.Second
	return func() {
		mu.Lock()
		defer mu.Unlock()
		stopped = true
		if timer != nil {
			timer.Stop()
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
	}
}
