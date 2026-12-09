package scanner

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go"
)

func TestGitlabRateLimitResetWithoutHeadersStillSignalsRateLimit(t *testing.T) {
	resp := &gitlab.Response{
		Response: &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Header:     http.Header{},
		},
	}

	reset, ok := gitlabRateLimitReset(resp, errors.New("rate limited"))
	if !ok {
		t.Fatal("gitlabRateLimitReset should detect 429 as rate limited")
	}

	if !reset.IsZero() {
		t.Fatalf("gitlabRateLimitReset reset = %s, want zero time when no headers are present", reset)
	}
}

func TestGitlabCallWithRateLimitRetryRetriesOn429(t *testing.T) {
	previousFallback := gitLabRateLimitFallbackWait
	gitLabRateLimitFallbackWait = time.Millisecond
	defer func() { gitLabRateLimitFallbackWait = previousFallback }()

	attempts := 0

	value, _, err := gitlabCallWithRateLimitRetry(context.Background(), "test-call", func() (int, *gitlab.Response, error) {
		attempts++

		if attempts == 1 {
			return 0, &gitlab.Response{
				Response: &http.Response{
					StatusCode: http.StatusTooManyRequests,
					Header:     http.Header{},
				},
			}, errors.New("rate limited")
		}

		return 42, nil, nil
	})
	if err != nil {
		t.Fatalf("gitlabCallWithRateLimitRetry returned error: %v", err)
	}

	if value != 42 {
		t.Fatalf("gitlabCallWithRateLimitRetry value = %d, want 42", value)
	}

	if attempts != 2 {
		t.Fatalf("gitlabCallWithRateLimitRetry attempts = %d, want 2", attempts)
	}
}

func TestGitlabCallWithRateLimitRetryReturnsErrorAfterMaxRetries(t *testing.T) {
	previousFallback := gitLabRateLimitFallbackWait
	gitLabRateLimitFallbackWait = time.Millisecond
	defer func() { gitLabRateLimitFallbackWait = previousFallback }()

	attempts := 0

	_, _, err := gitlabCallWithRateLimitRetry(context.Background(), "test-call", func() (int, *gitlab.Response, error) {
		attempts++
		return 0, &gitlab.Response{
			Response: &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     http.Header{},
			},
		}, errors.New("rate limited")
	})

	if err == nil {
		t.Fatal("gitlabCallWithRateLimitRetry should return error after max retries")
	}

	var rateLimitErr RateLimitError
	if !errors.As(err, &rateLimitErr) {
		t.Fatalf("gitlabCallWithRateLimitRetry error = %T, want RateLimitError", err)
	}

	if rateLimitErr.Provider != "GitLab" {
		t.Fatalf("RateLimitError.Provider = %s, want GitLab", rateLimitErr.Provider)
	}

	// Should attempt initial call + maxGitLabRateLimitRetries
	expectedAttempts := maxGitLabRateLimitRetries + 1
	if attempts != expectedAttempts {
		t.Fatalf("gitlabCallWithRateLimitRetry attempts = %d, want %d", attempts, expectedAttempts)
	}
}

func TestGitlabCallWithRateLimitRetryRespectsContextCancellation(t *testing.T) {
	previousFallback := gitLabRateLimitFallbackWait
	gitLabRateLimitFallbackWait = 100 * time.Millisecond
	defer func() { gitLabRateLimitFallbackWait = previousFallback }()

	ctx, cancel := context.WithCancel(context.Background())
	attempts := 0

	// Cancel context after first retry wait starts
	go func() {
		time.Sleep(10 * time.Millisecond)
		cancel()
	}()

	_, _, err := gitlabCallWithRateLimitRetry(ctx, "test-call", func() (int, *gitlab.Response, error) {
		attempts++
		return 0, &gitlab.Response{
			Response: &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     http.Header{},
			},
		}, errors.New("rate limited")
	})

	if err == nil {
		t.Fatal("gitlabCallWithRateLimitRetry should return error when context is cancelled")
	}

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("gitlabCallWithRateLimitRetry error = %v, want context.Canceled", err)
	}

	// Should only attempt once before context is cancelled during wait
	if attempts != 1 {
		t.Fatalf("gitlabCallWithRateLimitRetry attempts = %d, want 1", attempts)
	}
}

func TestGitlabCallWithRateLimitRetryGivesUpOnLongWait(t *testing.T) {
	attempts := 0
	reset := time.Now().Add(maxGitLabRateLimitWait + time.Hour)

	start := time.Now()

	_, _, err := gitlabCallWithRateLimitRetry(context.Background(), "test-call", func() (int, *gitlab.Response, error) {
		attempts++

		return 0, &gitlab.Response{
			Response: &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     http.Header{"Ratelimit-Reset": []string{strconv.FormatInt(reset.Unix(), 10)}},
			},
		}, errors.New("rate limited")
	})

	var rateLimitErr RateLimitError
	if !errors.As(err, &rateLimitErr) {
		t.Fatalf("error = %v, want RateLimitError", err)
	}

	if attempts != 1 {
		t.Fatalf("attempts = %d, want 1: a wait longer than %s is not worth it", attempts, maxGitLabRateLimitWait)
	}

	if time.Since(start) > time.Second {
		t.Fatalf("took %s, want an immediate return", time.Since(start))
	}
}

func TestNewGitlabClientDoesNotRetryOn429(t *testing.T) {
	requests := 0

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++

		w.Header().Set("Ratelimit-Reset", strconv.FormatInt(time.Now().Add(time.Second).Unix(), 10))
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()

	baseURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}

	client, err := newGitlabClient(*baseURL)
	if err != nil {
		t.Fatal(err)
	}

	_, _, _ = client.Groups.GetGroup("top", &gitlab.GetGroupOptions{})

	if requests != 1 {
		t.Fatalf("requests = %d, want 1: rate limits are handled (and logged) by gitlabCallWithRateLimitRetry", requests)
	}
}
