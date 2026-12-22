package retryhttp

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

func TestBackoff(t *testing.T) {
	assert.Equal(t, time.Second, backoff(time.Second, 30*time.Second, 0, nil))
	assert.Equal(t, 4*time.Second, backoff(time.Second, 30*time.Second, 2, nil))
	assert.Equal(t, 30*time.Second, backoff(time.Second, 30*time.Second, 10, nil))

	resp := &http.Response{StatusCode: http.StatusServiceUnavailable, Header: http.Header{"Retry-After": {"120"}}}
	assert.Equal(t, 120*time.Second, backoff(time.Second, 30*time.Second, 0, resp), "Retry-After is not capped")

	resp = &http.Response{StatusCode: http.StatusBadGateway, Header: http.Header{"Retry-After": {"120"}}}
	assert.Equal(t, time.Second, backoff(time.Second, 30*time.Second, 0, resp), "Retry-After only counts for 429 and 503")
}

func TestParseRetryAfterHTTPDate(t *testing.T) {
	wait, ok := parseRetryAfter(time.Now().Add(time.Hour).UTC().Format(time.RFC1123))
	require.True(t, ok)
	assert.InDelta(t, time.Hour.Seconds(), wait.Seconds(), 5)

	wait, ok = parseRetryAfter("Fri, 31 Dec 1999 23:59:59 GMT")
	require.True(t, ok)
	assert.Zero(t, wait)

	_, ok = parseRetryAfter("-1")
	assert.False(t, ok)
}

func TestCancelledContextStopsWaiting(t *testing.T) {
	var requests atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
	require.NoError(t, err)

	start := time.Now()
	_, err = NewClient(3, time.Minute).Do(req) //nolint:bodyclose // no response on error

	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), 900*time.Millisecond)
	assert.Equal(t, int32(1), requests.Load())
}

func TestUnsupportedSchemeIsNotRetried(t *testing.T) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "ftp://example.invalid/", nil)
	require.NoError(t, err)

	start := time.Now()
	_, err = NewClient(3, time.Minute).Do(req) //nolint:bodyclose // no response on error

	require.ErrorContains(t, err, "giving up after 1 attempt(s)")
	assert.Less(t, time.Since(start), 500*time.Millisecond)
}

func TestRedactURL(t *testing.T) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://user:secret@example.org/x", nil)
	require.NoError(t, err)

	assert.Equal(t, "https://user:xxxxx@example.org/x", redactURL(req.URL))
}
