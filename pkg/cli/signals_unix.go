//go:build !windows

package cli

import (
	"os"
	"syscall"
)

func provisioningSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT}
}
