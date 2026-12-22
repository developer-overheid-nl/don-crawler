package scanner

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/google/go-github/v90/github"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

// githubContractScanner geeft een GitHubScanner die server als GitHub API
// gebruikt en zich met token authenticeert, zoals NewGitHubScanner dat met het
// installation token van de GitHub App doet.
func githubContractScanner(t *testing.T, server *httptest.Server, token string) GitHubScanner {
	t.Helper()

	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, server.Client())
	httpClient := oauth2.NewClient(ctx, oauth2.StaticTokenSource(&oauth2.Token{AccessToken: token}))

	baseURL := server.URL + "/"
	client, err := github.NewClient(
		github.WithHTTPClient(httpClient),
		github.WithURLs(&baseURL, nil),
	)
	require.NoError(t, err)

	return GitHubScanner{client: client, ctx: context.Background()}
}
