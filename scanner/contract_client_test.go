package scanner

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/developer-overheid-nl/don-crawler/internal/forge/github"
	"github.com/stretchr/testify/require"
)

// githubContractScanner geeft een GitHubScanner die server als GitHub API
// gebruikt en zich met token authenticeert, zoals NewGitHubScanner dat met het
// installation token van de GitHub App doet.
func githubContractScanner(t *testing.T, server *httptest.Server, token string) GitHubScanner {
	t.Helper()

	client, err := github.NewClient(server.URL+"/", server.Client(), func(context.Context) (string, error) {
		return token, nil
	})
	require.NoError(t, err)

	return GitHubScanner{client: client, ctx: context.Background()}
}
