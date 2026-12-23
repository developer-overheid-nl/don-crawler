// Package github is a small client for the parts of the GitHub REST API
// that the crawler uses. It follows the behaviour of google/go-github, which
// it replaces: the same requests and headers, pagination through the Link
// header, and the same handling of primary and secondary rate limits,
// including remembering an exhausted rate limit so no requests are made
// until it resets.
package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultBaseURL is the GitHub REST API.
	DefaultBaseURL = "https://api.github.com/"

	apiVersion = "2022-11-28"
	userAgent  = "publiccode-crawler"

	headerRateLimit     = "X-RateLimit-Limit"
	headerRateRemaining = "X-RateLimit-Remaining"
	headerRateReset     = "X-RateLimit-Reset"
	headerRetryAfter    = "Retry-After"

	mediaTypeV3 = "application/vnd.github.v3+json"

	// Preview media types that go-github sent; GitHub ignores them nowadays,
	// they are kept so the requests stay the same.
	mediaTypeCodesOfConductPreview       = "application/vnd.github.scarlet-witch-preview+json"
	mediaTypeTopicsPreview               = "application/vnd.github.mercy-preview+json"
	mediaTypeRepositoryTemplatePreview   = "application/vnd.github.baptiste-preview+json"
	mediaTypeRepositoryVisibilityPreview = "application/vnd.github.nebula-preview+json"

	// maxErrorBodySize limits how much of an error response is read.
	maxErrorBodySize = 1 << 20
)

var errEmptyResponse = errors.New("empty response from the GitHub API")

// ErrPathForbidden is returned for a request path containing "..".
var ErrPathForbidden = errors.New("path must not contain '..' due to auth vulnerability issue")

// TokenFunc returns the token sent as "Authorization: Bearer <token>".
type TokenFunc func(ctx context.Context) (string, error)

// Client talks to the GitHub REST API.
type Client struct {
	baseURL    *url.URL
	httpClient *http.Client
	token      TokenFunc

	mu                      sync.Mutex
	rate                    Rate
	secondaryRateLimitReset time.Time
}

// NewClient returns a client for the API at baseURL (with a trailing slash).
// httpClient may be nil; token may be nil for unauthenticated requests.
func NewClient(baseURL string, httpClient *http.Client, token TokenFunc) (*Client, error) {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}

	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, err
	}

	if !strings.HasSuffix(u.Path, "/") {
		return nil, fmt.Errorf("baseURL must have a trailing slash, but %q does not", baseURL)
	}

	if httpClient == nil {
		httpClient = &http.Client{}
	}

	return &Client{baseURL: u, httpClient: httpClient, token: token}, nil
}

// Rate is the primary rate limit reported by the X-RateLimit-* headers.
type Rate struct {
	Limit     int
	Remaining int
	Reset     time.Time
}

// Response is the HTTP response to an API request.
type Response struct {
	StatusCode int
	Header     http.Header
	Rate       Rate
	// NextPage is the page in the rel="next" link of the Link header, or 0.
	NextPage int
}

// Repository holds the fields of a repository the crawler uses.
type Repository struct {
	Name          string    `json:"name"`
	FullName      string    `json:"full_name"`
	Description   string    `json:"description"`
	URL           string    `json:"url"`
	HTMLURL       string    `json:"html_url"`
	CloneURL      string    `json:"clone_url"`
	DefaultBranch string    `json:"default_branch"`
	Private       bool      `json:"private"`
	Fork          bool      `json:"fork"`
	Archived      bool      `json:"archived"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// RepositoryContent is a file or directory in a repository.
type RepositoryContent struct {
	Name        string  `json:"name"`
	Type        string  `json:"type"`
	DownloadURL *string `json:"download_url"`
}

// RepositoryCommit is a commit as listed by ListCommits.
type RepositoryCommit struct {
	SHA    string  `json:"sha"`
	Commit *Commit `json:"commit"`
}

// Commit is the git commit of a RepositoryCommit.
type Commit struct {
	Author    *CommitAuthor `json:"author"`
	Committer *CommitAuthor `json:"committer"`
}

// CommitAuthor is the author or committer of a commit.
type CommitAuthor struct {
	Date *time.Time `json:"date"`
}

// GetRepository fetches a repository.
func (c *Client) GetRepository(ctx context.Context, owner, repo string) (*Repository, *Response, error) {
	var repository *Repository

	resp, err := c.get(ctx, fmt.Sprintf("repos/%v/%v", owner, repo), strings.Join([]string{
		mediaTypeCodesOfConductPreview,
		mediaTypeTopicsPreview,
		mediaTypeRepositoryTemplatePreview,
		mediaTypeRepositoryVisibilityPreview,
	}, ", "), &repository)
	if err != nil {
		return nil, resp, err
	}

	if repository == nil {
		return nil, resp, errEmptyResponse
	}

	return repository, resp, nil
}

// GetContents fetches the file or the directory listing at path; exactly one
// of the two results is set.
func (c *Client) GetContents(
	ctx context.Context, owner, repo, path string,
) (*RepositoryContent, []*RepositoryContent, *Response, error) {
	escapedPath := (&url.URL{Path: strings.TrimSuffix(path, "/")}).String()

	var raw json.RawMessage

	resp, err := c.get(ctx, fmt.Sprintf("repos/%v/%v/contents/%v", owner, repo, escapedPath), mediaTypeV3, &raw)
	if err != nil {
		return nil, nil, resp, err
	}

	var file *RepositoryContent

	fileErr := json.Unmarshal(raw, &file)
	if fileErr == nil {
		return file, nil, resp, nil
	}

	var directory []*RepositoryContent

	dirErr := json.Unmarshal(raw, &directory)
	if dirErr == nil {
		return nil, directory, resp, nil
	}

	return nil, nil, resp, fmt.Errorf("unmarshaling failed for both file and directory content: %w and %w",
		fileErr, dirErr)
}

// ListByOrg lists the repositories of an organisation; page 0 is the first
// page.
func (c *Client) ListByOrg(ctx context.Context, org string, page int) ([]*Repository, *Response, error) {
	var repos []*Repository

	resp, err := c.get(ctx, withPage(fmt.Sprintf("orgs/%v/repos", org), page),
		mediaTypeTopicsPreview+", "+mediaTypeRepositoryVisibilityPreview, &repos)
	if err != nil {
		return nil, resp, err
	}

	return repos, resp, nil
}

// ListByUser lists the first page of public repositories of a user.
func (c *Client) ListByUser(ctx context.Context, user string) ([]*Repository, *Response, error) {
	var repos []*Repository

	resp, err := c.get(ctx, fmt.Sprintf("users/%v/repos", user), mediaTypeV3, &repos)
	if err != nil {
		return nil, resp, err
	}

	return repos, resp, nil
}

// ListCommits lists the latest perPage commits of the default branch.
func (c *Client) ListCommits(
	ctx context.Context, owner, repo string, perPage int,
) ([]*RepositoryCommit, *Response, error) {
	path := fmt.Sprintf("repos/%v/%v/commits", owner, repo)
	if perPage > 0 {
		path += "?per_page=" + strconv.Itoa(perPage)
	}

	var commits []*RepositoryCommit

	resp, err := c.get(ctx, path, mediaTypeV3, &commits)
	if err != nil {
		return nil, resp, err
	}

	return commits, resp, nil
}

func withPage(path string, page int) string {
	if page <= 0 {
		return path
	}

	return path + "?page=" + strconv.Itoa(page)
}

// get sends a GET request for path (relative to the base URL) and decodes
// the JSON response into v.
func (c *Client) get(ctx context.Context, path, accept string, v any) (*Response, error) {
	if slices.Contains(strings.Split(strings.SplitN(path, "?", 2)[0], "/"), "..") {
		return nil, ErrPathForbidden
	}

	u, err := c.baseURL.Parse(path)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}

	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("X-GitHub-Api-Version", apiVersion)

	// Like go-github: no request while a known rate limit lasts.
	if err := c.checkRateLimitBeforeDo(req); err != nil {
		return &Response{StatusCode: http.StatusForbidden, Header: http.Header{}, Rate: err.Rate}, err
	}

	if err := c.checkSecondaryRateLimitBeforeDo(req); err != nil {
		return &Response{StatusCode: http.StatusForbidden, Header: http.Header{}}, err
	}

	if c.token != nil {
		token, err := c.token(ctx)
		if err != nil {
			return nil, err
		}

		req.Header.Set("Authorization", "Bearer "+token)
	}

	httpResp, err := c.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		return nil, err
	}
	defer httpResp.Body.Close()

	resp := newResponse(httpResp)

	c.mu.Lock()
	c.rate = resp.Rate
	c.mu.Unlock()

	if err := checkResponse(req, httpResp, resp); err != nil {
		var abuse *AbuseRateLimitError
		if errors.As(err, &abuse) && abuse.RetryAfter != nil {
			c.mu.Lock()
			c.secondaryRateLimitReset = time.Now().Add(*abuse.RetryAfter)
			c.mu.Unlock()
		}

		return resp, err
	}

	if err := json.NewDecoder(httpResp.Body).Decode(v); err != nil && !errors.Is(err, io.EOF) {
		return resp, err
	}

	return resp, nil
}

func (c *Client) checkRateLimitBeforeDo(req *http.Request) *RateLimitError {
	c.mu.Lock()
	rate := c.rate
	c.mu.Unlock()

	if rate.Reset.IsZero() || rate.Remaining != 0 || !time.Now().Before(rate.Reset) {
		return nil
	}

	return &RateLimitError{
		Method:     req.Method,
		URL:        req.URL.String(),
		StatusCode: http.StatusForbidden,
		Rate:       rate,
		Message: fmt.Sprintf("API rate limit of %v still exceeded until %v, not making remote request.",
			rate.Limit, rate.Reset),
	}
}

func (c *Client) checkSecondaryRateLimitBeforeDo(req *http.Request) *AbuseRateLimitError {
	c.mu.Lock()
	secondary := c.secondaryRateLimitReset
	c.mu.Unlock()

	if secondary.IsZero() || !time.Now().Before(secondary) {
		return nil
	}

	retryAfter := time.Until(secondary)

	return &AbuseRateLimitError{
		Method:     req.Method,
		URL:        req.URL.String(),
		StatusCode: http.StatusForbidden,
		Message:    fmt.Sprintf("API secondary rate limit exceeded until %v, not making remote request.", secondary),
		RetryAfter: &retryAfter,
	}
}

func newResponse(r *http.Response) *Response {
	return &Response{
		StatusCode: r.StatusCode,
		Header:     r.Header,
		Rate:       parseRate(r.Header),
		NextPage:   nextPage(r.Header),
	}
}

func parseRate(header http.Header) Rate {
	var rate Rate

	rate.Limit, _ = strconv.Atoi(header.Get(headerRateLimit))
	rate.Remaining, _ = strconv.Atoi(header.Get(headerRateRemaining))

	if v, _ := strconv.ParseInt(header.Get(headerRateReset), 10, 64); v != 0 {
		rate.Reset = time.Unix(v, 0)
	}

	return rate
}

// nextPage returns the page number of the rel="next" link in the first Link
// header, or 0.
func nextPage(header http.Header) int {
	links := header.Values("Link")
	if len(links) == 0 {
		return 0
	}

	for link := range strings.SplitSeq(links[0], ",") {
		segments := strings.Split(strings.TrimSpace(link), ";")
		if len(segments) < 2 {
			continue
		}

		if !strings.HasPrefix(segments[0], "<") || !strings.HasSuffix(segments[0], ">") {
			continue
		}

		u, err := url.Parse(segments[0][1 : len(segments[0])-1])
		if err != nil {
			continue
		}

		page := u.Query().Get("page")
		if page == "" {
			page = u.Query().Get("since")
		}

		if page == "" {
			continue
		}

		for _, segment := range segments[1:] {
			if strings.TrimSpace(segment) == `rel="next"` {
				n, _ := strconv.Atoi(page)

				return n
			}
		}
	}

	return 0
}

// parseSecondaryRate returns how long to wait after a secondary rate limit:
// Retry-After in seconds, or else until X-RateLimit-Reset.
func parseSecondaryRate(header http.Header) *time.Duration {
	if v := header.Get(headerRetryAfter); v != "" {
		seconds, _ := strconv.ParseInt(v, 10, 64)
		retryAfter := time.Duration(seconds) * time.Second

		return &retryAfter
	}

	if v := header.Get(headerRateReset); v != "" {
		seconds, _ := strconv.ParseInt(v, 10, 64)
		retryAfter := time.Until(time.Unix(seconds, 0))

		return &retryAfter
	}

	return nil
}

type errorBody struct {
	Message          string `json:"message"`
	DocumentationURL string `json:"documentation_url"`
}

// checkResponse returns an error for a response outside the 2xx range or
// with 202 Accepted.
func checkResponse(req *http.Request, r *http.Response, resp *Response) error {
	if r.StatusCode == http.StatusAccepted {
		return ErrAccepted
	}

	if r.StatusCode >= 200 && r.StatusCode <= 299 {
		return nil
	}

	data, _ := io.ReadAll(io.LimitReader(r.Body, maxErrorBodySize))

	var body errorBody

	_ = json.Unmarshal(data, &body)

	limited := r.StatusCode == http.StatusForbidden || r.StatusCode == http.StatusTooManyRequests

	switch {
	case limited && r.Header.Get(headerRateRemaining) == "0":
		return &RateLimitError{
			Method: req.Method, URL: req.URL.String(), StatusCode: r.StatusCode,
			Rate: resp.Rate, Message: body.Message,
		}
	case limited && (strings.HasSuffix(body.DocumentationURL, "#abuse-rate-limits") ||
		strings.HasSuffix(body.DocumentationURL, "secondary-rate-limits")):
		return &AbuseRateLimitError{
			Method: req.Method, URL: req.URL.String(), StatusCode: r.StatusCode,
			Message: body.Message, RetryAfter: parseSecondaryRate(r.Header),
		}
	default:
		return &APIError{
			Method: req.Method, URL: req.URL.String(), StatusCode: r.StatusCode,
			Message: body.Message, DocumentationURL: body.DocumentationURL,
		}
	}
}

// ErrAccepted is returned for 202 Accepted: GitHub is still preparing the
// result.
var ErrAccepted = errors.New("job scheduled on GitHub side; try again later")

// APIError is an error response of the API.
type APIError struct {
	Method           string
	URL              string
	StatusCode       int
	Message          string
	DocumentationURL string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("%v %v: %d %v", e.Method, e.URL, e.StatusCode, e.Message)
}

// RateLimitError means the primary rate limit is exhausted until Rate.Reset.
type RateLimitError struct {
	Method     string
	URL        string
	StatusCode int
	Rate       Rate
	Message    string
}

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("%v %v: %d %v %v",
		e.Method, e.URL, e.StatusCode, e.Message, formatRateReset(time.Until(e.Rate.Reset)))
}

// AbuseRateLimitError means a secondary rate limit was hit; RetryAfter, if
// set, is how long to wait.
type AbuseRateLimitError struct {
	Method     string
	URL        string
	StatusCode int
	Message    string
	RetryAfter *time.Duration
}

func (e *AbuseRateLimitError) Error() string {
	retryInfo := ""
	if e.RetryAfter != nil && *e.RetryAfter > 0 {
		retryInfo = fmt.Sprintf(" [retry after %v]", e.RetryAfter.Round(time.Second))
	}

	return fmt.Sprintf("%v %v: %d %v%v", e.Method, e.URL, e.StatusCode, e.Message, retryInfo)
}

func formatRateReset(d time.Duration) string {
	isNegative := d < 0
	if isNegative {
		d *= -1
	}

	secondsTotal := int(0.5 + d.Seconds())
	minutes := secondsTotal / 60
	seconds := secondsTotal - minutes*60

	timeString := fmt.Sprintf("%vs", seconds)
	if minutes > 0 {
		timeString = fmt.Sprintf("%vm%02ds", minutes, seconds)
	}

	if isNegative {
		return fmt.Sprintf("[rate limit was reset %v ago]", timeString)
	}

	return fmt.Sprintf("[rate reset in %v]", timeString)
}
