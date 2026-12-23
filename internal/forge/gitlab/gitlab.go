// Package gitlab is a small, unauthenticated client for the parts of the
// GitLab REST API (v4) that the crawler uses, on gitlab.com or a self-hosted
// instance. It follows the behaviour of gitlab.com/gitlab-org/api/client-go
// as the crawler configured it: no retries (the scanner handles rate
// limits), offset pagination through X-Next-Page, and requests paced by the
// RateLimit-Limit header of the first response.
package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultBaseURL is the API of gitlab.com.
	DefaultBaseURL = "https://gitlab.com/api/v4/"

	apiVersionPath = "api/v4/"
	userAgent      = "publiccode-crawler"

	headerRateLimit = "RateLimit-Limit"
	headerNextPage  = "X-Next-Page"
)

var errEmptyResponse = errors.New("empty response from the GitLab API")

// ErrNotFound is returned for 404 Not Found.
var ErrNotFound = errors.New("404 Not Found")

// Client talks to the API of one GitLab instance.
type Client struct {
	baseURL    *url.URL
	httpClient *http.Client

	limiter     *limiter
	limiterOnce sync.Once
}

// NewClient returns a client for the GitLab instance at baseURL, for example
// https://gitlab.example.org or https://gitlab.example.org/api/v4. An empty
// baseURL means gitlab.com. httpClient may be nil.
func NewClient(baseURL string, httpClient *http.Client) (*Client, error) {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}

	if !strings.HasSuffix(baseURL, "/") {
		baseURL += "/"
	}

	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("failed to parse base URL: %w", err)
	}

	if !strings.HasSuffix(u.Path, apiVersionPath) {
		u.Path += apiVersionPath
	}

	if httpClient == nil {
		httpClient = &http.Client{}
	}

	return &Client{baseURL: u, httpClient: httpClient, limiter: &limiter{}}, nil
}

// Response is the HTTP response to an API request.
type Response struct {
	StatusCode int
	Header     http.Header
	// NextPage is the X-Next-Page header, or 0 on the last page.
	NextPage int64
}

// Group holds the fields of a group the crawler uses.
type Group struct {
	ID       int64  `json:"id"`
	FullPath string `json:"full_path"`
}

// Project holds the fields of a project the crawler uses.
type Project struct {
	ID                int64       `json:"id"`
	Name              string      `json:"name"`
	PathWithNamespace string      `json:"path_with_namespace"`
	Description       string      `json:"description"`
	DefaultBranch     string      `json:"default_branch"`
	WebURL            string      `json:"web_url"`
	HTTPURLToRepo     string      `json:"http_url_to_repo"`
	Archived          bool        `json:"archived"`
	CreatedAt         *time.Time  `json:"created_at"`
	UpdatedAt         *time.Time  `json:"updated_at"`
	LastActivityAt    *time.Time  `json:"last_activity_at"`
	ForkedFromProject *ForkParent `json:"forked_from_project"`
}

// ForkParent is the project a fork was made from.
type ForkParent struct {
	ID                int64  `json:"id"`
	PathWithNamespace string `json:"path_with_namespace"`
}

// Commit holds the fields of a commit the crawler uses.
type Commit struct {
	ID            string     `json:"id"`
	CreatedAt     *time.Time `json:"created_at"`
	CommittedDate *time.Time `json:"committed_date"`
}

// GetGroup fetches a group by its full path or ID.
func (c *Client) GetGroup(ctx context.Context, group string) (*Group, *Response, error) {
	var g *Group

	resp, err := c.get(ctx, "groups/"+PathEscape(group), nil, &g)
	if err != nil {
		return nil, resp, err
	}

	if g == nil {
		return nil, resp, errEmptyResponse
	}

	return g, resp, nil
}

// ListGroupProjects lists one page of the projects of a group, optionally
// including those of all its subgroups.
func (c *Client) ListGroupProjects(
	ctx context.Context, groupID int64, includeSubgroups bool, page, perPage int,
) ([]*Project, *Response, error) {
	query := pageQuery(page, perPage)
	if includeSubgroups {
		query.Set("include_subgroups", "true")
	}

	var projects []*Project

	resp, err := c.get(ctx, "groups/"+strconv.FormatInt(groupID, 10)+"/projects", query, &projects)
	if err != nil {
		return nil, resp, err
	}

	return projects, resp, nil
}

// GetProject fetches a project by its full path or ID.
func (c *Client) GetProject(ctx context.Context, project string) (*Project, *Response, error) {
	var p *Project

	resp, err := c.get(ctx, "projects/"+PathEscape(project), nil, &p)
	if err != nil {
		return nil, resp, err
	}

	if p == nil {
		return nil, resp, errEmptyResponse
	}

	return p, resp, nil
}

// ListProjects lists one page of all projects visible on the instance.
func (c *Client) ListProjects(ctx context.Context, page, perPage int) ([]*Project, *Response, error) {
	var projects []*Project

	resp, err := c.get(ctx, "projects", pageQuery(page, perPage), &projects)
	if err != nil {
		return nil, resp, err
	}

	return projects, resp, nil
}

// ListCommits lists one page of commits of the default branch of a project.
func (c *Client) ListCommits(ctx context.Context, project string, page, perPage int) ([]*Commit, *Response, error) {
	var commits []*Commit

	resp, err := c.get(ctx, "projects/"+PathEscape(project)+"/repository/commits", pageQuery(page, perPage), &commits)
	if err != nil {
		return nil, resp, err
	}

	return commits, resp, nil
}

// PathEscape escapes a group or project path for use as one path segment.
func PathEscape(s string) string {
	return strings.ReplaceAll(url.PathEscape(s), ".", "%2E")
}

func pageQuery(page, perPage int) url.Values {
	query := url.Values{}
	if page > 0 {
		query.Set("page", strconv.Itoa(page))
	}

	if perPage > 0 {
		query.Set("per_page", strconv.Itoa(perPage))
	}

	return query
}

// get sends a GET request for the escaped path (relative to the base URL)
// and decodes the JSON response into v.
func (c *Client) get(ctx context.Context, escapedPath string, query url.Values, v any) (*Response, error) {
	if err := c.limiter.wait(ctx); err != nil {
		return nil, err
	}

	unescaped, err := url.PathUnescape(escapedPath)
	if err != nil {
		return nil, err
	}

	u := *c.baseURL
	u.RawPath = c.baseURL.Path + escapedPath
	u.Path = c.baseURL.Path + unescaped
	u.RawQuery = query.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}

	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)

	httpResp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}

	defer func() {
		_, _ = io.Copy(io.Discard, httpResp.Body)
		_ = httpResp.Body.Close()
	}()

	// Pace further requests by the rate limit of the instance, which the
	// first response tells.
	c.limiterOnce.Do(func() { c.configureLimiter(ctx, httpResp.Header) })

	resp := &Response{StatusCode: httpResp.StatusCode, Header: httpResp.Header}
	resp.NextPage, _ = strconv.ParseInt(httpResp.Header.Get(headerNextPage), 10, 64)

	if err := checkResponse(req, httpResp); err != nil {
		return resp, err
	}

	return resp, json.NewDecoder(httpResp.Body).Decode(v)
}

// configureLimiter paces requests at 2/3 of the RateLimit-Limit (requests
// per minute) with a burst of 1/3, like client-go.
func (c *Client) configureLimiter(ctx context.Context, header http.Header) {
	perMinute, _ := strconv.ParseFloat(header.Get(headerRateLimit), 64)
	if perMinute <= 0 {
		return
	}

	perSecond := perMinute / 60
	burst := int(perSecond * 0.33)

	if burst == 0 {
		burst = 1
	}

	c.limiter.configure(perSecond*0.66, burst)

	// Count the request that has just been made.
	_ = c.limiter.wait(ctx)
}

// APIError is an error response of the API other than 404.
type APIError struct {
	Method     string
	URL        string
	StatusCode int
	Header     http.Header
	Message    string
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("%s %s: %d", e.Method, e.URL, e.StatusCode)
	}

	return fmt.Sprintf("%s %s: %d %s", e.Method, e.URL, e.StatusCode, e.Message)
}

// HasStatusCode reports whether the response had statusCode.
func (e *APIError) HasStatusCode(statusCode int) bool {
	return e != nil && e.StatusCode == statusCode
}

func checkResponse(req *http.Request, r *http.Response) error {
	switch r.StatusCode {
	case http.StatusOK, http.StatusCreated, http.StatusAccepted, http.StatusNoContent, http.StatusNotModified:
		return nil
	case http.StatusNotFound:
		return ErrNotFound
	}

	path := req.URL.RawPath
	if path == "" {
		path = req.URL.Path
	}

	errResp := &APIError{
		Method:     req.Method,
		URL:        fmt.Sprintf("%s://%s%s", req.URL.Scheme, req.URL.Host, path),
		StatusCode: r.StatusCode,
		Header:     r.Header,
	}

	data, err := io.ReadAll(r.Body)
	if err == nil && strings.TrimSpace(string(data)) != "" {
		var raw any
		if err := json.Unmarshal(data, &raw); err != nil {
			errResp.Message = fmt.Sprintf("failed to parse unknown error format: %s", data)
		} else {
			errResp.Message = parseError(raw)
		}
	}

	return errResp
}

// parseError flattens the error formats of the GitLab API into one line.
func parseError(raw any) string {
	switch raw := raw.(type) {
	case string:
		return raw
	case []any:
		errs := make([]string, 0, len(raw))
		for _, v := range raw {
			errs = append(errs, parseError(v))
		}

		return fmt.Sprintf("[%s]", strings.Join(errs, ", "))
	case map[string]any:
		errs := make([]string, 0, len(raw))
		for k, v := range raw {
			errs = append(errs, fmt.Sprintf("{%s: %s}", k, parseError(v)))
		}

		sort.Strings(errs)

		return strings.Join(errs, ", ")
	default:
		return fmt.Sprintf("failed to parse unexpected error type: %T", raw)
	}
}

// limiter is a token bucket: up to burst requests at once, then one per
// 1/rate seconds. A limiter with rate 0 does not limit.
type limiter struct {
	mu     sync.Mutex
	rate   float64
	burst  float64
	tokens float64
	last   time.Time
}

func (l *limiter) configure(rate float64, burst int) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.rate = rate
	l.burst = float64(burst)
	l.tokens = float64(burst)
	l.last = time.Now()
}

// wait blocks until a request may be made.
func (l *limiter) wait(ctx context.Context) error {
	l.mu.Lock()

	if l.rate <= 0 {
		l.mu.Unlock()

		return nil
	}

	now := time.Now()
	l.tokens = min(l.burst, l.tokens+now.Sub(l.last).Seconds()*l.rate)
	l.last = now
	l.tokens--

	var delay time.Duration
	if l.tokens < 0 {
		delay = time.Duration(-l.tokens / l.rate * float64(time.Second))
	}

	l.mu.Unlock()

	if delay <= 0 {
		return nil
	}

	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
