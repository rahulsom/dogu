//go:build !linux && !darwin

package tools

import (
	"context"
	"fmt"
	"os"
)

func acquireTLAPSLifetimeLock(context.Context, string, string) (*os.File, error) {
	return nil, fmt.Errorf("TLAPS stable installer is unsupported on this platform")
}
