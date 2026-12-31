package main

import (
	"context"
	"encoding/json"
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
	if len(os.Args) == 2 && os.Args[1] == "--diagnose" {
		_, trust := selfupdate.ConfiguredTrust()
		_ = json.NewEncoder(os.Stdout).Encode(struct {
			Build selfupdate.Build       `json:"build"`
			Trust selfupdate.TrustReport `json:"trust"`
		}{selfupdate.CurrentBuild(), trust})
		return
	}
	f := flag.NewFlagSet("coordica-updater", flag.ContinueOnError)
	target := f.String("target", "", "Dedicated Coordica executable, separate from this updater")
	data := f.String("data", "", "Dedicated managed data directory")
	role := f.String("role", "serve", "Dedicated role: serve or runner")
	if err := f.Parse(os.Args[1:]); err != nil {
		os.Exit(2)
	}
	if *target == "" || *data == "" || (*role != "serve" && *role != "runner") {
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
	args := append([]string{*role, "--data", dataPath}, f.Args()...)
	key, trust := selfupdate.ConfiguredTrust()
	if len(key) == 0 {
		fmt.Fprintf(os.Stderr, "supervisor trusted release key unavailable (%s); inspect --diagnose and trusted setup guidance\n", trust.Source)
		os.Exit(1)
	}
	if err = selfupdate.Supervise(ctx, selfupdate.SupervisorConfig{Target: targetPath, Data: dataPath, APIVersion: domain.APIVersion, Args: args, Key: key, Stdout: os.Stdout, Stderr: os.Stderr}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
