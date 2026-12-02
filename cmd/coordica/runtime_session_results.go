package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"time"

	"coordica/internal/runtime"
	"coordica/internal/store"
)

const localResultReader = "local-results"

func readRuntimeResultToken(input io.Reader) (string, error) {
	token, err := io.ReadAll(io.LimitReader(input, 513))
	if err != nil || len(token) < 32 || len(token) > 512 {
		return "", runtime.ErrForbidden
	}
	return string(token), nil
}

func runtimeSessionResults(ctx context.Context, args []string) error {
	f := flag.NewFlagSet("runtime-session results", flag.ContinueOnError)
	data := f.String("data", "", "Existing absolute runtime data directory")
	principal := f.String("principal", "", "Preconfigured runtime reader principal whose token is supplied on stdin")
	var request runtime.ReadRunResultsRequest
	f.StringVar(&request.TaskID, "task", "", "Exact logical task ID")
	f.StringVar(&request.RunID, "run", "", "Exact logical run ID")
	f.Int64Var(&request.RunGeneration, "run-generation", 0, "Exact logical run generation")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || !filepath.IsAbs(*data) || *principal == "" ||
		request.TaskID == "" || request.RunID == "" || request.RunGeneration <= 0 {
		return errors.New("runtime-session results requires absolute --data, --principal, --task, --run and --run-generation")
	}
	token, err := readRuntimeResultToken(os.Stdin)
	if err != nil {
		return err
	}
	read, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	db, err := store.OpenReadOnly(read, filepath.Join(*data, "runtime.db"))
	if err != nil {
		return errors.New("runtime-session results cannot open an existing runtime ledger")
	}
	credential := runtime.Credential{PrincipalID: *principal, Token: token}
	result, err := runtime.New(db).ReadRunResults(read, credential, request)
	if err := errors.Join(err, db.Close()); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
