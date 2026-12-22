package scanner

import (
	"net/http"
	"strings"
	"testing"

	"github.com/developer-overheid-nl/don-crawler/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// bitbucketContractScanner geeft een BitBucketScanner die server als
// Bitbucket API gebruikt via BITBUCKET_API_BASE_URL.
func bitbucketContractScanner(t *testing.T, serverURL string) Scanner {
	t.Helper()

	t.Setenv("BITBUCKET_API_BASE_URL", serverURL+"/2.0")

	return NewBitBucketScanner()
}

// bitbucketPage geeft een opgenomen pagina met {{BASE}} vervangen door de
// API-basis-URL van de testserver.
func bitbucketPage(t *testing.T, name, serverURL string) []byte {
	t.Helper()

	return []byte(strings.ReplaceAll(string(testdataFile(t, name)), "{{BASE}}", serverURL+"/2.0"))
}

func assertBitbucketRequest(t *testing.T, r recordedRequest) {
	t.Helper()

	assert.Equal(t, http.MethodGet, r.Method)
	assertHeaderAbsent(t, r.Header, "Authorization")
}

func TestBitbucketContractScanGroupOfRepos(t *testing.T) {
	var serverURL string

	server, log := newContractServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		case "/2.0/repositories/atlassian":
			writeJSON(w, http.StatusOK, bitbucketPage(t, "bitbucket/repositories_page1.json", serverURL))
		case "/2.0/repositories/atlassian?page=2":
			writeJSON(w, http.StatusOK, patchJSON(t, bitbucketPage(t, "bitbucket/repositories_page2.json", serverURL), func(page map[string]any) {
				repo := page["values"].([]any)[0].(map[string]any)
				repo["is_private"] = true
			}))
		case "/2.0/repositories/atlassian/atlassian-event/src/master/publiccode.yml",
			"/2.0/repositories/atlassian/atlassian-plugins/src/master/publiccode.yaml":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("publiccodeYmlVersion: \"0.4\"\n"))
		case "/2.0/repositories/atlassian/atlassian-event":
			writeJSON(w, http.StatusOK, []byte(`{"type":"repository","archived":true}`))
		case "/2.0/repositories/atlassian/atlassian-plugins":
			writeJSON(w, http.StatusOK, bitbucketPage(t, "bitbucket/repository.json", serverURL))
		default:
			writeJSON(w, http.StatusNotFound, testdataFile(t, "bitbucket/not_found.json"))
		}
	})
	serverURL = server.URL
	scanner := bitbucketContractScanner(t, server.URL)
	publisher := common.Publisher{ID: "atlassian"}
	repositories := make(chan common.Repository, 10)

	require.NoError(t, scanner.ScanGroupOfRepos(mustURL(t, "https://bitbucket.org/atlassian"), publisher, repositories))

	got := drainRepositories(repositories)
	require.Len(t, got, 2)
	assertRepository(t, common.Repository{
		Name:         "atlassian/atlassian-event",
		Title:        "Atlassian Event",
		Description:  "",
		FileRawURL:   "https://bitbucket.org/atlassian/atlassian-event/raw/master/publiccode.yml",
		URL:          mustURL(t, "https://bitbucket.org/atlassian/atlassian-event.git"),
		CanonicalURL: mustURL(t, "https://bitbucket.org/atlassian/atlassian-event.git"),
		IsFork:       false,
		IsArchived:   true,
		GitBranch:    "master",
		CreatedAt:    mustTime(t, "2011-10-13T23:35:11.622182Z"),
		UpdatedAt:    mustTime(t, "2026-12-19T17:12:14.822342Z"),
		Publisher:    publisher,
	}, got[0])
	assertRepository(t, common.Repository{
		Name:         "atlassian/atlassian-plugins",
		Title:        "atlassian-plugins",
		FileRawURL:   "https://bitbucket.org/atlassian/atlassian-plugins/raw/master/publiccode.yaml",
		URL:          mustURL(t, "https://bitbucket.org/atlassian/atlassian-plugins.git"),
		CanonicalURL: mustURL(t, "https://bitbucket.org/atlassian/atlassian-plugins.git"),
		GitBranch:    "master",
		CreatedAt:    mustTime(t, "2011-10-13T23:37:59.955067Z"),
		UpdatedAt:    mustTime(t, "2026-11-28T12:07:35.968137Z"),
		Publisher:    publisher,
	}, got[1])

	assert.Equal(t, []string{
		"GET /2.0/repositories/atlassian",
		"GET /2.0/repositories/atlassian?page=2",
		"GET /2.0/repositories/atlassian/atlassian-event/src/master/publiccode.yml",
		"GET /2.0/repositories/atlassian/atlassian-event",
		"GET /2.0/repositories/atlassian/atlassian-plugins/src/master/publiccode.yml",
		"GET /2.0/repositories/atlassian/atlassian-plugins/src/master/publiccode.yaml",
		"GET /2.0/repositories/atlassian/atlassian-plugins",
	}, log.uris())

	for _, r := range log.all() {
		assertBitbucketRequest(t, r)
	}
}

func TestBitbucketContractScanGroupOfReposWithoutPubliccode(t *testing.T) {
	var serverURL string

	server, log := newContractServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		case "/2.0/repositories/atlassian":
			writeJSON(w, http.StatusOK, bitbucketPage(t, "bitbucket/repositories_page2.json", serverURL))
		default:
			writeJSON(w, http.StatusNotFound, testdataFile(t, "bitbucket/not_found.json"))
		}
	})
	serverURL = server.URL
	scanner := bitbucketContractScanner(t, server.URL)
	repositories := make(chan common.Repository, 10)

	require.NoError(t, scanner.ScanGroupOfRepos(mustURL(t, "https://bitbucket.org/atlassian"), common.Publisher{}, repositories))

	assert.Empty(t, drainRepositories(repositories))
	assert.Equal(t, []string{
		"GET /2.0/repositories/atlassian",
		"GET /2.0/repositories/atlassian/atlassian-refapp/src/master/publiccode.yml",
		"GET /2.0/repositories/atlassian/atlassian-refapp/src/master/publiccode.yaml",
	}, log.uris())
}

func TestBitbucketContractScanGroupOfReposListError(t *testing.T) {
	server, _ := newContractServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusNotFound, testdataFile(t, "bitbucket/not_found.json"))
	})
	scanner := bitbucketContractScanner(t, server.URL)

	err := scanner.ScanGroupOfRepos(mustURL(t, "https://bitbucket.org/nobody"), common.Publisher{}, make(chan common.Repository, 1))

	require.EqualError(t, err, "can't list repositories in https://bitbucket.org/nobody: 404 Not Found")
}

func TestBitbucketContractScanGroupOfReposNextPageError(t *testing.T) {
	var serverURL string

	server, log := newContractServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		case "/2.0/repositories/atlassian":
			writeJSON(w, http.StatusOK, bitbucketPage(t, "bitbucket/repositories_page1.json", serverURL))
		default:
			writeJSON(w, http.StatusInternalServerError, []byte(`{"type":"error","error":{"message":"Something went wrong"}}`))
		}
	})
	serverURL = server.URL
	scanner := bitbucketContractScanner(t, server.URL)

	err := scanner.ScanGroupOfRepos(mustURL(t, "https://bitbucket.org/atlassian"), common.Publisher{}, make(chan common.Repository, 1))

	require.EqualError(t, err, "can't list repositories in https://bitbucket.org/atlassian: 500 Internal Server Error")
	assert.Equal(t, []string{
		"GET /2.0/repositories/atlassian",
		"GET /2.0/repositories/atlassian?page=2",
	}, log.uris())
}

func TestBitbucketContractScanRepo(t *testing.T) {
	var serverURL string

	server, log := newContractServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		case "/2.0/repositories/atlassian/atlassian-event":
			writeJSON(w, http.StatusOK, patchJSON(t, bitbucketPage(t, "bitbucket/repository.json", serverURL), func(repo map[string]any) {
				repo["parent"] = map[string]any{"type": "repository", "full_name": "upstream/atlassian-event", "slug": "atlassian-event"}
				repo["description"] = "Events"
			}))
		case "/2.0/repositories/atlassian/atlassian-event/src/HEAD/publiccode.yml":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("publiccodeYmlVersion: \"0.4\"\n"))
		default:
			writeJSON(w, http.StatusNotFound, testdataFile(t, "bitbucket/not_found.json"))
		}
	})
	serverURL = server.URL
	scanner := bitbucketContractScanner(t, server.URL)
	repoURL := mustURL(t, "https://bitbucket.org/atlassian/atlassian-event")
	repositories := make(chan common.Repository, 1)

	require.NoError(t, scanner.ScanRepo(repoURL, common.Publisher{ID: "p"}, repositories))

	got := drainRepositories(repositories)
	require.Len(t, got, 1)
	assertRepository(t, common.Repository{
		Name:         "atlassian/atlassian-event",
		Title:        "Atlassian Event",
		Description:  "Events",
		FileRawURL:   "https://bitbucket.org/atlassian/atlassian-event/raw/master/publiccode.yml",
		URL:          repoURL,
		CanonicalURL: mustURL(t, "https://bitbucket.org/atlassian/atlassian-event.git"),
		IsFork:       true,
		IsArchived:   false,
		GitBranch:    "master",
		CreatedAt:    mustTime(t, "2011-10-13T23:35:11.622182Z"),
		UpdatedAt:    mustTime(t, "2026-12-19T17:12:14.822342Z"),
		Publisher:    common.Publisher{ID: "p"},
	}, got[0])
	assert.Equal(t, []string{
		"GET /2.0/repositories/atlassian/atlassian-event",
		"GET /2.0/repositories/atlassian/atlassian-event/src/HEAD/publiccode.yml",
		"GET /2.0/repositories/atlassian/atlassian-event",
	}, log.uris())

	for _, r := range log.all() {
		assertBitbucketRequest(t, r)
	}
}

func TestBitbucketContractScanRepoWithoutPubliccode(t *testing.T) {
	var serverURL string

	server, _ := newContractServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		case "/2.0/repositories/atlassian/atlassian-event":
			writeJSON(w, http.StatusOK, bitbucketPage(t, "bitbucket/repository.json", serverURL))
		default:
			writeJSON(w, http.StatusNotFound, testdataFile(t, "bitbucket/not_found.json"))
		}
	})
	serverURL = server.URL
	scanner := bitbucketContractScanner(t, server.URL)

	err := scanner.ScanRepo(mustURL(t, "https://bitbucket.org/atlassian/atlassian-event"), common.Publisher{}, make(chan common.Repository, 1))

	require.EqualError(t, err, "[https://bitbucket.org/atlassian/atlassian-event]: no publiccode.yml: 404 Not Found")
}

func TestBitbucketContractScanRepoNotFound(t *testing.T) {
	server, log := newContractServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusNotFound, testdataFile(t, "bitbucket/not_found.json"))
	})
	scanner := bitbucketContractScanner(t, server.URL)

	err := scanner.ScanRepo(mustURL(t, "https://bitbucket.org/atlassian/missing"), common.Publisher{}, make(chan common.Repository, 1))

	require.EqualError(t, err, "404 Not Found")
	assert.Equal(t, []string{"GET /2.0/repositories/atlassian/missing"}, log.uris())
}
