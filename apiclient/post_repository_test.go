package apiclient

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPostRepositoryIncludesForkAndArchivedFlags(t *testing.T) {
	var received repositoryRequest

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "/repositories", r.URL.Path)
		require.NoError(t, json.NewDecoder(r.Body).Decode(&received))
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{
			"id":     "repo-1",
			"isFork": true,
		}))
	}))
	defer server.Close()

	client := APIClient{
		baseURL:         server.URL,
		retryableClient: server.Client(),
	}

	isFork := true
	archived := false
	created, err := client.PostRepository(
		"https://github.com/example/fork.git",
		nil,
		nil,
		nil,
		&isFork,
		false,
		&archived,
		"https://example.org/orgs/test",
		time.Time{},
		time.Time{},
		time.Time{},
	)
	require.NoError(t, err)
	require.NotNil(t, created)
	assert.NotNil(t, received.IsFork)
	assert.True(t, *received.IsFork)
	assert.Equal(t, RepositoryTypeFork, received.Type)
	assert.NotNil(t, received.Archived)
	assert.False(t, *received.Archived)
}

func TestPostRepositorySendsMirrorType(t *testing.T) {
	var raw map[string]any

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewDecoder(r.Body).Decode(&raw))
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{"id": "repo-1"}))
	}))
	defer server.Close()

	client := APIClient{baseURL: server.URL, retryableClient: server.Client()}

	isFork := false
	_, err := client.PostRepository(
		"https://code.overheid.nl/Kiesraad/Abacus.git",
		nil, nil, nil,
		&isFork,
		true,
		nil,
		"https://example.org/orgs/test",
		time.Time{}, time.Time{}, time.Time{},
	)
	require.NoError(t, err)
	assert.Equal(t, "MIRROR", raw["type"])
	assert.Equal(t, false, raw["isFork"])
}

func TestRepositoryType(t *testing.T) {
	yes, no := true, false
	assert.Equal(t, "", repositoryType(nil, false))
	assert.Equal(t, "", repositoryType(&no, false))
	assert.Equal(t, RepositoryTypeFork, repositoryType(&yes, false))
	assert.Equal(t, RepositoryTypeMirror, repositoryType(&no, true))
	assert.Equal(t, RepositoryTypeMirror, repositoryType(&yes, true))
}

func TestPostRepositoryOmitsTypeForPlainRepository(t *testing.T) {
	var raw map[string]any

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewDecoder(r.Body).Decode(&raw))
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{"id": "repo-1"}))
	}))
	defer server.Close()

	client := APIClient{baseURL: server.URL, retryableClient: server.Client()}

	_, err := client.PostRepository(
		"https://github.com/example/repository.git",
		nil, nil, nil, nil, false, nil,
		"https://example.org/orgs/test",
		time.Time{}, time.Time{}, time.Time{},
	)
	require.NoError(t, err)
	assert.NotContains(t, raw, "type")
}
