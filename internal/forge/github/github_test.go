package github

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNextPage(t *testing.T) {
	tests := []struct {
		name string
		link string
		want int
	}{
		{"none", "", 0},
		{"next", `<https://api.github.com/organizations/1/repos?page=3>; rel="next", <https://api.github.com/organizations/1/repos?page=9>; rel="last"`, 3},
		{"last page", `<https://api.github.com/organizations/1/repos?page=1>; rel="first", <https://api.github.com/organizations/1/repos?page=8>; rel="prev"`, 0},
		{"since", `<https://api.github.com/repositories?since=367>; rel="next"`, 367},
		{"malformed", `https://api.github.com/x?page=2; rel="next"`, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			header := http.Header{}
			if tt.link != "" {
				header.Set("Link", tt.link)
			}

			assert.Equal(t, tt.want, nextPage(header))
		})
	}
}

func TestNewClientRequiresTrailingSlash(t *testing.T) {
	_, err := NewClient("https://ghe.example.org/api/v3", nil, nil)
	require.Error(t, err)

	client, err := NewClient("", nil, nil)
	require.NoError(t, err)
	assert.Equal(t, DefaultBaseURL, client.baseURL.String())
}

func TestPathTraversalIsRefused(t *testing.T) {
	client, err := NewClient("https://api.github.com/", nil, nil)
	require.NoError(t, err)

	_, _, err = client.GetRepository(context.Background(), "..", "x")
	require.ErrorIs(t, err, ErrPathForbidden)
}

func TestTokenErrorStopsTheRequest(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests++ }))
	t.Cleanup(server.Close)

	client, err := NewClient(server.URL+"/", server.Client(), func(context.Context) (string, error) {
		return "", assert.AnError
	})
	require.NoError(t, err)

	_, _, err = client.GetRepository(context.Background(), "o", "r")
	require.ErrorIs(t, err, assert.AnError)
	assert.Zero(t, requests)
}

func TestErrorMessages(t *testing.T) {
	assert.Equal(t, "GET https://api.github.com/repos/o/r: 404 Not Found",
		(&APIError{Method: "GET", URL: "https://api.github.com/repos/o/r", StatusCode: 404, Message: "Not Found"}).Error())

	retryAfter := 90 * time.Second
	assert.Equal(t, "GET u: 403 slow down [retry after 1m30s]",
		(&AbuseRateLimitError{Method: "GET", URL: "u", StatusCode: 403, Message: "slow down", RetryAfter: &retryAfter}).Error())

	assert.Contains(t,
		(&RateLimitError{Method: "GET", URL: "u", StatusCode: 403, Message: "limit", Rate: Rate{Reset: time.Now().Add(61 * time.Second)}}).Error(),
		"GET u: 403 limit [rate reset in 1m0")
}
