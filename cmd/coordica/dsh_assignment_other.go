//go:build !linux

package main

import (
	"context"
	"errors"

	"coordica/internal/runner"
)

func configureDSHAssignment(context.Context, *runner.Runner) error {
	return errors.New("assigned DSH loopback fixtures require Linux")
}
