package apiclient

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/developer-overheid-nl/don-crawler/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Contracttests voor de retries van de register-API-client: welke statuscodes
// opnieuw geprobeerd worden, hoe vaak, met welke wachttijd en dat een POST
// dezelfde body opnieuw verstuurt.

type attempt struct {
	method string
	uri    string
	header http.Header
	body   string
	at     time.Time
}

type retryServer struct {
	mu       sync.Mutex
	attempts []attempt
}

func (s *retryServer) record(r *http.Request) int {
	body, _ := io.ReadAll(r.Body)

	s.mu.Lock()
	defer s.mu.Unlock()

	s.attempts = append(s.attempts, attempt{
		method: r.Method,
		uri:    r.RequestURI,
		header: r.Header.Clone(),
		body:   string(body),
		at:     time.Now(),
	})

	return len(s.attempts)
}

func (s *retryServer) all() []attempt {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]attempt(nil), s.attempts...)
}

// newRetryContractClient geeft een client zoals NewClient die maakt, met
// server als register-API en zonder Keycloak.
func newRetryContractClient(t *testing.T, respond func(n int, w http.ResponseWriter)) (APIClient, *retryServer) {
	t.Helper()

	recorder := &retryServer{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respond(recorder.record(r), w)
	}))
	t.Cleanup(server.Close)

	t.Setenv("KEYCLOAK_BASE_URL", "")
	t.Setenv("KEYCLOAK_REALM", "")

	cfg := config.Defaults()
	cfg.APIBaseURL = server.URL
	cfg.APIXAPIKey = "test-api-key"
	t.Cleanup(config.Set(cfg))

	return NewClient(), recorder
}

func writeOrganisations(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, `[{"id":"org-1","url":"https://github.com/example","organisation":{"uri":"https://example.org/org","label":"Example"}}]`)
}

func TestRetryContractRetriesRetryableStatusCodes(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			client, server := newRetryContractClient(t, func(n int, w http.ResponseWriter) {
				if n <= 3 {
					// Retry-After wordt gevolgd bij 429 en 503.
					w.Header().Set("Retry-After", "0")
					w.WriteHeader(status)

					return
				}

				writeOrganisations(w)
			})

			publishers, err := client.GetGitOrganisations()

			require.NoError(t, err)
			require.Len(t, publishers, 1)

			attempts := server.all()
			require.Len(t, attempts, 4, "eerste poging plus drie retries")

			for _, a := range attempts {
				assert.Equal(t, http.MethodGet, a.method)
				assert.Equal(t, "/git-organisations?page=1&perPage=100", a.uri)
				assert.Equal(t, "test-api-key", a.header.Get("X-Api-Key"))
				assert.Empty(t, a.header.Get("Authorization"))
			}
		})
	}
}

func TestRetryContractGivesUpAfterFourAttempts(t *testing.T) {
	client, server := newRetryContractClient(t, func(_ int, w http.ResponseWriter) {
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusServiceUnavailable)
	})

	_, err := client.GetGitOrganisations()

	require.Error(t, err)
	assert.Contains(t, err.Error(), "can't get gitOrganisations")
	assert.Contains(t, err.Error(), "giving up after 4 attempt(s)")
	assert.Len(t, server.all(), 4)
}

func TestRetryContractBacksOffExponentiallyWithoutRetryAfter(t *testing.T) {
	client, server := newRetryContractClient(t, func(n int, w http.ResponseWriter) {
		if n <= 2 {
			// 500 kent geen Retry-After; de wachttijd is 1s, daarna 2s.
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusInternalServerError)

			return
		}

		writeOrganisations(w)
	})

	_, err := client.GetGitOrganisations()
	require.NoError(t, err)

	attempts := server.all()
	require.Len(t, attempts, 3)
	assert.GreaterOrEqual(t, attempts[1].at.Sub(attempts[0].at), 900*time.Millisecond)
	assert.Less(t, attempts[1].at.Sub(attempts[0].at), 1900*time.Millisecond)
	assert.GreaterOrEqual(t, attempts[2].at.Sub(attempts[1].at), 1900*time.Millisecond)
}

func TestRetryContractDoesNotRetryOtherStatusCodes(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusNotImplemented} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			client, server := newRetryContractClient(t, func(_ int, w http.ResponseWriter) {
				w.WriteHeader(status)
			})

			_, err := client.GetGitOrganisations()

			require.Error(t, err)
			assert.Contains(t, err.Error(), "HTTP status")
			assert.Len(t, server.all(), 1)
		})
	}
}

func TestRetryContractRetriesPostWithSameBody(t *testing.T) {
	client, server := newRetryContractClient(t, func(n int, w http.ResponseWriter) {
		if n == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusServiceUnavailable)

			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"id":"repo-1"}`)
	})

	isFork := false
	created, err := client.PostRepository(
		"https://github.com/example/repo.git", nil, nil, nil, &isFork, false, nil,
		"https://example.org/org", time.Time{}, time.Time{}, time.Time{},
	)

	require.NoError(t, err)
	assert.Equal(t, "repo-1", created.ID)

	attempts := server.all()
	require.Len(t, attempts, 2)
	assert.NotEmpty(t, attempts[0].body)
	assert.Equal(t, attempts[0].body, attempts[1].body)

	for _, a := range attempts {
		assert.Equal(t, http.MethodPost, a.method)
		assert.Equal(t, "/repositories", a.uri)
		assert.Equal(t, "application/json", a.header.Get("Content-Type"))
		assert.Equal(t, "test-api-key", a.header.Get("X-Api-Key"))
	}
}

func TestRetryContractRetriesConnectionErrors(t *testing.T) {
	// Een server die de verbinding direct sluit: een netwerkfout die opnieuw
	// geprobeerd wordt.
	client, server := newRetryContractClient(t, func(n int, w http.ResponseWriter) {
		if n == 1 {
			hijacker, ok := w.(http.Hijacker)
			if !ok {
				panic("no hijacker")
			}

			conn, _, err := hijacker.Hijack()
			if err == nil {
				_ = conn.Close()
			}

			return
		}

		writeOrganisations(w)
	})

	publishers, err := client.GetGitOrganisations()

	require.NoError(t, err)
	assert.Len(t, publishers, 1)
	assert.Len(t, server.all(), 2)
}
