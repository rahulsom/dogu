//go:build !windows

package cli

import "os/exec"

func commandForExecution(path string, args []string) (*exec.Cmd, error) {
	return exec.Command(path, args...), nil
}
