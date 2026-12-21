package cli

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestCancellationOnlyWrappedJoin(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{fmt.Errorf("install: %w", errors.Join(context.Canceled, errors.New("rollback failed"))), false},
		{fmt.Errorf("install: %w", errors.Join(context.Canceled, context.DeadlineExceeded)), true},
	} {
		if got := isCancellationOnlyError(tc.err); got != tc.want {
			t.Errorf("%v: got %v, want %v", tc.err, got, tc.want)
		}
	}
}
