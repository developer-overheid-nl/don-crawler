package bitbucket

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseTime(t *testing.T) {
	for _, value := range []string{
		"2011-10-13T23:35:11.622182+00:00",
		"2011-10-13T23:35:11.622182Z",
		"2011-10-14T01:35:11.622182+02:00",
	} {
		got, err := parseTime(&value)
		require.NoError(t, err, value)
		assert.Equal(t, time.Date(2011, 10, 13, 23, 35, 11, 622182000, time.UTC), *got, value)
		assert.Equal(t, time.UTC, got.Location(), value)
	}

	got, err := parseTime(nil)
	require.NoError(t, err)
	assert.Nil(t, got)

	invalid := "yesterday"
	_, err = parseTime(&invalid)
	require.Error(t, err)
}

func TestListRepositoriesFollowsNextOnlyAfterAFilledFirstPage(t *testing.T) {
	var requests atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{"values":[],"next":"http://` + r.Host + `/2.0/repositories/x?page=2"}`))
	}))
	t.Cleanup(server.Close)

	client, err := NewClient(server.URL+"/2.0", server.Client())
	require.NoError(t, err)

	repos, err := client.ListRepositories(context.Background(), "x")
	require.NoError(t, err)
	assert.Empty(t, repos)
	assert.Equal(t, int32(1), requests.Load())
}

func TestListRepositoriesSkipsUndecodableRepositories(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"values":[
			{"slug":"ok","full_name":"x/ok","created_on":"2020-01-02T03:04:05.000000+00:00"},
			{"slug":"bad","created_on":"not a time"},
			{"type":"error","error":{"message":"nope"}}
		]}`))
	}))
	t.Cleanup(server.Close)

	client, err := NewClient(server.URL+"/2.0", server.Client())
	require.NoError(t, err)

	repos, err := client.ListRepositories(context.Background(), "x")
	require.NoError(t, err)
	require.Len(t, repos, 1)
	assert.Equal(t, "x/ok", repos[0].FullName)
}
