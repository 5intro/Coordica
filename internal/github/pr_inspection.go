package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"coordica/internal/domain"
)

const inspectionPageLimit = 5

type inspectionRepo struct {
	ID       int64  `json:"id"`
	FullName string `json:"full_name"`
}
type inspectionPull struct {
	Number    int        `json:"number"`
	Title     string     `json:"title"`
	State     string     `json:"state"`
	Draft     bool       `json:"draft"`
	MergedAt  *time.Time `json:"merged_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	User      struct {
		ID int64 `json:"id"`
	} `json:"user"`
	Head, Base struct {
		SHA  string          `json:"sha"`
		Ref  string          `json:"ref"`
		Repo *inspectionRepo `json:"repo"`
	}
}

// InspectionErrorCode is intentionally finite and excludes response bodies,
// credentials, local file paths and arbitrary URL strings.
func InspectionErrorCode(err error) string {
	var ae *apiError
	if errors.As(err, &ae) {
		switch ae.Status {
		case 401:
			return "credentials_invalid"
		case 403:
			return "access_denied_or_rate_limited"
		case 404:
			return "repository_or_pr_unavailable"
		case 429:
			return "rate_limited"
		}
	}
	var ie *inspectionError
	if errors.As(err, &ie) {
		return ie.code
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "interrupted"
	}
	return "network_or_response_failure"
}

type inspectionError struct{ code string }

func (e *inspectionError) Error() string { return "GitHub inspection: " + e.code }
func inspectionFail(code string) error   { return &inspectionError{code} }

func getInspectionPages[T any](ctx context.Context, c *Client, path string) ([]T, error) {
	out := []T{}
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	for page := 1; page <= inspectionPageLimit; page++ {
		var rows []T
		if err := c.request(ctx, http.MethodGet, path+sep+"per_page=100&page="+strconv.Itoa(page), nil, &rows); err != nil {
			return nil, err
		}
		if len(rows) > 100 {
			return nil, inspectionFail("invalid_page")
		}
		out = append(out, rows...)
		if len(rows) < 100 {
			return out, nil
		}
	}
	return nil, inspectionFail("pagination_incomplete")
}

func (c *Client) inspectionRepository(ctx context.Context) (inspectionRepo, error) {
	var repo inspectionRepo
	err := c.request(ctx, http.MethodGet, "", nil, &repo)
	if err == nil && (repo.ID <= 0 || !strings.EqualFold(repo.FullName, c.repository)) {
		err = inspectionFail("repository_identity_mismatch")
	}
	return repo, err
}

func (c *Client) inspectionSummary(repo inspectionRepo, p inspectionPull) (domain.PRInspectionSummary, error) {
	if p.Number <= 0 || p.Base.Repo == nil || p.Base.Repo.ID != repo.ID || !strings.EqualFold(p.Base.Repo.FullName, c.repository) ||
		p.UpdatedAt.IsZero() || p.User.ID <= 0 || !fullSHA.MatchString(p.Head.SHA) || !fullSHA.MatchString(p.Base.SHA) ||
		!domain.ChatText(p.Head.Ref, 256, true) || !domain.ChatText(p.Base.Ref, 256, true) || (p.State != "open" && p.State != "closed") {
		return domain.PRInspectionSummary{}, inspectionFail("invalid_pr_identity")
	}
	title := p.Title
	remaining := 256
	title = boundedFeedback(title, &remaining)
	if !domain.ChatText(title, 256, true) {
		title = "PR #" + strconv.Itoa(p.Number)
	}
	state := p.State
	if p.MergedAt != nil {
		state = "merged"
	}
	var headRepo int64
	if p.Head.Repo != nil {
		headRepo = p.Head.Repo.ID
	}
	return domain.PRInspectionSummary{RepositoryID: repo.ID, Number: p.Number, URL: "https://github.com/" + c.repository + "/pull/" + strconv.Itoa(p.Number), Title: title, Head: p.Head.SHA, Base: p.Base.SHA, HeadBranch: p.Head.Ref, BaseBranch: p.Base.Ref, HeadRepositoryID: headRepo, AuthorID: p.User.ID, State: state, Draft: p.Draft, UpdatedAt: p.UpdatedAt}, nil
}

// ListInspectedPRs accepts ordinary, fork, draft and legacy PRs. This differs
// from Ensure/Inspect publication APIs, which require a managed branch.
func (c *Client) ListInspectedPRs(ctx context.Context, remote string, expectedRepositoryID int64) (int64, []domain.PRInspectionSummary, error) {
	if !c.MatchesRepositoryURL(remote) {
		return 0, nil, inspectionFail("repository_not_configured")
	}
	repo, e := c.inspectionRepository(ctx)
	if e != nil {
		return 0, nil, e
	}
	if expectedRepositoryID != 0 && repo.ID != expectedRepositoryID {
		return 0, nil, inspectionFail("repository_identity_mismatch")
	}
	rows, e := getInspectionPages[inspectionPull](ctx, c, "/pulls?state=all&sort=updated&direction=desc")
	if e != nil {
		return 0, nil, e
	}
	out := []domain.PRInspectionSummary{}
	seen := map[int]bool{}
	for _, row := range rows {
		p, e := c.inspectionSummary(repo, row)
		if e != nil {
			return 0, nil, e
		}
		if seen[p.Number] {
			return 0, nil, inspectionFail("pagination_changed")
		}
		seen[p.Number] = true
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Number < out[j].Number })
	return repo.ID, out, nil
}

func (c *Client) ReadInspectedPR(ctx context.Context, remote string, expected domain.PRInspectionSummary) (domain.PRInspectionSummary, domain.PRInspectionRound, error) {
	return c.readInspectedPR(ctx, remote, expected, false)
}

// Fixed member read stops on the first head/base mismatch, before requesting
// evidence for the changed revision.
func (c *Client) ReadFixedInspectedPR(ctx context.Context, remote string, expected domain.PRInspectionSummary) (domain.PRInspectionSummary, domain.PRInspectionRound, error) {
	if !fullSHA.MatchString(expected.Head) || !fullSHA.MatchString(expected.Base) {
		return expected, domain.PRInspectionRound{}, inspectionFail("invalid_pr_identity")
	}
	return c.readInspectedPR(ctx, remote, expected, true)
}
func (c *Client) readInspectedPR(ctx context.Context, remote string, expected domain.PRInspectionSummary, fixed bool) (domain.PRInspectionSummary, domain.PRInspectionRound, error) {
	var empty domain.PRInspectionRound
	if !c.MatchesRepositoryURL(remote) || expected.RepositoryID <= 0 || expected.Number <= 0 {
		return expected, empty, inspectionFail("repository_not_configured")
	}
	repo, e := c.inspectionRepository(ctx)
	if e != nil {
		return expected, empty, e
	}
	if repo.ID != expected.RepositoryID {
		return expected, empty, inspectionFail("repository_identity_mismatch")
	}
	pullPath := "/pulls/" + strconv.Itoa(expected.Number)
	read := func() (domain.PRInspectionSummary, error) {
		var row inspectionPull
		if err := c.request(ctx, http.MethodGet, pullPath, nil, &row); err != nil {
			return expected, err
		}
		if row.Number != expected.Number {
			return expected, inspectionFail("invalid_pr_identity")
		}
		return c.inspectionSummary(repo, row)
	}
	first, e := read()
	if e != nil {
		return expected, empty, e
	}
	if fixed && (first.Head != expected.Head || first.Base != expected.Base) {
		return expected, empty, inspectionFail("pr_changed_during_read")
	}
	round := domain.PRInspectionRound{Head: first.Head, Base: first.Base, Reviews: []domain.PRInspectionReview{}, Comments: []domain.PRInspectionComment{}, Checks: []domain.RemoteCheck{}, ChangedFiles: []string{}}
	type review struct {
		ID          int64      `json:"id"`
		State       string     `json:"state"`
		Commit      string     `json:"commit_id"`
		SubmittedAt *time.Time `json:"submitted_at"`
		User        struct {
			ID int64 `json:"id"`
		} `json:"user"`
	}
	reviews, e := getInspectionPages[review](ctx, c, pullPath+"/reviews")
	if e != nil {
		return expected, empty, e
	}
	seenReviews := map[int64]bool{}
	for _, r := range reviews {
		if r.ID <= 0 || r.User.ID <= 0 || seenReviews[r.ID] || r.Commit != "" && !fullSHA.MatchString(r.Commit) {
			return expected, empty, inspectionFail("invalid_review_identity")
		}
		seenReviews[r.ID] = true
		switch r.State {
		case "PENDING", "COMMENTED", "APPROVED", "CHANGES_REQUESTED", "DISMISSED":
		default:
			return expected, empty, inspectionFail("invalid_review_state")
		}
		round.Reviews = append(round.Reviews, domain.PRInspectionReview{ID: r.ID, AuthorID: r.User.ID, State: r.State, Commit: r.Commit, SubmittedAt: r.SubmittedAt, URL: first.URL + "#pullrequestreview-" + strconv.FormatInt(r.ID, 10)})
	}
	type comment struct {
		ID           int64     `json:"id"`
		InReplyTo    int64     `json:"in_reply_to_id"`
		ReviewID     int64     `json:"pull_request_review_id"`
		Commit       string    `json:"commit_id"`
		Path         string    `json:"path"`
		Line         int       `json:"line"`
		OriginalLine int       `json:"original_line"`
		UpdatedAt    time.Time `json:"updated_at"`
		User         struct {
			ID int64 `json:"id"`
		} `json:"user"`
	}
	for _, kind := range []string{"inline", "issue"} {
		path := pullPath + "/comments"
		if kind == "issue" {
			path = "/issues/" + strconv.Itoa(expected.Number) + "/comments"
		}
		comments, e := getInspectionPages[comment](ctx, c, path)
		if e != nil {
			return expected, empty, e
		}
		seen := map[int64]bool{}
		for _, r := range comments {
			if r.ID <= 0 || r.User.ID <= 0 || seen[r.ID] || r.UpdatedAt.IsZero() || r.Commit != "" && !fullSHA.MatchString(r.Commit) {
				return expected, empty, inspectionFail("invalid_comment_identity")
			}
			seen[r.ID] = true
			thread := r.ID
			if r.InReplyTo > 0 {
				thread = r.InReplyTo
			}
			fragment := "#discussion_r"
			if kind == "issue" {
				fragment = "#issuecomment-"
			}
			path := r.Path
			if !domain.ChatText(path, 512, false) {
				path = ""
			}
			round.Comments = append(round.Comments, domain.PRInspectionComment{ID: r.ID, ThreadID: thread, ReviewID: r.ReviewID, AuthorID: r.User.ID, Commit: r.Commit, Path: path, Line: r.Line, OriginalLine: r.OriginalLine, UpdatedAt: r.UpdatedAt, URL: first.URL + fragment + strconv.FormatInt(r.ID, 10), Kind: kind})
		}
	}
	type file struct {
		Name string `json:"filename"`
	}
	files, e := getInspectionPages[file](ctx, c, pullPath+"/files")
	if e != nil {
		return expected, empty, e
	}
	for _, f := range files {
		if !domain.ChatText(f.Name, 512, true) {
			return expected, empty, inspectionFail("invalid_file_identity")
		}
		round.ChangedFiles = append(round.ChangedFiles, f.Name)
	}
	// Actual check results on the head only. No test-merge or current
	// branch protection inference. Do not persist untrusted output text.
	feedback := 0
	round.Checks, e = c.checks(ctx, first.Head, &feedback)
	if e != nil {
		return expected, empty, e
	}
	for i := range round.Checks {
		round.Checks[i].Summary = ""
	}
	second, e := read()
	if e != nil {
		return expected, empty, e
	}
	if first.Head != second.Head || first.Base != second.Base || first.State != second.State || first.Draft != second.Draft || !first.UpdatedAt.Equal(second.UpdatedAt) {
		return expected, empty, inspectionFail("pr_changed_during_read")
	}
	sort.Slice(round.Reviews, func(i, j int) bool { return round.Reviews[i].ID < round.Reviews[j].ID })
	sort.Slice(round.Comments, func(i, j int) bool {
		a, b := round.Comments[i], round.Comments[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.ID < b.ID
	})
	sort.Slice(round.Checks, func(i, j int) bool {
		a, b := round.Checks[i], round.Checks[j]
		return fmt.Sprintf("%020d/%s/%020d", a.AppID, a.Name, a.ID) < fmt.Sprintf("%020d/%s/%020d", b.AppID, b.Name, b.ID)
	})
	sort.Strings(round.ChangedFiles)
	round.ObservedAt = time.Now().UTC()
	return second, round, nil
}
