package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"coordica/internal/domain"
	"coordica/internal/selfupdate"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := selfupdate.SupervisorCLI(ctx, os.Args[1:], domain.APIVersion, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		if errors.Is(err, selfupdate.ErrSupervisorUsage) {
			os.Exit(2)
		}
		os.Exit(1)
	}
}
