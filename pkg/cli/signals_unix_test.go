//go:build !windows

package cli

import (
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"testing"
)

func TestIgnoredProvisioningSignal(t *testing.T) {
	if os.Getenv("DOGU_IGNORE_SIGNAL_HELPER") == "1" {
		signal.Ignore(syscall.SIGHUP)
		for _, sig := range watchedProvisioningSignals() {
			if sig == syscall.SIGHUP {
				t.Fatal("ignored SIGHUP is watched")
			}
		}
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestIgnoredProvisioningSignal$")
	cmd.Env = append(os.Environ(), "DOGU_IGNORE_SIGNAL_HELPER=1")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("signal helper: %v: %s", err, output)
	}
}
