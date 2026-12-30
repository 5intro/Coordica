// Command coordica-relay serves only pre-enrolled Coordica peers.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"coordica/internal/relay"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		log.Fatal(err)
	}
}

func run(ctx context.Context, args []string) error {
	const defaultDir = ".coordica-relay"
	if len(args) > 0 && args[0] == "init" {
		f := flag.NewFlagSet("coordica-relay init", flag.ContinueOnError)
		host := f.String("host", "", "Reachable relay IP or DNS name, without scheme or port")
		port := f.Int("port", 9443, "Relay WSS port")
		dir := f.String("data", defaultDir, "New private setup directory")
		if err := f.Parse(args[1:]); err != nil {
			return err
		}
		if f.NArg() != 0 || *host == "" {
			return errors.New("usage: coordica-relay init --host IP_OR_DNS [--port 9443] [--data DIR]")
		}
		if err := relay.Initialize(*dir, *host, *port); err != nil {
			return err
		}
		fmt.Println("Created server.json (keep here), center.json and runner.json. Transfer each private file only to its intended endpoint.")
		return nil
	}
	if len(args) > 0 && args[0] == "add-runner" {
		f := flag.NewFlagSet("coordica-relay add-runner", flag.ContinueOnError)
		dir := f.String("data", defaultDir, "Existing private setup directory")
		if err := f.Parse(args[1:]); err != nil {
			return err
		}
		if f.NArg() != 0 {
			return errors.New("usage: coordica-relay add-runner [--data DIR]")
		}
		name, err := relay.AddRunner(*dir)
		if err != nil {
			return err
		}
		fmt.Println("Created", name, "for one new Runner. Restart the relay to activate it.")
		return nil
	}
	f := flag.NewFlagSet("coordica-relay", flag.ContinueOnError)
	file := f.String("config", "", "Relay server JSON (initialize with: coordica-relay init --host IP_OR_DNS)")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *file == "" || f.NArg() != 0 {
		return errors.New("usage: coordica-relay --config .coordica-relay/server.json")
	}
	if err := relay.ListenAndServe(ctx, *file); err != nil {
		return err
	}
	log.Print("Coordica relay stopped")
	return nil
}
