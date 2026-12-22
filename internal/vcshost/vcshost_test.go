package vcshost

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mustParse(t *testing.T, raw string) *url.URL {
	t.Helper()

	u, err := url.Parse(raw)
	require.NoError(t, err)

	return u
}

// resetCaches leegt de host-caches en zet de HTTP-client terug na de test.
func resetCaches(t *testing.T) {
	t.Helper()

	gitlabDomains.Clear()
	giteaLikeDomains.Clear()

	original := httpClient

	t.Cleanup(func() {
		httpClient = original

		gitlabDomains.Clear()
		giteaLikeDomains.Clear()
	})
}

// noNetwork laat elk request falen, zodat tests zonder netwerk draaien en
// aantonen dat bekende hosts geen request doen.
type noNetwork struct{ calls atomic.Int32 }

func (n *noNetwork) RoundTrip(*http.Request) (*http.Response, error) {
	n.calls.Add(1)

	return nil, http.ErrHandlerTimeout
}

func TestIsGitHubAndIsBitBucket(t *testing.T) {
	tests := []struct {
		raw       string
		github    bool
		bitbucket bool
	}{
		// Vormen uit de go-vcsurl-tests.
		{"https://github.com/italia", true, false},
		{"https://github.com/italia/developers-italia-backend", true, false},
		{"https://github.com/italia/developers-italia-backend.git", true, false},
		{"https://github.com/italia/developers-italia-backend/", true, false},
		{"https://github.com/italia/developers-italia-backend/blob/main/publiccode.yml", true, false},
		{"https://raw.githubusercontent.com/italia/developers-italia-backend/main/publiccode.yml", true, false},
		{"http://github.com/italia", true, false},
		{"https://bitbucket.org/Comune_Venezia", false, true},
		{"https://bitbucket.org/Comune_Venezia/zucca", false, true},
		{"https://bitbucket.org/Comune_Venezia/zucca/src/master/publiccode.yml", false, true},
		{"https://bitbucket.org/Comune_Venezia/zucca/raw/master/publiccode.yml", false, true},
		// Exacte host-vergelijking, net als go-vcsurl.
		{"https://www.github.com/italia", false, false},
		{"https://github.com:443/italia", false, false},
		{"https://GitHub.com/italia", false, false},
		{"https://gist.github.com/italia", false, false},
		{"https://www.bitbucket.org/foo", false, false},
		{"https://api.bitbucket.org/2.0/repositories/foo", false, false},
		{"https://gitlab.com/foo/bar", false, false},
		{"https://code.overheid.nl/foo/bar", false, false},
		{"", false, false},
	}

	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			u := mustParse(t, tt.raw)
			assert.Equal(t, tt.github, IsGitHub(u))
			assert.Equal(t, tt.bitbucket, IsBitBucket(u))
		})
	}
}

func TestIsGitLabKnownHostsDoNoRequest(t *testing.T) {
	resetCaches(t)

	transport := &noNetwork{}
	httpClient = &http.Client{Transport: transport}

	for _, raw := range []string{
		"https://gitlab.com/gitlab-org",
		"https://gitlab.com/gitlab-org/gitlab",
		"https://gitlab.com/gitlab-org/subgroup/project/-/blob/master/README.md",
		"http://gitlab.com/gitlab-org",
	} {
		assert.True(t, IsGitLab(mustParse(t, raw)), raw)
	}

	assert.Zero(t, transport.calls.Load())
}

func TestIsGitLabSelfHosted(t *testing.T) {
	tests := []struct {
		name   string
		cookie string
		want   bool
	}{
		{"gitlab session cookie", "_gitlab_session", true},
		{"other cookie", "session", false},
		{"no cookie", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetCaches(t)

			var requests atomic.Int32

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				assert.Equal(t, "/api", r.URL.Path)

				if tt.cookie != "" {
					http.SetCookie(w, &http.Cookie{Name: tt.cookie, Value: "x"})
				}
			}))
			t.Cleanup(server.Close)

			httpClient = server.Client()

			// Organisatie-, repo- en bestands-URL op dezelfde host.
			for _, path := range []string{"/group", "/group/sub/project", "/group/project/-/blob/main/README.md"} {
				assert.Equal(t, tt.want, IsGitLab(mustParse(t, server.URL+path)), path)
			}

			assert.EqualValues(t, 1, requests.Load(), "resultaat wordt per host gecachet")
		})
	}
}

func TestIsGitLabCachesFailedProbeAsFalse(t *testing.T) {
	resetCaches(t)

	transport := &noNetwork{}
	httpClient = &http.Client{Transport: transport}

	u := mustParse(t, "https://git.example.org/group/project")
	assert.False(t, IsGitLab(u))
	assert.False(t, IsGitLab(u))
	assert.EqualValues(t, 1, transport.calls.Load())
}

func TestIsForgejoAndIsGitea(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		forgejo bool
		gitea   bool
	}{
		{"forgejo", `{"consumes":["application/json"],"info":{"title":"Forgejo API","version":"11.0.0"}}`, true, false},
		{"gitea", `{"consumes":["application/json"],"info":{"title":"Gitea API","version":"1.24.0"}}`, false, true},
		{"other", `{"info":{"title":"Some API"}}`, false, false},
		{"not found", ``, false, false},
		{"title without quotes", `Forgejo API`, false, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetCaches(t)

			var requests atomic.Int32

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				assert.Equal(t, "/swagger.v1.json", r.URL.Path)
				assert.Equal(t, "bytes=0-511", r.Header.Get("Range"))

				if tt.body == "" {
					http.NotFound(w, r)

					return
				}

				_, _ = w.Write([]byte(tt.body))
			}))
			t.Cleanup(server.Close)

			httpClient = server.Client()

			for _, path := range []string{"/org", "/org/repo", "/org/repo/src/branch/main/publiccode.yml"} {
				u := mustParse(t, server.URL+path)
				assert.Equal(t, tt.forgejo, IsForgejo(u), path)
				assert.Equal(t, tt.gitea, IsGitea(u), path)
			}

			assert.EqualValues(t, 1, requests.Load(), "resultaat wordt per host gecachet")
		})
	}
}

func TestDetectGiteaLikeReadsOnlyFirst512Bytes(t *testing.T) {
	resetCaches(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		padding := make([]byte, 600)
		for i := range padding {
			padding[i] = ' '
		}

		_, _ = w.Write(append(padding, []byte(`"Forgejo API"`)...))
	}))
	t.Cleanup(server.Close)

	httpClient = server.Client()

	assert.False(t, IsForgejo(mustParse(t, server.URL+"/org")))
}

func TestDetectGiteaLikeDoesNotCacheFailedRequest(t *testing.T) {
	resetCaches(t)

	transport := &noNetwork{}
	httpClient = &http.Client{Transport: transport}

	u := mustParse(t, "https://code.example.org/org/repo")
	assert.False(t, IsForgejo(u))
	assert.False(t, IsGitea(u))
	assert.EqualValues(t, 2, transport.calls.Load())
}
