package domain

import "testing"

func TestPRViewerRelationNotIndependenceProof(t *testing.T) {
	for _, v := range []struct {
		a, b int64
		want string
	}{{0, 11, "unknown"}, {10, 0, "unknown"}, {-1, -1, "unknown"}, {11, 11, "same_account"}, {11, 12, "different_observed_accounts"}} {
		if got := PRViewerRelation(v.a, v.b); got != v.want {
			t.Fatal(v, got)
		}
	}
}
