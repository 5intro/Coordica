package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"coordica/internal/agent/acpclient"
	"coordica/internal/runtime"
	"coordica/internal/store"
	"golang.org/x/sys/unix"
)

func readDshRuntimeInput(path string) (string, error) {
	invalid := errors.New("dsh input file must be an absolute regular file with one nonempty UTF-8 prompt fitting the ACP frame")
	if !filepath.IsAbs(path) {
		return "", invalid
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return "", invalid
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		return "", invalid
	}
	content, err := io.ReadAll(io.LimitReader(file, runtime.MaxTurnTextBytes+1))
	input := string(content)
	if err != nil || strings.TrimSpace(input) == "" || acpclient.PreflightTextPrompt(input) != nil {
		return "", invalid
	}
	return input, nil
}

func runDshRuntimeTurn(ctx context.Context, producer *runtime.BindingProducer, credential runtime.Credential,
	binding runtime.Binding, ordinal int, input string) error {
	turn, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	_, err := producer.RunTextTurn(turn, credential, runtime.TurnRunRequest{BindingID: binding.ID,
		ExpectedVersion: binding.Version, Generation: binding.Generation, Ordinal: ordinal, Text: input})
	return err
}

func runtimeDshResults(ctx context.Context, root string) error {
	_, hostDigest, err := readDshRuntimeHost(root)
	if err != nil {
		return err
	}
	state := filepath.Join(root, "dsh-runtime")
	if err := checkDshRuntimeDB(state); err != nil {
		return err
	}
	access, err := readDshRuntimeAccess(state, hostDigest)
	if err != nil {
		return err
	}
	read, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	db, err := store.OpenReadOnly(read, filepath.Join(state, "runtime.db"))
	if err != nil {
		return err
	}
	credential := runtime.Credential{PrincipalID: dshPrincipal, Token: access.Token}
	turns, err := runtime.New(db).ReadTurnResults(read, credential, access.BindingID)
	if err := errors.Join(err, db.Close()); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(struct {
		BindingID string               `json:"binding_id"`
		Turns     []runtime.TurnResult `json:"turns"`
	}{access.BindingID, turns})
}
