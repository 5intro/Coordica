package nodedelivery

import (
	"context"
	"errors"
	"path/filepath"

	"coordica/internal/domain"
	gh "coordica/internal/github"
	"coordica/internal/gitops"
)

// GitHubWorker constructs a node-local delivery adapter. The credential path
// comes exclusively from local configuration; a Center grant cannot supply it.
// Neither the credential nor the header enters a receipt or test environment.
func GitHubWorker(dataDir, workspace, localNodeID, repository, tokenFile string, git *gitops.Client, authorize Authority, test Test) (Worker, error) {
	if git == nil || !filepath.IsAbs(dataDir) || !filepath.IsAbs(workspace) || localNodeID == "" || authorize == nil || test == nil {
		return Worker{}, errors.New("node delivery local configuration incomplete")
	}
	if parsed, err := domain.GitHubRepository("https://github.com/" + repository); err != nil || parsed != repository {
		return Worker{}, errors.New("fixed GitHub repository required")
	}
	host, err := gh.New(repository, tokenFile)
	if err != nil {
		return Worker{}, err
	}
	// Restrict each adapter to the explicitly configured repository. Rebuild
	// when its local credentials rotate; never fall back to Center credentials.
	remote := "https://github.com/" + repository
	header, err := host.HTTPSAuthorization(remote)
	if err != nil {
		return Worker{}, err
	}
	bound, err := git.WithHTTPSAuthorizationMatching(remote, header, host.MatchesRepositoryURL)
	if err != nil {
		return Worker{}, err
	}
	return Worker{DataDir: dataDir, WorkDir: workspace, NodeID: localNodeID, Branches: bound, Pulls: host, Test: test,
		Authorize: func(ctx context.Context, g Grant, action string) error {
			if g.Spec.Repository != repository {
				return errors.New("project repository does not match local node credential")
			}
			return authorize(ctx, g, action)
		}}, nil
}
