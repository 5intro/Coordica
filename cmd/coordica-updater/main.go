package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"coordica/internal/domain"
	"coordica/internal/selfupdate"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	f := flag.NewFlagSet("coordica-updater", flag.ContinueOnError)
	target := f.String("target", "", "Dedicated Coordica executable, separate from this updater")
	data := f.String("data", "", "Dedicated Center data directory")
	if err := f.Parse(os.Args[1:]); err != nil {
		os.Exit(2)
	}
	if *target == "" || *data == "" {
		f.Usage()
		os.Exit(2)
	}
	targetPath, err := filepath.Abs(*target)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	dataPath, err := filepath.Abs(*data)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	args := append([]string{"serve", "--data", dataPath}, f.Args()...)
	if err = selfupdate.Supervise(ctx, selfupdate.SupervisorConfig{Target: targetPath, Data: dataPath, APIVersion: domain.APIVersion, Args: args, Key: selfupdate.ConfiguredKey(), Stdout: os.Stdout, Stderr: os.Stderr}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
