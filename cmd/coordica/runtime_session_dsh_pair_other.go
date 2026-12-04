//go:build !linux

package main

import (
	"errors"

	"coordica/internal/apiclient"
	"coordica/internal/nodeconsole"
)

func pairedDshResults(string, string, *apiclient.Client) (nodeconsole.DshResultsReader, error) {
	return nil, errors.New("paired DSH results require a Linux Runner")
}
