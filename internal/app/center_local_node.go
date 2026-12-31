package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"coordica/internal/domain"
	"coordica/internal/localfile"
	"coordica/internal/store"
)

// The owner-host's embedded executor is a normal, least-privilege node for
// scheduling and history, but is provisioned only by the trusted Center
// process. No pairing code, Owner token or network-side registration is used.
type centerLocalBinding struct {
	NodeID    string
	TokenHash string
}

func (s *Service) EnsureCenterLocalNode(ctx context.Context, name, platform string) (domain.RegisterResponse, error) {
	var out domain.RegisterResponse
	path := filepath.Join(s.Dir, "center-local-node.token")
	var binding centerLocalBinding
	err := s.DB.View(ctx, func(tx *store.Tx) error { return tx.Get("center_local_node", "local", &binding) })
	existing := err == nil
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return out, err
	}
	var token string
	info, statErr := os.Lstat(path)
	switch {
	case statErr == nil:
		if !info.Mode().IsRegular() || info.Size() > 256 {
			return out, errors.New("invalid Center local identity file")
		}
		raw, e := os.ReadFile(path)
		if e != nil {
			return out, e
		}
		token = strings.TrimSpace(string(raw))
		if !strings.HasPrefix(token, "node_local_") || len(token) != len("node_local_")+32 {
			return out, errors.New("invalid Center local identity")
		}
		if e = localfile.Protect(path); e != nil {
			return out, e
		}
	case errors.Is(statErr, os.ErrNotExist):
		if existing {
			return out, errors.New("Center local identity missing; restore original identity")
		}
		token = ID("node_local_")
		if e := localfile.WritePrivate(path, []byte(token+"\n")); e != nil {
			return out, e
		}
	default:
		return out, statErr
	}
	id := "node_" + Hash(token)[:24]
	err = s.DB.Update(ctx, func(tx *store.Tx) error {
		var current centerLocalBinding
		e := tx.Get("center_local_node", "local", &current)
		if e == nil {
			if current.NodeID != id || current.TokenHash != Hash(token) {
				return errors.New("Center local identity differs from database")
			}
			var node domain.Node
			var cred domain.Credential
			if e = tx.Get("node", id, &node); e != nil {
				return e
			}
			if e = tx.Get("credential", Hash(token), &cred); e != nil {
				return e
			}
			if !node.LocalCenter || cred.Role != "node" || cred.NodeID != id || cred.ID != id {
				return errors.New("invalid Center local registration")
			}
			out = domain.RegisterResponse{NodeID: id, Token: token}
			return nil // preserve revocation, name, settings, history
		}
		if !errors.Is(e, domain.ErrNotFound) {
			return e
		}
		var prior domain.Node
		if e = tx.Get("node", id, &prior); e == nil {
			return errors.New("Center local identity collides with an existing node")
		} else if !errors.Is(e, domain.ErrNotFound) {
			return e
		}
		var cred domain.Credential
		if e = tx.Get("credential", Hash(token), &cred); e == nil {
			return errors.New("Center local credential collision")
		} else if !errors.Is(e, domain.ErrNotFound) {
			return e
		}
		if strings.TrimSpace(name) == "" {
			name = "Center 本机"
		}
		n := domain.Node{ID: id, Version: 1, Name: name, Platform: platform, Capacity: 1, LocalCenter: true, DisabledNewWork: true, SchedulingConfigured: true, Tools: []domain.ToolScheduling{}}
		if e = tx.Put("node", id, n); e != nil {
			return e
		}
		if e = tx.Put("credential", Hash(token), domain.Credential{ID: id, Hash: Hash(token), Role: "node", NodeID: id}); e != nil {
			return e
		}
		if e = tx.Put("center_local_node", "local", centerLocalBinding{NodeID: id, TokenHash: Hash(token)}); e != nil {
			return e
		}
		out = domain.RegisterResponse{NodeID: id, Token: token}
		return s.audit(tx, Actor{ID: "center", Role: "system"}, "node.local_center_registered", id, "本机执行节点已登记，等待 Owner 启用")
	})
	if err != nil {
		return domain.RegisterResponse{}, err
	}
	return out, nil
}

// The local process may advertise tools and drain old receipts while disabled,
// but must not launch a new native preflight/model or create a new claim until
// this exact node and active project are explicitly permitted by the owner.
func (s *Service) CenterLocalAdmission(ctx context.Context, id string) bool {
	ok := false
	_ = s.DB.View(ctx, func(tx *store.Tx) error {
		var b centerLocalBinding
		if e := tx.Get("center_local_node", "local", &b); e != nil || b.NodeID != id {
			return fmt.Errorf("local node identity unavailable")
		}
		var n domain.Node
		if e := tx.Get("node", id, &n); e != nil {
			return e
		}
		if !n.LocalCenter || n.Revoked || n.Draining || n.DisabledNewWork {
			return nil
		}
		p, e := getProject(tx)
		if e != nil {
			return e
		}
		if p.Paused {
			return nil
		}
		for _, tool := range n.Tools {
			if tool.Enabled && (tool.Implement || tool.Review) {
				ok = true
				break
			}
		}
		return nil
	})
	return ok
}
