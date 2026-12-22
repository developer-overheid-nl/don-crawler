package apiclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/developer-overheid-nl/don-crawler/common"
	internalUrl "github.com/developer-overheid-nl/don-crawler/internal"
	"github.com/developer-overheid-nl/don-crawler/internal/config"
	applog "github.com/developer-overheid-nl/don-crawler/internal/logging"
	"github.com/developer-overheid-nl/don-crawler/internal/retryhttp"
)

type APIClient struct {
	baseURL         string
	retryableClient *http.Client
	token           string
	xAPIKey         string
	tokenFetcher    *KeycloakTokenFetcher
}

type GitOrganisation struct {
	ID           string               `json:"id"`
	Organisation *OrganisationSummary `json:"organisation"`
	URL          string               `json:"url"`
}

type OrganisationSummary struct {
	URI   string `json:"uri"`
	Label string `json:"label"`
}

type Repository struct {
	ID            string    `json:"id"`
	RepositoryURL string    `json:"repositoryUrl"`
	IsFork        bool      `json:"isFork"`
	Archived      bool      `json:"archived"`
	Name          *string   `json:"name"`
	Description   *string   `json:"description"`
	PublicCodeURL *string   `json:"publicCodeUrl"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
	LastActivity  time.Time `json:"lastActivity"`
}

type repositoryRequest struct {
	URL              string    `json:"url"`
	Name             *string   `json:"name,omitempty"`
	ShortDescription *string   `json:"shortDescription,omitempty"`
	PublicCodeURL    *string   `json:"publicCodeUrl,omitempty"`
	IsFork           *bool     `json:"isFork,omitempty"`
	Type             string    `json:"type,omitempty"`
	Archived         *bool     `json:"archived,omitempty"`
	OrganisationURI  string    `json:"organisationUri"`
	CreatedAt        time.Time `json:"createdAt"`
	LastCrawledAt    time.Time `json:"lastCrawledAt"`
	LastActivityAt   time.Time `json:"lastActivityAt,omitempty"`
}

func NewClient() APIClient {
	cfg := config.Get()
	retryableClient := newRetryableClient()
	token := ""
	tokenFetcher := NewKeycloakTokenFetcherFromEnv()

	if tokenFetcher != nil {
		if fetched, err := tokenFetcher.Fetch(context.Background()); err == nil && fetched != "" {
			token = "Bearer " + fetched

			applog.Event("api_client", "authenticate").WithField("source", "keycloak").Debug("Bearer token fetched")
		} else if err != nil {
			applog.Event("api_client", "authenticate").WithFields(map[string]any{
				"source":          "keycloak",
				applog.FieldError: err,
			}).Warn("Bearer token could not be fetched")
		}
	} else {
		applog.Event("api_client", "authenticate").Debug("API authentication is not configured")
	}

	return APIClient{
		baseURL:         cfg.APIBaseURL,
		retryableClient: retryableClient,
		token:           token,
		xAPIKey:         cfg.APIXAPIKey,
		tokenFetcher:    tokenFetcher,
	}
}

// newRetryableClient retries a request up to three times (see
// [retryhttp]), each attempt with a time-out of 60 seconds.
func newRetryableClient() *http.Client {
	return retryhttp.NewClient(3, 60*time.Second)
}

func (clt *APIClient) Get(url string) (*http.Response, error) {
	doRequest := func(authToken string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}

		if authToken != "" {
			req.Header.Add("Authorization", authToken)
		}

		if clt.xAPIKey != "" {
			req.Header.Add("x-api-key", clt.xAPIKey)
		}

		return clt.retryableClient.Do(req)
	}

	res, err := doRequest(clt.token)
	if err != nil {
		return nil, err
	}

	if res.StatusCode != http.StatusUnauthorized {
		return res, nil
	}

	res.Body.Close()

	token, refreshErr := clt.refreshToken(context.Background())
	if refreshErr != nil {
		return nil, fmt.Errorf("GET %s unauthorized and token refresh failed: %w", url, refreshErr)
	}

	return doRequest(token)
}

func (clt *APIClient) Post(url string, body []byte) (*http.Response, error) {
	doRequest := func(authToken string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(
			context.Background(),
			http.MethodPost,
			url,
			bytes.NewBuffer(body),
		)
		if err != nil {
			return nil, err
		}

		if authToken != "" {
			req.Header.Add("Authorization", authToken)
		}

		if clt.xAPIKey != "" {
			req.Header.Add("x-api-key", clt.xAPIKey)
		}

		req.Header.Add("Content-Type", "application/json")

		return clt.retryableClient.Do(req)
	}

	res, err := doRequest(clt.token)
	if err != nil {
		return nil, err
	}

	if res.StatusCode != http.StatusUnauthorized {
		return res, nil
	}

	res.Body.Close()

	token, refreshErr := clt.refreshToken(context.Background())
	if refreshErr != nil {
		return nil, fmt.Errorf("POST %s unauthorized and token refresh failed: %w", url, refreshErr)
	}

	return doRequest(token)
}

// GetGitOrganisations returns git organisations and their code hosting URLs.
func (clt *APIClient) GetGitOrganisations() ([]common.Publisher, error) {
	page := 1
	perPage := 100
	publishers := make([]common.Publisher, 0, 25)

	for {
		endpoint, err := joinPath(clt.baseURL, "/git-organisations")
		if err != nil {
			return nil, fmt.Errorf("can't build gitOrganisations URL: %w", err)
		}

		reqURL := fmt.Sprintf("%s?page=%d&perPage=%d", endpoint, page, perPage)

		res, err := clt.Get(reqURL)
		if err != nil {
			return nil, fmt.Errorf("can't get gitOrganisations %s: %w", reqURL, err)
		}

		applog.Event("api_client", "get_git_organisations").WithFields(map[string]any{
			applog.FieldMethod:     http.MethodGet,
			applog.FieldURL:        reqURL,
			applog.FieldStatusCode: res.StatusCode,
			"rate_limit_remaining": res.Header.Get("RateLimit-Remaining"),
		}).Debug("API request completed")

		if res.StatusCode < 200 || res.StatusCode > 299 {
			res.Body.Close()

			return nil, fmt.Errorf("can't get gitOrganisations %s: HTTP status %s", reqURL, res.Status)
		}

		var gitOrgs []GitOrganisation
		if err := json.NewDecoder(res.Body).Decode(&gitOrgs); err != nil {
			res.Body.Close()

			return nil, fmt.Errorf("can't parse GET %s response: %w", reqURL, err)
		}

		res.Body.Close()

		for _, org := range gitOrgs {
			gitURL := org.URL

			orgForPost := ""

			if org.Organisation != nil && org.Organisation.URI != "" {
				orgForPost = org.Organisation.URI
			}

			var orgURL url.URL

			if gitURL != "" {
				u, err := url.Parse(gitURL)
				if err != nil {
					return nil, fmt.Errorf("can't parse organisation url %s: %w", gitURL, err)
				}

				orgURL = *u
			}

			name := org.ID
			if org.Organisation != nil && org.Organisation.Label != "" {
				name = org.Organisation.Label
			}

			id := org.ID
			if org.Organisation != nil && org.Organisation.URI != "" {
				id = org.Organisation.URI
			}

			publishers = append(publishers, common.Publisher{
				ID:              id,
				Name:            name,
				Organization:    internalUrl.URL(orgURL),
				Repositories:    nil,
				OrganisationURL: orgForPost,
			})
		}

		nextPage := parseNextPage(res.Header.Get("Link"))
		totalPages := headerInt(res.Header.Get("Total-Pages"))

		switch {
		case nextPage > page:
			page = nextPage

			continue
		case totalPages > 0 && page < totalPages:
			page++

			continue
		default:
			return publishers, nil
		}
	}
}

// Repository types sent to the register in the type field. A repository that
// is neither a fork nor a mirror has no type.
const (
	RepositoryTypeFork   = "FORK"
	RepositoryTypeMirror = "MIRROR"
)

// repositoryType returns the type of a repository for the register. A mirror
// takes precedence over a fork, because a mirror is a copy of the original.
func repositoryType(isFork *bool, isMirror bool) string {
	switch {
	case isMirror:
		return RepositoryTypeMirror
	case derefBool(isFork):
		return RepositoryTypeFork
	default:
		return ""
	}
}

// PostRepository creates a new repository entry. isFork is still sent next to
// type, so a register that does not know type yet keeps recognising forks.
func (clt *APIClient) PostRepository(
	repoURL string,
	name *string,
	description *string,
	publiccodeYml *string,
	isFork *bool,
	isMirror bool,
	archived *bool,
	organisationURI string,
	createdAt time.Time,
	lastCrawledAt time.Time,
	lastActivityAt time.Time,
) (*Repository, error) {
	body, err := json.Marshal(repositoryRequest{
		URL:              repoURL,
		Name:             name,
		ShortDescription: description,
		PublicCodeURL:    publiccodeYml,
		IsFork:           isFork,
		Type:             repositoryType(isFork, isMirror),
		Archived:         archived,
		OrganisationURI:  organisationURI,
		CreatedAt:        createdAt,
		LastCrawledAt:    lastCrawledAt,
		LastActivityAt:   lastActivityAt,
	})
	if err != nil {
		return nil, fmt.Errorf("can't marshal repository: %w", err)
	}

	endpoint, err := joinPath(clt.baseURL, "/repositories")
	if err != nil {
		return nil, fmt.Errorf("can't build repository URL: %w", err)
	}

	applog.Event("api_client", "post_repository").WithFields(map[string]any{
		applog.FieldMethod:     http.MethodPost,
		applog.FieldURL:        endpoint,
		applog.FieldRepository: repoURL,
		"repository_name":      deref(name),
		"description_present":  description != nil,
		"publiccode_present":   publiccodeYml != nil,
		"is_fork":              derefBool(isFork),
		"type":                 repositoryType(isFork, isMirror),
		"archived":             derefBool(archived),
		"organisation":         organisationURI,
	}).Debug("API request prepared")

	res, err := clt.Post(endpoint, body)
	if err != nil {
		return nil, fmt.Errorf("can't create repository: %w", err)
	}

	defer res.Body.Close()

	applog.Event("api_client", "post_repository").WithFields(map[string]any{
		applog.FieldMethod:     http.MethodPost,
		applog.FieldURL:        endpoint,
		applog.FieldStatusCode: res.StatusCode,
		"rate_limit_remaining": res.Header.Get("RateLimit-Remaining"),
	}).Debug("API request completed")

	if res.StatusCode < 200 || res.StatusCode > 299 {
		respBody, _ := io.ReadAll(res.Body)
		body := strings.TrimSpace(string(respBody))

		return nil, fmt.Errorf("can't create repository: API replied with HTTP %s: %s", res.Status, body)
	}

	created := &Repository{}
	if err := json.NewDecoder(res.Body).Decode(created); err != nil {
		return nil, fmt.Errorf("can't parse POST /repositories response: %w", err)
	}

	return created, nil
}

func (clt *APIClient) refreshToken(ctx context.Context) (string, error) {
	if clt.tokenFetcher == nil {
		return "", errors.New("token fetcher not configured")
	}

	fetched, err := clt.tokenFetcher.Fetch(ctx)
	if err != nil {
		return "", err
	}

	clt.token = "Bearer " + fetched

	return clt.token, nil
}

func joinPath(base string, paths ...string) (string, error) {
	u, err := url.Parse(base)
	if err != nil {
		return "", err
	}

	for _, p := range paths {
		u.Path = path.Join(u.Path, p)
	}

	return u.String(), nil
}

func parseNextPage(linkHeader string) int {
	if linkHeader == "" {
		return 0
	}

	parts := strings.Split(linkHeader, ",")
	for _, part := range parts {
		if !strings.Contains(part, `rel="next"`) {
			continue
		}

		start, end := strings.Index(part, "<"), strings.Index(part, ">")
		if start == -1 || end == -1 || end <= start+1 {
			continue
		}

		link := strings.TrimSpace(part[start+1 : end])

		u, err := url.Parse(link)
		if err != nil {
			continue
		}

		if pageStr := u.Query().Get("page"); pageStr != "" {
			if page, err := strconv.Atoi(pageStr); err == nil {
				return page
			}
		}
	}

	return 0
}

func headerInt(val string) int {
	if val == "" {
		return 0
	}

	i, _ := strconv.Atoi(val)

	return i
}

func deref(s *string) string {
	if s == nil {
		return ""
	}

	return *s
}

func derefBool(v *bool) bool {
	if v == nil {
		return false
	}

	return *v
}
