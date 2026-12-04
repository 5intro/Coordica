//go:build !linux

package main

import (
	"context"
	"errors"
)

func runtimeDshSession(context.Context, []string) error {
	return errors.New("the controlled dsh runtime-session requires Linux")
}
