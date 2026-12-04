package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"time"

	"coordica/internal/apiclient"
	"coordica/internal/domain"
	"coordica/internal/nodeconsole"
	"coordica/internal/runner"
	"coordica/internal/runtime"
	"golang.org/x/sys/unix"
)

type dshPair struct {
	node, authority string
}

func (p dshPair) nodeID() string {
	if p.node == "" {
		return dshNode
	}
	return p.node
}

func (p dshPair) profileRef() string {
	if p.authority == "" {
		return "local-dsh-loopback-v1"
	}
	return "paired-dsh-loopback-v1:" + p.authority
}

func (p dshPair) matches(binding runtime.Binding) bool {
	return binding.Config.Target.NodeID == p.nodeID() && binding.Config.ProfileRef == p.profileRef()
}

func readDshPair(ctx context.Context, root string) (dshPair, error) {
	pair, api, err := loadDshPair(root)
	if err != nil {
		return dshPair{}, err
	}
	return pair, pair.verify(ctx, api)
}

func loadDshPair(root string) (dshPair, *apiclient.Client, error) {
	fd, err := openDshRuntimeDir(root)
	if err != nil {
		return dshPair{}, nil, err
	}
	raw, err := readDshRuntimePrivate(fd, "runner.json", 8<<20)
	_ = unix.Close(fd)
	if err != nil {
		return dshPair{}, nil, errors.New("dsh requires a private paired Runner configuration")
	}
	var config runner.Config
	if json.Unmarshal(raw, &config) != nil || config.NodeID == "" || config.Token == "" {
		return dshPair{}, nil, errors.New("Runner must be paired before starting or resuming a paired DSH binding")
	}
	api, err := apiclient.New(config.CenterURL, config.Token, config.TLSCA)
	if err != nil {
		return dshPair{}, nil, err
	}
	return dshPair{node: config.NodeID, authority: api.TrustScope()}, api, nil
}

// The Center authenticates the existing node credential and checks revocation
// when reading its snapshot. The response must agree with the pinned node ID.
func (p dshPair) verify(ctx context.Context, api *apiclient.Client) error {
	check, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	raw, err := api.Do(check, "GET", "/api/v1/runner/state", "", nil)
	if err != nil {
		return err
	}
	var scope struct {
		APIVersion string `json:"api_version"`
		Node       struct {
			ID string `json:"id"`
		} `json:"node"`
	}
	if json.Unmarshal(raw, &scope) != nil || scope.APIVersion != domain.APIVersion || scope.Node.ID != p.node {
		return domain.Fail("forbidden", "DSH receipt requires the original paired node")
	}
	return nil
}

func pairedDshResults(root, node string, api *apiclient.Client) (nodeconsole.DshResultsReader, error) {
	if !filepath.IsAbs(root) {
		return nil, errors.New("DSH results require an absolute host directory")
	}
	pair := dshPair{node: node, authority: api.TrustScope()}
	return func(ctx context.Context) (nodeconsole.DshResults, error) {
		if err := pair.verify(ctx, api); err != nil {
			return nodeconsole.DshResults{}, err
		}
		binding, turns, err := readDshResults(ctx, root)
		if err != nil {
			return nodeconsole.DshResults{}, domain.Fail("conflict", "无法核验本机 DSH 回执")
		}
		if !pair.matches(binding) || binding.Config.Target.Harness != "dsh" || binding.Config.Target.InstanceID != dshInstance {
			return nodeconsole.DshResults{}, domain.Fail("forbidden", "DSH 回执属于其他配对范围")
		}
		view := nodeconsole.DshResults{NodeID: node, BindingID: binding.ID, TaskID: binding.TaskID, RunID: binding.RunID,
			BindingGeneration: binding.Generation, State: binding.State, Outcome: binding.Outcome,
			Turns: make([]nodeconsole.DshTurnResult, 0, len(turns))}
		for _, turn := range turns {
			view.Turns = append(view.Turns, nodeconsole.DshTurnResult{
				Ordinal: turn.Ordinal, BindingGeneration: turn.BindingGeneration, OpenCommandID: turn.OpenCommandID,
				ReleaseCommandID: turn.ReleaseCommandID, RequestID: turn.NativeRequestID,
				Status: turn.Status,
			})
		}
		return view, nil
	}, nil
}
