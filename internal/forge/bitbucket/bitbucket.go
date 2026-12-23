// Package bitbucket is a small, unauthenticated client for the parts of the
// Bitbucket Cloud REST API (2.0) that the crawler uses. It follows the
// behaviour of ktrysmt/go-bitbucket, which it replaces: the base URL comes
// from BITBUCKET_API_BASE_URL, and a repository listing follows the "next"
// links of all pages.
package bitbucket

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"
)

// DefaultBaseURL is the Bitbucket Cloud API.
const DefaultBaseURL = "https://api.bitbucket.org/2.0"

// timeLayout is the format of created_on and updated_on.
const timeLayout = "2006-01-02T15:04:05.000000+00:00"

// Client talks to the Bitbucket API.
type Client struct {
	baseURL    *url.URL
	httpClient *http.Client
}

// NewClient returns a client for the API at baseURL. httpClient may be nil.
func NewClient(baseURL string, httpClient *http.Client) (*Client, error) {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}

	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("unable to parse Bitbucket base Url: %w", err)
	}

	if httpClient == nil {
		httpClient = &http.Client{}
	}

	return &Client{baseURL: u, httpClient: httpClient}, nil
}

// NewClientFromEnv returns a client for the API in BITBUCKET_API_BASE_URL,
// or Bitbucket Cloud if that is not set.
func NewClientFromEnv() (*Client, error) {
	return NewClient(os.Getenv("BITBUCKET_API_BASE_URL"), nil)
}

// HTTPClient returns the HTTP client the client uses.
func (c *Client) HTTPClient() *http.Client {
	return c.httpClient
}

// Repository holds the fields of a repository the crawler uses.
type Repository struct {
	Slug        string
	Name        string
	FullName    string
	Description string
	IsPrivate   bool
	MainBranch  string
	// Parent is set for a fork.
	Parent    *Repository
	CreatedOn *time.Time
	UpdatedOn *time.Time
}

type repositoryJSON struct {
	Type        string `json:"type"`
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	FullName    string `json:"full_name"`
	Description string `json:"description"`
	IsPrivate   bool   `json:"is_private"`
	Mainbranch  *struct {
		Name string `json:"name"`
	} `json:"mainbranch"`
	Parent    *repositoryJSON `json:"parent"`
	CreatedOn *string         `json:"created_on"`
	UpdatedOn *string         `json:"updated_on"`
	Error     *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (r *repositoryJSON) repository() (*Repository, error) {
	if r.Type == "error" {
		message := ""
		if r.Error != nil {
			message = r.Error.Message
		}

		return nil, fmt.Errorf("bitbucket API error: %s", message)
	}

	repo := &Repository{
		Slug:        r.Slug,
		Name:        r.Name,
		FullName:    r.FullName,
		Description: r.Description,
		IsPrivate:   r.IsPrivate,
	}

	if r.Mainbranch != nil {
		repo.MainBranch = r.Mainbranch.Name
	}

	var err error
	if repo.CreatedOn, err = parseTime(r.CreatedOn); err != nil {
		return nil, err
	}

	if repo.UpdatedOn, err = parseTime(r.UpdatedOn); err != nil {
		return nil, err
	}

	if r.Parent != nil {
		if repo.Parent, err = r.Parent.repository(); err != nil {
			return nil, err
		}
	}

	return repo, nil
}

// parseTime parses a Bitbucket timestamp in UTC. Besides the format
// Bitbucket uses it accepts any RFC 3339 timestamp.
func parseTime(value *string) (*time.Time, error) {
	if value == nil {
		return nil, nil //nolint:nilnil // a missing time is not an error
	}

	t, err := time.Parse(timeLayout, *value)
	if err != nil {
		var rfcErr error
		if t, rfcErr = time.Parse(time.RFC3339Nano, *value); rfcErr != nil {
			return nil, err
		}
	}

	t = t.UTC()

	return &t, nil
}

type page struct {
	Values []json.RawMessage `json:"values"`
	Next   string            `json:"next"`
}

// ListRepositories lists all repositories of a workspace, following the
// "next" links of the pages. A repository that cannot be decoded is left
// out.
func (c *Client) ListRepositories(ctx context.Context, owner string) ([]Repository, error) {
	if owner == "" {
		return nil, fmt.Errorf("owner / workspace name not passed in")
	}

	body, err := c.get(ctx, c.endpoint("/repositories/%s", owner))
	if err != nil {
		return nil, err
	}

	var current page
	if err := json.Unmarshal(body, &current); err != nil {
		return nil, err
	}

	values := current.Values

	// Like go-bitbucket: the "next" links are only followed if the first
	// page has values. A later page that cannot be decoded ends the listing.
	for len(values) > 0 && current.Next != "" {
		body, err := c.get(ctx, current.Next)
		if err != nil {
			return nil, err
		}

		current = page{}
		_ = json.Unmarshal(body, &current)
		values = append(values, current.Values...)
	}

	repos := make([]Repository, 0, len(values))

	for _, value := range values {
		var raw repositoryJSON
		if err := json.Unmarshal(value, &raw); err != nil {
			continue
		}

		repo, err := raw.repository()
		if err != nil {
			continue
		}

		repos = append(repos, *repo)
	}

	return repos, nil
}

// GetRepository fetches a repository.
func (c *Client) GetRepository(ctx context.Context, owner, slug string) (*Repository, error) {
	body, err := c.get(ctx, c.endpoint("/repositories/%s/%s", owner, slug))
	if err != nil {
		return nil, err
	}

	var raw repositoryJSON
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}

	return raw.repository()
}

// GetFileContent returns the content of the file at path in revision ref.
func (c *Client) GetFileContent(ctx context.Context, owner, slug, ref, path string) ([]byte, error) {
	return c.get(ctx, c.endpoint("/repositories/%s/%s/src/%s/%s", owner, slug, ref, path))
}

func (c *Client) endpoint(format string, args ...any) string {
	return fmt.Sprintf("%s://%s%s", c.baseURL.Scheme, c.baseURL.Host, c.baseURL.Path) + fmt.Sprintf(format, args...)
}

// UnexpectedResponseStatusError is a response with a status other than 200,
// 201, 202 or 204.
type UnexpectedResponseStatusError struct {
	Status     string
	StatusCode int
	Body       []byte
}

func (e *UnexpectedResponseStatusError) Error() string {
	return e.Status
}

func (c *Client) get(ctx context.Context, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)

	switch resp.StatusCode {
	case http.StatusOK, http.StatusCreated, http.StatusAccepted, http.StatusNoContent:
	default:
		if err != nil {
			body = []byte(fmt.Sprintf("could not read the response body: %v", err))
		}

		return nil, &UnexpectedResponseStatusError{Status: resp.Status, StatusCode: resp.StatusCode, Body: body}
	}

	if err != nil {
		return nil, err
	}

	return body, nil
}
