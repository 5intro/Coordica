package app

import (
	"context"
	"errors"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestAuthenticationReadFailureDoesNotFalselyRevokePairedIdentity(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	token := "synthetic-authentication-test"
	node := domain.Node{ID: "node_auth_fixture"}
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		if err := tx.Put("credential", Hash(token), domain.Credential{
			ID: node.ID, NodeID: node.ID, Role: "node", Hash: Hash(token),
		}); err != nil {
			return err
		}
		return tx.Put("node", node.ID, node)
	}); err != nil {
		t.Fatal(err)
	}
	checkDenied := func(wantUnauthorized bool) {
		t.Helper()
		a, err := f.s.Authenticate(ctx, token)
		var denial *domain.Error
		unauthorized := errors.As(err, &denial) && denial.Code == "unauthorized"
		if err == nil || a != (Actor{}) || unauthorized != wantUnauthorized {
			t.Fatalf("expected unauthorized=%t without admission: actor=%+v err=%v", wantUnauthorized, a, err)
		}
	}
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		return tx.Put("node", node.ID, "synthetic unreadable node record")
	}); err != nil {
		t.Fatal(err)
	}
	checkDenied(false)
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error { return tx.Put("node", node.ID, node) }); err != nil {
		t.Fatal(err)
	}
	a, err := f.s.Authenticate(ctx, token)
	if err != nil || a.NodeID != node.ID {
		t.Fatal("recovery changed identity", err)
	}
	node.Revoked = true
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error { return tx.Put("node", node.ID, node) }); err != nil {
		t.Fatal(err)
	}
	checkDenied(true)
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error { return tx.Delete("node", node.ID) }); err != nil {
		t.Fatal(err)
	}
	checkDenied(true)
}
