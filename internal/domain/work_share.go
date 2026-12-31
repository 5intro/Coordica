package domain

import "time"

// WorkShare identifies a project-owned unit of responsibility. Node IDs are
// identities, never display names. An unconfirmed share conveys no authority.
type WorkShare struct {
	ID             string             `json:"id"`
	Version        int64              `json:"version"`
	Title          string             `json:"title"`
	NodeID         string             `json:"node_id,omitempty"`
	ProposedNodeID string             `json:"proposed_node_id,omitempty"`
	Confirmed      bool               `json:"confirmed"`
	CreatedAt      time.Time          `json:"created_at"`
	UpdatedAt      time.Time          `json:"updated_at"`
	Handoffs       []WorkShareHandoff `json:"handoffs,omitempty"`
}
type WorkShareHandoff struct {
	FromNodeID string    `json:"from_node_id,omitempty"`
	ToNodeID   string    `json:"to_node_id,omitempty"`
	Reason     string    `json:"reason"`
	State      string    `json:"state"`
	CreatedAt  time.Time `json:"created_at"`
}
type WorkShareCreateRequest struct {
	Title  string `json:"title"`
	NodeID string `json:"node_id,omitempty"`
}
type WorkShareBindRequest struct {
	ExpectedVersion int64  `json:"expected_version"`
	NodeID          string `json:"node_id"`
	Reason          string `json:"reason"`
}
type TaskWorkShareRequest struct {
	ExpectedVersion int64  `json:"expected_version"`
	WorkShareID     string `json:"work_share_id"`
	Reason          string `json:"reason"`
}
