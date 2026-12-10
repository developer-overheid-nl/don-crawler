package scanner

import (
	"errors"
	"testing"
	"time"
)

func TestLastCommitTimeWithRetryGivesUpOnLongWait(t *testing.T) {
	calls := 0
	start := time.Now()

	_, err := lastCommitTimeWithRetry("GitLab", func() (time.Time, error) {
		calls++

		return time.Time{}, RateLimitError{Provider: "GitLab", Reset: time.Now().Add(maxCommitRateLimitWait + time.Hour)}
	})

	if !errors.Is(err, ErrLastCommitRateLimited) {
		t.Fatalf("error = %v, want ErrLastCommitRateLimited so the caller falls back to updated_at", err)
	}

	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}

	if time.Since(start) > time.Second {
		t.Fatalf("took %s, want an immediate return", time.Since(start))
	}
}

func TestLastCommitTimeWithRetryWaitsForShortReset(t *testing.T) {
	calls := 0
	want := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	got, err := lastCommitTimeWithRetry("GitHub", func() (time.Time, error) {
		calls++
		if calls == 1 {
			return time.Time{}, RateLimitError{Provider: "GitHub", Reset: time.Now().Add(50 * time.Millisecond)}
		}

		return want, nil
	})
	if err != nil {
		t.Fatalf("error = %v", err)
	}

	if !got.Equal(want) || calls != 2 {
		t.Fatalf("got %s after %d calls, want %s after 2", got, calls, want)
	}
}
