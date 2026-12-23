package scanner

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/developer-overheid-nl/don-crawler/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	githubTestToken = "test-installation-token"

	githubAcceptV3          = "application/vnd.github.v3+json"
	githubAcceptRepoGet     = "application/vnd.github.scarlet-witch-preview+json, application/vnd.github.mercy-preview+json, application/vnd.github.baptiste-preview+json, application/vnd.github.nebula-preview+json"
	githubAcceptListByOrg   = "application/vnd.github.mercy-preview+json, application/vnd.github.nebula-preview+json"
	githubSecondaryLimitDoc = "https://docs.github.com/free-pro-team@latest/rest/overview/rate-limits-for-the-rest-api#about-secondary-rate-limits"
)

// assertGitHubRequest legt de headers vast die elke GitHub API-request heeft.
func assertGitHubRequest(t *testing.T, r recordedRequest, accept string) {
	t.Helper()

	assert.Equal(t, http.MethodGet, r.Method)
	assert.Equal(t, accept, r.Header.Get("Accept"), r.RequestURI)
	assert.Equal(t, "2022-11-28", r.Header.Get("X-GitHub-Api-Version"), r.RequestURI)
	assert.Equal(t, "Bearer "+githubTestToken, r.Header.Get("Authorization"), r.RequestURI)
	nonEmptyUserAgent(t, r.Header)
}

func resetGitHubCommitRateLimit(t *testing.T) {
	t.Helper()

	reset := func() {
		githubCommitRateLimit.mu.Lock()
		githubCommitRateLimit.reset = time.Time{}
		githubCommitRateLimit.mu.Unlock()
	}

	reset()
	t.Cleanup(reset)
}

// githubRepoJSON geeft de opgenomen repository-response voor owner/name.
func githubRepoJSON(t *testing.T, owner, name string) []byte {
	t.Helper()

	return patchJSON(t, testdataFile(t, "github/repo.json"), func(repo map[string]any) {
		repo["name"] = name
		repo["full_name"] = owner + "/" + name
		repo["html_url"] = "https://github.com/" + owner + "/" + name
		repo["clone_url"] = "https://github.com/" + owner + "/" + name + ".git"
	})
}

func TestGitHubContractScanRepo(t *testing.T) {
	server, log := newContractServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		case "/repos/developer-overheid-nl/don-crawler":
			writeJSON(w, http.StatusOK, testdataFile(t, "github/repo.json"))
		case "/repos/developer-overheid-nl/don-crawler/contents/":
			writeJSON(w, http.StatusOK, testdataFile(t, "github/root_contents.json"))
		default:
			writeJSON(w, http.StatusNotFound, testdataFile(t, "github/not_found.json"))
		}
	})
	scanner := githubContractScanner(t, server, githubTestToken)
	repoURL := mustURL(t, "https://github.com/developer-overheid-nl/don-crawler")
	publisher := common.Publisher{ID: "publisher-id", Name: "Publisher"}
	repositories := make(chan common.Repository, 1)

	require.NoError(t, scanner.ScanRepo(repoURL, publisher, repositories))

	got := drainRepositories(repositories)
	require.Len(t, got, 1)
	assertRepository(t, common.Repository{
		Name:         "developer-overheid-nl/don-crawler",
		Title:        "don-crawler",
		Description:  "",
		FileRawURL:   "https://raw.githubusercontent.com/developer-overheid-nl/don-crawler/main/publiccode.yml",
		URL:          repoURL,
		CanonicalURL: mustURL(t, "https://github.com/developer-overheid-nl/don-crawler.git"),
		IsFork:       false,
		IsArchived:   false,
		GitBranch:    "main",
		CreatedAt:    mustTime(t, "2025-12-03T08:25:44Z"),
		UpdatedAt:    mustTime(t, "2026-11-11T16:27:53Z"),
		Publisher:    publisher,
		Headers:      map[string]string{},
	}, got[0])

	requests := log.all()
	assert.Equal(t, []string{
		"GET /repos/developer-overheid-nl/don-crawler",
		"GET /repos/developer-overheid-nl/don-crawler/contents/",
	}, log.uris())
	assertGitHubRequest(t, requests[0], githubAcceptRepoGet)
	assertGitHubRequest(t, requests[1], githubAcceptV3)
}

func TestGitHubContractScanRepoForkArchivedAndYAML(t *testing.T) {
	server, _ := newContractServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		case "/repos/example/app":
			writeJSON(w, http.StatusOK, patchJSON(t, githubRepoJSON(t, "example", "app"), func(repo map[string]any) {
				repo["fork"] = true
				repo["archived"] = true
				repo["description"] = "Een applicatie"
				repo["default_branch"] = "develop"
			}))
		case "/repos/example/app/contents/":
			writeJSON(w, http.StatusOK, []byte(`[
				{"name":"publiccode.yaml","type":"file","download_url":"https://raw.githubusercontent.com/example/app/develop/publiccode.yaml"},
				{"name":"publiccode.yml","type":"dir","download_url":null}
			]`))
		default:
			writeJSON(w, http.StatusNotFound, testdataFile(t, "github/not_found.json"))
		}
	})
	scanner := githubContractScanner(t, server, githubTestToken)
	repositories := make(chan common.Repository, 1)

	require.NoError(t, scanner.ScanRepo(mustURL(t, "https://github.com/example/app"), common.Publisher{}, repositories))

	got := drainRepositories(repositories)
	require.Len(t, got, 1)
	assert.True(t, got[0].IsFork)
	assert.True(t, got[0].IsArchived)
	assert.Equal(t, "Een applicatie", got[0].Description)
	assert.Equal(t, "develop", got[0].GitBranch)
	// publiccode.yml gaat voor, maar is hier een map zonder download_url.
	assert.Empty(t, got[0].FileRawURL)
}

func TestGitHubContractScanRepoEmptyRepository(t *testing.T) {
	server, log := newContractServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		case "/repos/example/empty":
			writeJSON(w, http.StatusOK, githubRepoJSON(t, "example", "empty"))
		default:
			writeJSON(w, http.StatusNotFound, []byte(`{"message":"This repository is empty.","documentation_url":"https://docs.github.com/v3/repos/contents/#get-contents","status":"404"}`))
		}
	})
	scanner := githubContractScanner(t, server, githubTestToken)
	repositories := make(chan common.Repository, 1)

	require.NoError(t, scanner.ScanRepo(mustURL(t, "https://github.com/example/empty"), common.Publisher{}, repositories))

	got := drainRepositories(repositories)
	require.Len(t, got, 1)
	assert.Empty(t, got[0].FileRawURL)
	assert.Equal(t, []string{"GET /repos/example/empty", "GET /repos/example/empty/contents/"}, log.uris())
}

func TestGitHubContractScanRepoRootListingErrorIsNotRetried(t *testing.T) {
	server, log := newContractServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		case "/repos/example/app":
			writeJSON(w, http.StatusOK, githubRepoJSON(t, "example", "app"))
		default:
			writeJSON(w, http.StatusBadGateway, []byte(`{"message":"Server Error"}`))
		}
	})
	scanner := githubContractScanner(t, server, githubTestToken)
	repositories := make(chan common.Repository, 1)

	err := scanner.ScanRepo(mustURL(t, "https://github.com/example/app"), common.Publisher{}, repositories)

	require.ErrorContains(t, err, "[example/app]: failed to list repository root")
	require.ErrorContains(t, err, "502")
	assert.Empty(t, drainRepositories(repositories))
	assert.Equal(t, 1, log.count("/repos/example/app/contents/"))
}

func TestGitHubContractScanRepoNotFound(t *testing.T) {
	server, log := newContractServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusNotFound, testdataFile(t, "github/not_found.json"))
	})
	scanner := githubContractScanner(t, server, githubTestToken)

	err := scanner.ScanRepo(mustURL(t, "https://github.com/example/missing"), common.Publisher{}, make(chan common.Repository, 1))

	require.ErrorContains(t, err, "can't get repo https://github.com/example/missing")
	require.ErrorContains(t, err, "404 Not Found")
	assert.Equal(t, []string{"GET /repos/example/missing"}, log.uris())
}

func TestGitHubContractScanRepoWaitsForPrimaryRateLimit(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusTooManyRequests} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			var limited atomic.Bool

			server, log := newContractServer(t, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.RequestURI == "/repos/example/app" && limited.CompareAndSwap(false, true):

					w.Header().Set("X-RateLimit-Limit", "5000")
					w.Header().Set("X-RateLimit-Remaining", "0")
					w.Header().Set("X-RateLimit-Used", "5000")
					w.Header().Set("X-RateLimit-Resource", "core")
					w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(time.Second).Unix(), 10))
					writeJSON(w, status, []byte(`{"message":"API rate limit exceeded for installation ID 1.","documentation_url":"https://docs.github.com/rest/overview/rate-limits-for-the-rest-api","status":"`+strconv.Itoa(status)+`"}`))
				case r.RequestURI == "/repos/example/app":
					writeJSON(w, http.StatusOK, githubRepoJSON(t, "example", "app"))
				default:
					writeJSON(w, http.StatusOK, testdataFile(t, "github/root_contents.json"))
				}
			})
			scanner := githubContractScanner(t, server, githubTestToken)
			repositories := make(chan common.Repository, 1)

			require.NoError(t, scanner.ScanRepo(mustURL(t, "https://github.com/example/app"), common.Publisher{}, repositories))

			assert.Len(t, drainRepositories(repositories), 1)
			assert.Equal(t, []string{
				"GET /repos/example/app",
				"GET /repos/example/app",
				"GET /repos/example/app/contents/",
			}, log.uris())
		})
	}
}

func TestGitHubContractScanRepoWaitsForSecondaryRateLimit(t *testing.T) {
	var limited atomic.Bool

	server, log := newContractServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.RequestURI == "/repos/example/app" && limited.CompareAndSwap(false, true):

			w.Header().Set("Retry-After", "1")
			writeJSON(w, http.StatusForbidden, []byte(`{"message":"You have exceeded a secondary rate limit. Please wait a few minutes before you try again.","documentation_url":"`+githubSecondaryLimitDoc+`","status":"403"}`))
		case r.RequestURI == "/repos/example/app":
			writeJSON(w, http.StatusOK, githubRepoJSON(t, "example", "app"))
		default:
			writeJSON(w, http.StatusOK, testdataFile(t, "github/root_contents.json"))
		}
	})
	scanner := githubContractScanner(t, server, githubTestToken)
	repositories := make(chan common.Repository, 1)

	start := time.Now()
	require.NoError(t, scanner.ScanRepo(mustURL(t, "https://github.com/example/app"), common.Publisher{}, repositories))

	assert.GreaterOrEqual(t, time.Since(start), 900*time.Millisecond, "Retry-After moet worden afgewacht")
	assert.Len(t, drainRepositories(repositories), 1)
	assert.Equal(t, 2, log.count("/repos/example/app"))
}

func TestGitHubContractScanGroupOfReposPaginates(t *testing.T) {
	orgRepos := jsonArrayItems(t, testdataFile(t, "github/org_repos.json"))
	require.Len(t, orgRepos, 2)

	var serverURL string

	server, log := newContractServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		case "/orgs/developer-overheid-nl/repos":
			// GitHub verwijst in Link naar /organizations/<id>/repos; de
			// crawler gebruikt alleen het paginanummer.
			w.Header().Set("Link", fmt.Sprintf(
				`<%[1]s/organizations/160122510/repos?page=2>; rel="next", <%[1]s/organizations/160122510/repos?page=2>; rel="last"`,
				serverURL))
			writeJSON(w, http.StatusOK, jsonArray(t, orgRepos[0]))
		case "/orgs/developer-overheid-nl/repos?page=2":
			w.Header().Set("Link", fmt.Sprintf(
				`<%[1]s/organizations/160122510/repos?page=1>; rel="prev", <%[1]s/organizations/160122510/repos?page=1>; rel="first"`,
				serverURL))
			writeJSON(w, http.StatusOK, jsonArray(t, orgRepos[1]))
		case "/repos/developer-overheid-nl/don-infra":
			writeJSON(w, http.StatusOK, githubRepoJSON(t, "developer-overheid-nl", "don-infra"))
		case "/repos/developer-overheid-nl/don-static":
			writeJSON(w, http.StatusOK, githubRepoJSON(t, "developer-overheid-nl", "don-static"))
		default:
			writeJSON(w, http.StatusNotFound, testdataFile(t, "github/not_found.json"))
		}
	})
	serverURL = server.URL
	scanner := githubContractScanner(t, server, githubTestToken)
	repositories := make(chan common.Repository, 10)

	require.NoError(t, scanner.ScanGroupOfRepos(mustURL(t, "https://github.com/developer-overheid-nl"), common.Publisher{}, repositories))

	var names []string
	for _, repo := range drainRepositories(repositories) {
		names = append(names, repo.Name)
	}

	assert.Equal(t, []string{"developer-overheid-nl/don-infra", "developer-overheid-nl/don-static"}, names)
	assert.Equal(t, []string{
		"GET /orgs/developer-overheid-nl/repos",
		"GET /repos/developer-overheid-nl/don-infra",
		"GET /repos/developer-overheid-nl/don-infra/contents/",
		"GET /orgs/developer-overheid-nl/repos?page=2",
		"GET /repos/developer-overheid-nl/don-static",
		"GET /repos/developer-overheid-nl/don-static/contents/",
	}, log.uris())

	requests := log.all()
	assertGitHubRequest(t, requests[0], githubAcceptListByOrg)
	assertGitHubRequest(t, requests[3], githubAcceptListByOrg)
}

func TestGitHubContractScanGroupOfReposSkipsDotGitHub(t *testing.T) {
	server, log := newContractServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		case "/orgs/example/repos":
			writeJSON(w, http.StatusOK, jsonArray(t,
				patchJSON(t, githubRepoJSON(t, "example", ".github"), func(map[string]any) {}),
			))
		default:
			writeJSON(w, http.StatusNotFound, testdataFile(t, "github/not_found.json"))
		}
	})
	scanner := githubContractScanner(t, server, githubTestToken)

	require.NoError(t, scanner.ScanGroupOfRepos(mustURL(t, "https://github.com/example"), common.Publisher{}, make(chan common.Repository, 1)))
	assert.Equal(t, []string{"GET /orgs/example/repos"}, log.uris())
}

func TestGitHubContractScanGroupOfReposFallsBackToUser(t *testing.T) {
	server, log := newContractServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		case "/users/octocat/repos":
			writeJSON(w, http.StatusOK, jsonArray(t, githubRepoJSON(t, "octocat", "hello")))
		case "/repos/octocat/hello":
			writeJSON(w, http.StatusOK, githubRepoJSON(t, "octocat", "hello"))
		default:
			writeJSON(w, http.StatusNotFound, testdataFile(t, "github/not_found.json"))
		}
	})
	scanner := githubContractScanner(t, server, githubTestToken)
	repositories := make(chan common.Repository, 1)

	require.NoError(t, scanner.ScanGroupOfRepos(mustURL(t, "https://github.com/octocat"), common.Publisher{}, repositories))

	assert.Len(t, drainRepositories(repositories), 1)
	assert.Equal(t, []string{
		"GET /orgs/octocat/repos",
		"GET /users/octocat/repos",
		"GET /repos/octocat/hello",
		"GET /repos/octocat/hello/contents/",
	}, log.uris())
	assertGitHubRequest(t, log.all()[1], githubAcceptV3)
}

func TestGitHubContractScanGroupOfReposUserNotFound(t *testing.T) {
	server, _ := newContractServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusNotFound, testdataFile(t, "github/not_found.json"))
	})
	scanner := githubContractScanner(t, server, githubTestToken)

	err := scanner.ScanGroupOfRepos(mustURL(t, "https://github.com/nobody"), common.Publisher{}, make(chan common.Repository, 1))

	require.ErrorContains(t, err, "can't list repositories in https://github.com/nobody (not an GitHub organization?)")
	require.ErrorContains(t, err, "404")
}

func TestGitHubContractLastCommitTime(t *testing.T) {
	resetGitHubCommitRateLimit(t)

	server, log := newContractServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		case "/repos/developer-overheid-nl/don-crawler/commits?per_page=1":
			writeJSON(w, http.StatusOK, testdataFile(t, "github/commits.json"))
		default:
			writeJSON(w, http.StatusNotFound, testdataFile(t, "github/not_found.json"))
		}
	})
	scanner := githubContractScanner(t, server, githubTestToken)

	got, err := scanner.LastCommitTimeFromAPI(mustURL(t, "https://github.com/developer-overheid-nl/don-crawler.git"))

	require.NoError(t, err)
	assert.True(t, mustTime(t, "2026-12-16T13:51:40Z").Equal(got), "got %s", got)
	assert.Equal(t, []string{"GET /repos/developer-overheid-nl/don-crawler/commits?per_page=1"}, log.uris())
	assertGitHubRequest(t, log.all()[0], githubAcceptV3)
}

func TestGitHubContractLastCommitTimeFallsBackToAuthorDate(t *testing.T) {
	resetGitHubCommitRateLimit(t)

	server, _ := newContractServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, []byte(`[{"sha":"abc","commit":{"author":{"date":"2024-05-06T07:08:09Z"},"committer":{"name":"x"}}}]`))
	})
	scanner := githubContractScanner(t, server, githubTestToken)

	got, err := scanner.LastCommitTimeFromAPI(mustURL(t, "https://github.com/example/app"))

	require.NoError(t, err)
	assert.True(t, mustTime(t, "2024-05-06T07:08:09Z").Equal(got), "got %s", got)
}

func TestGitHubContractLastCommitTimeNoCommits(t *testing.T) {
	resetGitHubCommitRateLimit(t)

	server, _ := newContractServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, []byte(`[]`))
	})
	scanner := githubContractScanner(t, server, githubTestToken)

	_, err := scanner.LastCommitTimeFromAPI(mustURL(t, "https://github.com/example/app"))

	require.EqualError(t, err, "no commits found")
}

func TestGitHubContractLastCommitTimeRateLimited(t *testing.T) {
	tests := []struct {
		name    string
		respond func(w http.ResponseWriter)
	}{
		{"primary", func(w http.ResponseWriter) {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10))
			writeJSON(w, http.StatusForbidden, []byte(`{"message":"API rate limit exceeded"}`))
		}},
		{"secondary", func(w http.ResponseWriter) {
			w.Header().Set("Retry-After", "3600")
			writeJSON(w, http.StatusForbidden, []byte(`{"message":"secondary rate limit","documentation_url":"`+githubSecondaryLimitDoc+`"}`))
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetGitHubCommitRateLimit(t)

			server, log := newContractServer(t, func(w http.ResponseWriter, _ *http.Request) { tt.respond(w) })
			scanner := githubContractScanner(t, server, githubTestToken)

			start := time.Now()
			_, err := scanner.LastCommitTimeFromAPI(mustURL(t, "https://github.com/example/app"))

			require.ErrorIs(t, err, ErrLastCommitRateLimited)

			var rateLimitErr RateLimitError
			require.True(t, errors.As(err, &rateLimitErr))
			assert.Equal(t, githubProvider, rateLimitErr.Provider)
			assert.WithinDuration(t, time.Now().Add(time.Hour), rateLimitErr.Reset, 5*time.Second)
			assert.Less(t, time.Since(start), time.Second, "een wachttijd van een uur wordt niet afgewacht")
			assert.Equal(t, 1, len(log.all()))

			// Volgende aanroepen gaan niet naar de API tot de reset.
			_, err = scanner.LastCommitTimeFromAPI(mustURL(t, "https://github.com/example/other"))
			require.ErrorIs(t, err, ErrLastCommitRateLimited)
			assert.Equal(t, 1, len(log.all()))
		})
	}
}

// TestGitHubContractClientRemembersExhaustedRateLimit legt vast dat de client
// na een response met X-RateLimit-Remaining: 0 geen requests meer doet tot de
// reset, ook als die response zelf geslaagd is.
func TestGitHubContractClientRemembersExhaustedRateLimit(t *testing.T) {
	resetGitHubCommitRateLimit(t)

	reset := time.Now().Add(time.Hour)

	server, log := newContractServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-RateLimit-Limit", "5000")
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(reset.Unix(), 10))
		writeJSON(w, http.StatusOK, testdataFile(t, "github/commits.json"))
	})
	scanner := githubContractScanner(t, server, githubTestToken)

	_, err := scanner.LastCommitTimeFromAPI(mustURL(t, "https://github.com/example/app"))
	require.NoError(t, err)

	_, err = scanner.LastCommitTimeFromAPI(mustURL(t, "https://github.com/example/other"))

	var rateLimitErr RateLimitError
	require.True(t, errors.As(err, &rateLimitErr), "err = %v", err)
	assert.Equal(t, reset.Unix(), rateLimitErr.Reset.Unix())
	assert.Equal(t, []string{"GET /repos/example/app/commits?per_page=1"}, log.uris())
}

func TestGitHubContractRepositoryJSONShape(t *testing.T) {
	// De opgenomen responses bevatten de velden die de crawler gebruikt.
	var repo map[string]any
	require.NoError(t, json.Unmarshal(testdataFile(t, "github/repo.json"), &repo))

	for _, field := range []string{"name", "full_name", "description", "html_url", "clone_url", "private", "fork", "archived", "default_branch", "created_at", "updated_at"} {
		assert.Contains(t, repo, field)
	}

	assert.True(t, strings.HasPrefix(repo["clone_url"].(string), "https://github.com/"))
}
