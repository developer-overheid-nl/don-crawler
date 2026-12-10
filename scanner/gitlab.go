package scanner

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/developer-overheid-nl/don-crawler/common"
	applog "github.com/developer-overheid-nl/don-crawler/internal/logging"
	gitlab "gitlab.com/gitlab-org/api/client-go"
)

type GitLabScanner struct{}

const (
	defaultGitLabAPIConcurrency = 4
	maxGitLabRateLimitRetries   = 5
	maxGitLabRateLimitWait      = 10 * time.Minute
	gitlabPerPage               = 100
)

var gitLabRateLimitFallbackWait = 15 * time.Second

var (
	gitlabAPILimiterOnce sync.Once
	gitlabAPILimiter     chan struct{}
)

func NewGitLabScanner() Scanner {
	return GitLabScanner{}
}

func gitlabAPISemaphore() chan struct{} {
	gitlabAPILimiterOnce.Do(func() {
		gitlabAPILimiter = make(chan struct{}, defaultGitLabAPIConcurrency)
	})

	return gitlabAPILimiter
}

func gitlabWithAPISlot[T any](call func() (T, *gitlab.Response, error)) (T, *gitlab.Response, error) {
	sem := gitlabAPISemaphore()
	sem <- struct{}{}

	defer func() { <-sem }()

	return call()
}

func gitlabRateLimitWait(reset time.Time) time.Duration {
	wait := time.Until(reset)
	if wait <= 0 {
		return gitLabRateLimitFallbackWait
	}

	return wait
}

func gitlabCallWithRateLimitRetry[T any](
	ctx context.Context,
	operation string,
	call func() (T, *gitlab.Response, error),
) (T, *gitlab.Response, error) {
	var (
		result T
		resp   *gitlab.Response
		err    error
	)

	for attempt := 0; attempt <= maxGitLabRateLimitRetries; attempt++ {
		// Check if context is cancelled
		if ctx.Err() != nil {
			return result, resp, ctx.Err()
		}

		result, resp, err = gitlabWithAPISlot(call)
		if err == nil {
			return result, resp, nil
		}

		reset, ok := gitlabRateLimitReset(resp, err)
		if !ok {
			return result, resp, err
		}

		// If we've exhausted retries, return RateLimitError
		if attempt >= maxGitLabRateLimitRetries {
			return result, resp, RateLimitError{
				Provider: "GitLab",
				Reset:    reset,
			}
		}

		wait := gitlabRateLimitWait(reset)
		if wait > maxGitLabRateLimitWait {
			applog.Event("gitlab_scanner", "wait_for_rate_limit").WithFields(map[string]any{
				"api_operation":       operation,
				applog.FieldWaitMS:    wait.Milliseconds(),
				applog.FieldResetTime: reset,
			}).Warn("GitLab API rate limited for too long; skipping until the next run")

			return result, resp, RateLimitError{
				Provider: "GitLab",
				Reset:    reset,
			}
		}

		applog.Event("gitlab_scanner", "wait_for_rate_limit").WithFields(map[string]any{
			"api_operation":    operation,
			applog.FieldWaitMS: wait.Milliseconds(),
			"attempt":          attempt + 1,
			"max_attempts":     maxGitLabRateLimitRetries,
		}).Info("GitLab API rate limited; waiting before retry")

		// Use context-aware sleep
		select {
		case <-ctx.Done():
			return result, resp, ctx.Err()
		case <-time.After(wait):
			// Continue to next retry
		}
	}

	// Unreachable: loop always returns via one of the conditions above
	panic("gitlabCallWithRateLimitRetry: unexpected state")
}

// RegisterGitlabAPI register the crawler function for Gitlab API.
func (scanner GitLabScanner) ScanGroupOfRepos(
	url url.URL, publisher common.Publisher, repositories chan common.Repository,
) error {
	applog.Event("gitlab_scanner", "scan_group").WithField("source", url.String()).Debug("GitLab group scan started")

	git, err := newGitlabClient(url)
	if err != nil {
		return err
	}

	if isGitlabGroup(url) {
		groupName := strings.Trim(url.Path, "/")

		group, _, err := gitlabCallWithRateLimitRetry(
			context.Background(),
			"GetGroup",
			func() (*gitlab.Group, *gitlab.Response, error) {
				return git.Groups.GetGroup(groupName, &gitlab.GetGroupOptions{})
			},
		)
		if err != nil {
			return fmt.Errorf("can't get GitLab group '%s': %w", groupName, err)
		}

		if err = addGroupProjects(*group, publisher, repositories, git); err != nil {
			return err
		}
	} else {
		opts := &gitlab.ListProjectsOptions{
			ListOptions: gitlab.ListOptions{Page: 1, PerPage: gitlabPerPage},
		}

		for {
			projects, res, err := gitlabCallWithRateLimitRetry(
				context.Background(),
				"ListProjects",
				func() ([]*gitlab.Project, *gitlab.Response, error) {
					return git.Projects.ListProjects(opts)
				},
			)
			if err != nil {
				return err
			}

			for _, prj := range projects {
				if err = addProject(nil, *prj, publisher, repositories); err != nil {
					return err
				}
			}

			if res.NextPage == 0 {
				break
			}

			opts.Page = res.NextPage
		}
	}

	return nil
}

// RegisterSingleGitlabAPI register the crawler function for single Bitbucket API.
func (scanner GitLabScanner) ScanRepo(
	url url.URL, publisher common.Publisher, repositories chan common.Repository,
) error {
	applog.Event("gitlab_scanner", "scan_repository").
		WithField(applog.FieldRepository, url.String()).
		Debug("GitLab repository scan started")

	git, err := newGitlabClient(url)
	if err != nil {
		return err
	}

	projectName := strings.Trim(url.Path, "/")

	prj, _, err := gitlabCallWithRateLimitRetry(
		context.Background(),
		"GetProject",
		func() (*gitlab.Project, *gitlab.Response, error) {
			return git.Projects.GetProject(projectName, &gitlab.GetProjectOptions{})
		},
	)
	if err != nil {
		return err
	}

	return addProject(&url, *prj, publisher, repositories)
}

// LastCommitTimeFromAPI returns the last commit time for a GitLab repository.
func (scanner GitLabScanner) LastCommitTimeFromAPI(repoURL url.URL) (time.Time, error) {
	return lastCommitTimeWithRetry("gitlab", func() (time.Time, error) {
		return lastCommitTimeGitLab(repoURL)
	})
}

func lastCommitTimeGitLab(repoURL url.URL) (time.Time, error) {
	projectPath := strings.TrimSuffix(strings.Trim(repoURL.Path, "/"), ".git")
	if projectPath == "" {
		return time.Time{}, fmt.Errorf("gitlab repo path is empty for %s", repoURL.String())
	}

	client, err := newGitlabClient(repoURL)
	if err != nil {
		return time.Time{}, err
	}

	opts := &gitlab.ListCommitsOptions{
		ListOptions: gitlab.ListOptions{Page: 1, PerPage: 1},
	}

	commits, _, err := gitlabCallWithRateLimitRetry(
		context.Background(),
		"ListCommits",
		func() ([]*gitlab.Commit, *gitlab.Response, error) {
			return client.Commits.ListCommits(projectPath, opts)
		},
	)
	if err != nil {
		return time.Time{}, err
	}

	if len(commits) == 0 {
		return time.Time{}, errors.New("no commits found")
	}

	if commits[0].CommittedDate != nil {
		return *commits[0].CommittedDate, nil
	}

	if commits[0].CreatedAt != nil {
		return *commits[0].CreatedAt, nil
	}

	return time.Time{}, errors.New("commit date missing")
}

// isGitlabGroup returns true if the API URL points to a group.
func isGitlabGroup(u url.URL) bool {
	return (
	// Always assume it's a group if the projects are hosted on gitlab.com,
	// because we only want to support groups (ie. not repos belonging to a user)
	strings.ToLower(u.Hostname()) == "gitlab.com" ||
		// Assume an on-premise GitLab's URL is a group if the path is not the root
		// path (/) or empty
		len(u.Path) > 1)
}

func gitlabTime(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}

	return *t
}

func gitlabUpdatedAt(project gitlab.Project) time.Time {
	if project.LastActivityAt != nil {
		return *project.LastActivityAt
	}

	return gitlabTime(project.UpdatedAt)
}

func newGitlabClient(u url.URL) (*gitlab.Client, error) {
	// Without retries in the library: it waits for a 429 until RateLimit-Reset
	// without logging, up to five times per call, which could stall the crawl
	// for hours. gitlabCallWithRateLimitRetry handles rate limits and logs them.
	if u.Scheme == "" || u.Host == "" {
		return gitlab.NewAuthSourceClient(gitlab.Unauthenticated{}, gitlab.WithoutRetries())
	}

	base := fmt.Sprintf("%s://%s/api/v4", u.Scheme, u.Host)

	return gitlab.NewAuthSourceClient(gitlab.Unauthenticated{}, gitlab.WithBaseURL(base), gitlab.WithoutRetries())
}

func gitlabRateLimitReset(resp *gitlab.Response, err error) (time.Time, bool) {
	if resp != nil && resp.StatusCode == http.StatusTooManyRequests {
		reset, ok := common.RateLimitResetFromHeaders(resp.Header)
		if ok {
			return reset, true
		}

		return time.Time{}, true
	}

	var errResp *gitlab.ErrorResponse
	if errors.As(err, &errResp) && errResp.HasStatusCode(http.StatusTooManyRequests) {
		if errResp.Response != nil {
			reset, ok := common.RateLimitResetFromHeaders(errResp.Response.Header)
			if ok {
				return reset, true
			}
		}

		return time.Time{}, true
	}

	return time.Time{}, false
}

// generateGitlabRawURL returns the URL of publiccode.yml through the repository
// files API of the GitLab instance of webURL. Unauthenticated, that API has its
// own rate limit (throttle_unauthenticated_api), separate from the web limit of
// the /raw/ URL of the project.
func generateGitlabRawURL(webURL string, projectID int64, defaultBranch string) (string, error) {
	u, err := url.Parse(webURL)
	if err != nil {
		return "", err
	}

	if u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("invalid GitLab project URL %q", webURL)
	}

	apiURL := url.URL{
		Scheme:   u.Scheme,
		Host:     u.Host,
		Path:     fmt.Sprintf("/api/v4/projects/%d/repository/files/publiccode.yml/raw", projectID),
		RawQuery: url.Values{"ref": []string{defaultBranch}}.Encode(),
	}

	return apiURL.String(), nil
}

// addGroupProjects sends all the projects in a GitLab group, including all subgroups, to
// the repositories channel.
func addGroupProjects(
	group gitlab.Group, publisher common.Publisher, repositories chan common.Repository, client *gitlab.Client,
) error {
	// include_subgroups already returns the projects of all subgroups, at any
	// depth, so there is no need to walk the subgroups as well. Doing so sent
	// a project once for every group above it and cost an API call per
	// subgroup.
	includeSubgroups := true
	opts := &gitlab.ListGroupProjectsOptions{
		ListOptions:      gitlab.ListOptions{Page: 1, PerPage: gitlabPerPage},
		IncludeSubGroups: &includeSubgroups,
	}

	for {
		projects, res, err := gitlabCallWithRateLimitRetry(
			context.Background(),
			"ListGroupProjects",
			func() ([]*gitlab.Project, *gitlab.Response, error) {
				return client.Groups.ListGroupProjects(group.ID, opts)
			},
		)
		if err != nil {
			return err
		}

		for _, prj := range projects {
			err = addProject(nil, *prj, publisher, repositories)
			if err != nil {
				return err
			}
		}

		if res.NextPage == 0 {
			break
		}

		opts.Page = res.NextPage
	}

	return nil
}

// addGroupProjects sends the GitLab project the repositories channel.
func addProject(
	originalURL *url.URL, project gitlab.Project, publisher common.Publisher, repositories chan common.Repository,
) error {
	// Join file raw URL string.
	rawURL, err := generateGitlabRawURL(project.WebURL, project.ID, project.DefaultBranch)
	if err != nil {
		return err
	}

	if project.DefaultBranch != "" {
		canonicalURL, err := url.Parse(project.HTTPURLToRepo)
		if err != nil {
			return fmt.Errorf("failed to get canonical repo URL for %s: %w", project.WebURL, err)
		}

		if originalURL == nil {
			originalURL = canonicalURL
		}

		repositories <- common.Repository{
			Name:         project.PathWithNamespace,
			Title:        project.Name,
			Description:  project.Description,
			FileRawURL:   rawURL,
			URL:          *originalURL,
			CanonicalURL: *canonicalURL,
			IsFork:       gitlabProjectIsFork(&project),
			IsArchived:   project.Archived,
			GitBranch:    project.DefaultBranch,
			CreatedAt:    gitlabTime(project.CreatedAt),
			UpdatedAt:    gitlabUpdatedAt(project),
			Publisher:    publisher,
		}
	}

	return nil
}

func gitlabProjectIsFork(project *gitlab.Project) bool {
	return project != nil && project.ForkedFromProject != nil
}
