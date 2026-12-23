package gitlab

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPathEscape(t *testing.T) {
	assert.Equal(t, "group%2Fsub%2Fmy%2Eproject", PathEscape("group/sub/my.project"))
}

func TestNewClientBaseURL(t *testing.T) {
	for in, want := range map[string]string{
		"":                                   DefaultBaseURL,
		"https://gitlab.example.org":         "https://gitlab.example.org/api/v4/",
		"https://gitlab.example.org/api/v4":  "https://gitlab.example.org/api/v4/",
		"https://gitlab.example.org/api/v4/": "https://gitlab.example.org/api/v4/",
	} {
		client, err := NewClient(in, nil)
		require.NoError(t, err)
		assert.Equal(t, want, client.baseURL.String(), in)
	}
}

func TestParseError(t *testing.T) {
	assert.Equal(t, "{error: invalid_token}, {message: {name: [has already been taken]}}",
		parseError(map[string]any{"error": "invalid_token", "message": map[string]any{"name": []any{"has already been taken"}}}))
}

func TestLimiterAllowsBurstThenPaces(t *testing.T) {
	l := &limiter{}
	l.configure(10, 2) // 10 per second, burst 2

	start := time.Now()

	for range 3 {
		require.NoError(t, l.wait(context.Background()))
	}

	elapsed := time.Since(start)
	assert.GreaterOrEqual(t, elapsed, 80*time.Millisecond)
	assert.Less(t, elapsed, 500*time.Millisecond)
}

func TestUnconfiguredLimiterDoesNotWait(t *testing.T) {
	l := &limiter{}

	start := time.Now()

	for range 100 {
		require.NoError(t, l.wait(context.Background()))
	}

	assert.Less(t, time.Since(start), 50*time.Millisecond)
}
