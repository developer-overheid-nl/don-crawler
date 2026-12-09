package apiclient

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The refreshed token must be kept, so the next request uses it straight away
// instead of the expired one (which cost an extra 401 and a token request per
// POST, and an INTROSPECT_TOKEN_ERROR in Keycloak).
func TestPostRepositoryKeepsRefreshedToken(t *testing.T) {
	var issued atomic.Int32

	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := issued.Add(1)
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{
			"access_token": fmt.Sprintf("token-%d", n),
			"expires_in":   3600,
		}))
	}))
	defer tokenServer.Close()

	var unauthorized atomic.Int32

	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != fmt.Sprintf("Bearer token-%d", issued.Load()) {
			unauthorized.Add(1)
			w.WriteHeader(http.StatusUnauthorized)

			return
		}

		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{"id": "repo-1"}))
	}))
	defer apiServer.Close()

	client := APIClient{
		baseURL:         apiServer.URL,
		retryableClient: apiServer.Client(),
		token:           "Bearer expired",
		tokenFetcher:    NewKeycloakTokenFetcher(tokenServer.Client(), tokenServer.URL, "crawler", "secret"),
	}

	isFork := false

	for range 3 {
		_, err := client.PostRepository(
			"https://github.com/example/repo.git",
			nil, nil, nil,
			&isFork,
			false,
			nil,
			"https://example.org/orgs/test",
			time.Time{}, time.Time{}, time.Time{},
		)
		require.NoError(t, err)
	}

	assert.Equal(t, int32(1), unauthorized.Load(), "only the first request should use the expired token")
	assert.Equal(t, int32(1), issued.Load(), "the token should be fetched once")
}
