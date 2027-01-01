package selfupdate

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
)

var ErrSupervisorUsage = errors.New("supervisor command usage")

// SupervisorCLI gives the signed Coordica executable and the standalone
// updater the same foreground launch contract. It cannot change an existing
// launcher, schedule startup, or stop existing processes. The supervisor and
// installed target must be different regular executable files.
func SupervisorCLI(ctx context.Context, args []string, apiVersion string, stdout, stderr io.Writer) error {
	if len(args) == 1 && args[0] == "--diagnose" {
		_, trust := ConfiguredTrust()
		return json.NewEncoder(stdout).Encode(struct {
			Build Build       `json:"build"`
			Trust TrustReport `json:"trust"`
		}{CurrentBuild(), trust})
	}
	f := flag.NewFlagSet("coordica supervise", flag.ContinueOnError)
	f.SetOutput(stderr)
	target := f.String("target", "", "Dedicated installed Coordica executable, different from this signed supervisor copy")
	data := f.String("data", "", "Original dedicated managed data directory")
	role := f.String("role", "serve", "Dedicated role: serve or runner")
	if err := f.Parse(args); err != nil {
		return fmt.Errorf("%w: %v", ErrSupervisorUsage, err)
	}
	if *target == "" || *data == "" || (*role != "serve" && *role != "runner") {
		f.Usage()
		return fmt.Errorf("%w: requires --target --data [--role serve|runner] -- original role flags", ErrSupervisorUsage)
	}
	targetPath, err := filepath.Abs(*target)
	if err != nil {
		return err
	}
	dataPath, err := filepath.Abs(*data)
	if err != nil {
		return err
	}
	launch := append([]string{*role, "--data", dataPath}, f.Args()...)
	key, trust := ConfiguredTrust()
	if len(key) == 0 {
		return fmt.Errorf("supervisor trusted release key unavailable (%s); inspect --diagnose and trusted setup guidance", trust.Source)
	}
	return Supervise(ctx, SupervisorConfig{Target: targetPath, Data: dataPath, APIVersion: apiVersion, Args: launch, Key: key, Stdout: stdout, Stderr: stderr})
}
