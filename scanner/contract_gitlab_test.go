package scanner

import (
	"net/http"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/developer-overheid-nl/don-crawler/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// assertGitLabRequest legt de headers vast die elke GitLab API-request heeft:
// JSON en geen authenticatie.
func assertGitLabRequest(t *testing.T, r recordedRequest) {
	t.Helper()

	assert.Equal(t, http.MethodGet, r.Method)
	assert.Equal(t, "application/json", r.Header.Get("Accept"), r.RequestURI)
	assertHeaderAbsent(t, r.Header, "Authorization", "Private-Token", "Job-Token")
	nonEmptyUserAgent(t, r.Header)
}

func fastGitLabRateLimitFallback(t *testing.T) {
	t.Helper()

	previous := gitLabRateLimitFallbackWait
	gitLabRateLimitFallbackWait = time.Millisecond

	t.Cleanup(func() { gitLabRateLimitFallbackWait = previous })
}

func TestGitLabContractScanGroupOfRepos(t *testing.T) {
	projects := jsonArrayItems(t, testdataFile(t, "gitlab/group_projects.json"))
	require.Len(t, projects, 2)

	server, log := newContractServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		case "/api/v4/groups/gitlab-org%2Fapi":
			writeJSON(w, http.StatusOK, testdataFile(t, "gitlab/group.json"))
		case "/api/v4/groups/98461187/projects?include_subgroups=true&page=1&per_page=100":
			w.Header().Set("X-Page", "1")
			w.Header().Set("X-Next-Page", "2")
			w.Header().Set("X-Per-Page", "100")
			writeJSON(w, http.StatusOK, jsonArray(t, projects[0]))
		case "/api/v4/groups/98461187/projects?include_subgroups=true&page=2&per_page=100":
			w.Header().Set("X-Page", "2")
			w.Header().Set("X-Next-Page", "")
			w.Header().Set("X-Per-Page", "100")
			writeJSON(w, http.StatusOK, jsonArray(t, projects[1]))
		default:
			writeJSON(w, http.StatusNotFound, testdataFile(t, "gitlab/not_found.json"))
		}
	})
	publisher := common.Publisher{ID: "gitlab-org"}
	repositories := make(chan common.Repository, 10)

	require.NoError(t, GitLabScanner{}.ScanGroupOfRepos(mustURL(t, server.URL+"/gitlab-org/api"), publisher, repositories))

	got := drainRepositories(repositories)
	require.Len(t, got, 2)
	assertRepository(t, common.Repository{
		Name:         "gitlab-org/api/client-python",
		Title:        "client-python",
		Description:  "GitLab Backend Python Client",
		FileRawURL:   "https://gitlab.com/api/v4/projects/87827943/repository/files/publiccode.yml/raw?ref=main",
		URL:          mustURL(t, "https://gitlab.com/gitlab-org/api/client-python.git"),
		CanonicalURL: mustURL(t, "https://gitlab.com/gitlab-org/api/client-python.git"),
		GitBranch:    "main",
		CreatedAt:    mustTime(t, "2026-10-19T17:24:37.605Z"),
		UpdatedAt:    mustTime(t, "2026-11-02T17:51:26.024Z"),
		Publisher:    publisher,
	}, got[0])
	assert.Equal(t, "gitlab-org/api/client-ts", got[1].Name)
	assert.Equal(t, "client-typescript", got[1].Title)

	assert.Equal(t, []string{
		"GET /api/v4/groups/gitlab-org%2Fapi",
		"GET /api/v4/groups/98461187/projects?include_subgroups=true&page=1&per_page=100",
		"GET /api/v4/groups/98461187/projects?include_subgroups=true&page=2&per_page=100",
	}, log.uris())

	for _, r := range log.all() {
		assertGitLabRequest(t, r)
	}
}

func TestGitLabContractScanGroupOfReposInstanceRoot(t *testing.T) {
	projects := jsonArrayItems(t, testdataFile(t, "gitlab/group_projects.json"))

	server, log := newContractServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		case "/api/v4/projects?page=1&per_page=100":
			w.Header().Set("X-Next-Page", "2")
			writeJSON(w, http.StatusOK, jsonArray(t, projects[0]))
		case "/api/v4/projects?page=2&per_page=100":
			writeJSON(w, http.StatusOK, jsonArray(t, projects[1]))
		default:
			writeJSON(w, http.StatusNotFound, testdataFile(t, "gitlab/not_found.json"))
		}
	})
	repositories := make(chan common.Repository, 10)

	require.NoError(t, GitLabScanner{}.ScanGroupOfRepos(mustURL(t, server.URL+"/"), common.Publisher{}, repositories))

	assert.Len(t, drainRepositories(repositories), 2)
	assert.Equal(t, []string{
		"GET /api/v4/projects?page=1&per_page=100",
		"GET /api/v4/projects?page=2&per_page=100",
	}, log.uris())
}

func TestGitLabContractScanGroupOfReposGroupNotFound(t *testing.T) {
	server, log := newContractServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusNotFound, []byte(`{"message":"404 Group Not Found"}`))
	})

	err := GitLabScanner{}.ScanGroupOfRepos(mustURL(t, server.URL+"/missing/sub"), common.Publisher{}, make(chan common.Repository, 1))

	require.EqualError(t, err, "can't get GitLab group 'missing/sub': 404 Not Found")
	assert.Equal(t, []string{"GET /api/v4/groups/missing%2Fsub"}, log.uris())
}

func TestGitLabContractScanRepo(t *testing.T) {
	server, log := newContractServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		case "/api/v4/projects/gitlab-org%2Fapi%2Fclient-go":
			writeJSON(w, http.StatusOK, testdataFile(t, "gitlab/project.json"))
		default:
			writeJSON(w, http.StatusNotFound, testdataFile(t, "gitlab/not_found.json"))
		}
	})
	repoURL := mustURL(t, server.URL+"/gitlab-org/api/client-go")
	repositories := make(chan common.Repository, 1)

	require.NoError(t, GitLabScanner{}.ScanRepo(repoURL, common.Publisher{ID: "p"}, repositories))

	got := drainRepositories(repositories)
	require.Len(t, got, 1)
	assertRepository(t, common.Repository{
		Name:         "gitlab-org/api/client-go",
		Title:        "client-go",
		Description:  "GitLab Go SDK\n\nThis project has been migrated from `github.com/xanzy/go-gitlab`.\n",
		FileRawURL:   "https://gitlab.com/api/v4/projects/65271576/repository/files/publiccode.yml/raw?ref=main",
		URL:          repoURL,
		CanonicalURL: mustURL(t, "https://gitlab.com/gitlab-org/api/client-go.git"),
		GitBranch:    "main",
		CreatedAt:    mustTime(t, "2024-12-10T14:14:37.357Z"),
		UpdatedAt:    mustTime(t, "2026-12-22T15:28:54.593Z"),
		Publisher:    common.Publisher{ID: "p"},
	}, got[0])
	assert.Equal(t, []string{"GET /api/v4/projects/gitlab-org%2Fapi%2Fclient-go"}, log.uris())
	assertGitLabRequest(t, log.all()[0])
}

func TestGitLabContractScanRepoForkArchivedAndUpdatedAt(t *testing.T) {
	server, _ := newContractServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, patchJSON(t, testdataFile(t, "gitlab/project.json"), func(p map[string]any) {
			p["archived"] = true
			p["forked_from_project"] = map[string]any{"id": 1, "path_with_namespace": "upstream/client-go"}
			delete(p, "last_activity_at")
			p["updated_at"] = "2025-01-02T03:04:05.000Z"
		}))
	})
	repositories := make(chan common.Repository, 1)

	require.NoError(t, GitLabScanner{}.ScanRepo(mustURL(t, server.URL+"/gitlab-org/api/client-go"), common.Publisher{}, repositories))

	got := drainRepositories(repositories)
	require.Len(t, got, 1)
	assert.True(t, got[0].IsFork)
	assert.True(t, got[0].IsArchived)
	assert.True(t, mustTime(t, "2025-01-02T03:04:05Z").Equal(got[0].UpdatedAt))
}

func TestGitLabContractScanRepoWithoutDefaultBranchIsNotSent(t *testing.T) {
	server, _ := newContractServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, patchJSON(t, testdataFile(t, "gitlab/project.json"), func(p map[string]any) {
			delete(p, "default_branch")
		}))
	})
	repositories := make(chan common.Repository, 1)

	require.NoError(t, GitLabScanner{}.ScanRepo(mustURL(t, server.URL+"/gitlab-org/api/client-go"), common.Publisher{}, repositories))
	assert.Empty(t, drainRepositories(repositories))
}

func TestGitLabContractScanRepoNotFound(t *testing.T) {
	server, log := newContractServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusNotFound, testdataFile(t, "gitlab/not_found.json"))
	})

	err := GitLabScanner{}.ScanRepo(mustURL(t, server.URL+"/does-not-exist/nope"), common.Publisher{}, make(chan common.Repository, 1))

	require.EqualError(t, err, "404 Not Found")
	assert.Len(t, log.all(), 1)
}

func TestGitLabContractServerErrorIsNotRetried(t *testing.T) {
	server, log := newContractServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusBadGateway, []byte(`{"message":"502 Bad Gateway"}`))
	})

	err := GitLabScanner{}.ScanRepo(mustURL(t, server.URL+"/group/project"), common.Publisher{}, make(chan common.Repository, 1))

	require.EqualError(t, err, "GET "+server.URL+"/api/v4/projects/group%2Fproject: 502 {message: 502 Bad Gateway}")
	assert.Len(t, log.all(), 1)
}

func TestGitLabContractRetriesRateLimitUntilReset(t *testing.T) {
	fastGitLabRateLimitFallback(t)

	var limited atomic.Int32

	server, log := newContractServer(t, func(w http.ResponseWriter, _ *http.Request) {
		if limited.Add(1) <= 2 {
			w.Header().Set("RateLimit-Limit", "500")
			w.Header().Set("RateLimit-Remaining", "0")
			w.Header().Set("RateLimit-Reset", strconv.FormatInt(time.Now().Unix(), 10))
			w.Header().Set("Retry-After", "0")
			writeJSON(w, http.StatusTooManyRequests, []byte(`Retry later`))

			return
		}

		writeJSON(w, http.StatusOK, testdataFile(t, "gitlab/project.json"))
	})
	repositories := make(chan common.Repository, 1)

	require.NoError(t, GitLabScanner{}.ScanRepo(mustURL(t, server.URL+"/gitlab-org/api/client-go"), common.Publisher{}, repositories))

	assert.Len(t, drainRepositories(repositories), 1)
	assert.Len(t, log.all(), 3)
}

func TestGitLabContractRateLimitGivesUpAfterRetries(t *testing.T) {
	fastGitLabRateLimitFallback(t)

	server, log := newContractServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusTooManyRequests, []byte(`Retry later`))
	})

	err := GitLabScanner{}.ScanRepo(mustURL(t, server.URL+"/group/project"), common.Publisher{}, make(chan common.Repository, 1))

	var rateLimitErr RateLimitError
	require.ErrorAs(t, err, &rateLimitErr)
	assert.Equal(t, "GitLab", rateLimitErr.Provider)
	assert.Len(t, log.all(), maxGitLabRateLimitRetries+1)
}

// TestGitLabContractPacesRequestsWithRateLimitHeader legt vast dat de client
// na de eerste response het tempo aanpast aan RateLimit-Limit (requests per
// minuut): 2/3 daarvan als snelheid en 1/3 als burst (minimaal 1).
func TestGitLabContractPacesRequestsWithRateLimitHeader(t *testing.T) {
	projects := jsonArrayItems(t, testdataFile(t, "gitlab/group_projects.json"))

	server, log := newContractServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("RateLimit-Limit", "60")

		switch r.RequestURI {
		case "/api/v4/projects?page=1&per_page=100":
			w.Header().Set("X-Next-Page", "2")
			writeJSON(w, http.StatusOK, jsonArray(t, projects[0]))
		default:
			writeJSON(w, http.StatusOK, jsonArray(t, projects[1]))
		}
	})

	require.NoError(t, GitLabScanner{}.ScanGroupOfRepos(mustURL(t, server.URL+"/"), common.Publisher{}, make(chan common.Repository, 10)))

	requests := log.all()
	require.Len(t, requests, 2)
	// 60/min * 0.66 = 0.66/s: de tweede request wacht ongeveer 1,5 seconde.
	assert.GreaterOrEqual(t, requests[1].At.Sub(requests[0].At), 1200*time.Millisecond)
}

func TestGitLabContractLastCommitTime(t *testing.T) {
	server, log := newContractServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		case "/api/v4/projects/gitlab-org%2Fapi%2Fclient-go/repository/commits?page=1&per_page=1":
			w.Header().Set("X-Next-Page", "2")
			writeJSON(w, http.StatusOK, testdataFile(t, "gitlab/commits.json"))
		default:
			writeJSON(w, http.StatusNotFound, testdataFile(t, "gitlab/not_found.json"))
		}
	})

	got, err := GitLabScanner{}.LastCommitTimeFromAPI(mustURL(t, server.URL+"/gitlab-org/api/client-go.git"))

	require.NoError(t, err)
	assert.True(t, mustTime(t, "2026-12-22T16:24:42Z").Equal(got), "got %s", got)
	assert.Equal(t, []string{"GET /api/v4/projects/gitlab-org%2Fapi%2Fclient-go/repository/commits?page=1&per_page=1"}, log.uris())
	assertGitLabRequest(t, log.all()[0])
}

func TestGitLabContractLastCommitTimeFallsBackToCreatedAt(t *testing.T) {
	server, _ := newContractServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, []byte(`[{"id":"abc","created_at":"2023-04-05T06:07:08.000+02:00"}]`))
	})

	got, err := GitLabScanner{}.LastCommitTimeFromAPI(mustURL(t, server.URL+"/group/project"))

	require.NoError(t, err)
	assert.True(t, mustTime(t, "2023-04-05T04:07:08Z").Equal(got), "got %s", got)
}

func TestGitLabContractLastCommitTimeNoCommits(t *testing.T) {
	server, _ := newContractServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, []byte(`[]`))
	})

	_, err := GitLabScanner{}.LastCommitTimeFromAPI(mustURL(t, server.URL+"/group/project"))

	require.EqualError(t, err, "no commits found")
}
