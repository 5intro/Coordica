package github

import (
	"context"
	"net/http"
	"time"
)

// AuthenticatedViewerID reads the numeric GitHub user ID for this client's
// explicitly configured private credential. It is an observation, not proof
// of the Git author, execution principal, ownership, or formal review authority.
// Nothing from /user except the positive User ID is retained or returned.
func (c *Client) AuthenticatedViewerID(ctx context.Context) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var row struct {
		ID   int64  `json:"id"`
		Type string `json:"type"`
	}
	if err := c.requestURL(ctx, http.MethodGet, c.baseURL+"/user", nil, &row); err != nil {
		return 0, inspectionFail(InspectionErrorCode(err))
	}
	if row.ID <= 0 || row.Type != "User" {
		return 0, inspectionFail("viewer_identity_unavailable")
	}
	return row.ID, nil
}
