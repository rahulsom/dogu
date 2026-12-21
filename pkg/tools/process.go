package tools

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
)

func runToolCommand(ctx context.Context, cmd *exec.Cmd) ([]byte, error) {
	independentFailure := configureToolProcess(cmd)
	output, err := cmd.CombinedOutput()
	stopErr := stopToolProcessGroup(cmd)
	if stopErr != nil {
		err = errors.Join(err, fmt.Errorf("stop %s process group: %w", cmd.Path, stopErr))
	}
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return output, fmt.Errorf("%s: %w\n%s", cmd.Path, errors.Join(ctxErr, cmd.Err, independentFailure(err), stopErr), output)
		}
		return output, fmt.Errorf("%s: %w\n%s", cmd.Path, err, output)
	}
	return output, nil
}
