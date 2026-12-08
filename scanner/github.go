package scanner

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/developer-overheid-nl/don-crawler/common"
	githubapp "github.com/developer-overheid-nl/don-crawler/internal/githubapp"
	applog "github.com/developer-overheid-nl/don-crawler/internal/logging"
	"github.com/google/go-github/v90/github"
	"golang.org/x/oauth2"
)

type GitHubScanner struct {
	client *github.Client
	ctx    context.Context
}

const githubProvider = "github"

var githubCommitRateLimit = struct {
	mu    sync.Mutex
	reset time.Time
}{}

// NewGitHubScanner returns a new GitHubScanner using a GitHub App installation token (GIT_OAUTH_* env vars).
func NewGitHubScanner() Scanner {
	ctx := context.Background()

	var httpClient *http.Client

	provider, err := githubapp.DefaultProvider()
	if err != nil {
		applog.Event("github_scanner", "configure_auth").
			WithError(err).
			Fatal("GitHub App authentication could not be configured")
	}

	if provider == nil {
		applog.Event("github_scanner", "configure_auth").Fatal("GitHub App environment is not configured")
	}

	applog.Event("github_scanner", "configure_auth").
		WithField("auth_type", "github_app_installation_token").
		Info("GitHub API authentication configured")

	httpClient = oauth2.NewClient(ctx, provider.TokenSource(ctx))

	client, err := github.NewClient(github.WithHTTPClient(httpClient))
	if err != nil {
		applog.Event("github_scanner", "create_client").WithError(err).Fatal("GitHub client could not be created")
	}

	return GitHubScanner{client: client, ctx: ctx}
}

// ScanGroupOfRepos scans a GitHub organization represented by url, associated to
// publisher and sends any repository containing a publiccode.yml to the repositories
// channel as a [common.Repository].
// It returns any error encountered if any, otherwise nil.
func (scanner GitHubScanner) ScanGroupOfRepos(
	url url.URL, publisher common.Publisher, repositories chan common.Repository,
) error {
	applog.Event("github_scanner", "scan_group").WithField("source", url.String()).Debug("GitHub group scan started")

	opt := &github.RepositoryListByOrgOptions{}

	splitted := strings.Split(strings.Trim(url.Path, "/"), "/")
	if len(splitted) != 1 {
		return fmt.Errorf("doesn't look like a GitHub org %s", url.String())
	}

	orgName := splitted[0]

	for {
	Retry:
		repos, resp, err := scanner.client.Repositories.ListByOrg(scanner.ctx, orgName, opt)

		var rateLimitError *github.RateLimitError
		if errors.As(err, &rateLimitError) {
			applog.Event("github_scanner", "wait_for_rate_limit").WithFields(map[string]any{
				"source":              url.String(),
				applog.FieldResetTime: resp.Rate.Reset.Time,
			}).Info("GitHub API rate limited; waiting before retry")
			time.Sleep(time.Until(resp.Rate.Reset.Time))

			goto Retry
		}

		var abuseRateLimitError *github.AbuseRateLimitError
		if errors.As(err, &abuseRateLimitError) {
			secondaryRateLimit(abuseRateLimitError)

			goto Retry
		}

		if err != nil {
			// Try to list repos by user, for backwards compatibility.
			applog.Event("github_scanner", "list_organisation_repositories").WithFields(map[string]any{
				"source":          url.String(),
				applog.FieldError: err,
			}).Debug("GitHub organisation repositories could not be listed; trying user repositories")

			repos, resp, err = scanner.client.Repositories.ListByUser(scanner.ctx, orgName, nil)
			if err != nil {
				return fmt.Errorf("can't list repositories in %s (not an GitHub organization?): %w", url.String(), err)
			}

			applog.Event("github_scanner", "list_user_repositories").
				WithField("source", url.String()).
				Warn("GitHub source is not an organisation; listing repos as GitHub user")
		}

		// Add repositories to the channel that will perform the check on everyone.
		for _, r := range repos {
			if isDotGitHubRepoName(r.GetName()) {
				repoRef := r.GetHTMLURL()
				if repoRef == "" {
					repoRef = r.GetFullName()
				}

				if repoRef == "" {
					repoRef = ".github"
				}

				applog.Event("github_scanner", "skip_repository").WithFields(map[string]any{
					applog.FieldRepository: repoRef,
					applog.FieldReason:     "github_metadata_repository",
				}).Debug("GitHub repository skipped")

				continue
			}

			repoURL, err := url.Parse(*r.HTMLURL)
			if err != nil {
				applog.Event("github_scanner", "parse_repository_url").WithFields(map[string]any{
					applog.FieldRepository: *r.URL,
					applog.FieldError:      err,
				}).Error("GitHub repository URL could not be parsed")

				continue
			}

			if err = scanner.ScanRepo(*repoURL, publisher, repositories); err != nil {
				if errors.Is(err, ErrPubliccodeNotFound) || errors.Is(err, ErrRepositorySkipped) {
					applog.Event("github_scanner", "scan_repository").WithFields(map[string]any{
						applog.FieldRepository: repoURL.String(),
						applog.FieldError:      err,
					}).Debug("GitHub repository scan skipped")
				} else {
					applog.Event("github_scanner", "scan_repository").WithFields(map[string]any{
						applog.FieldRepository: repoURL.String(),
						applog.FieldError:      err,
					}).Error("GitHub repository scan failed")
				}

				continue
			}
		}

		if resp.NextPage == 0 {
			break
		}

		opt.Page = resp.NextPage
	}

	return nil
}

// ScanRepo scans a GitHub repository represented by url, associated to
// publisher and, if it contains a publiccode.yml, sends it as a [common.Repository]
// repositories channel.
// It returns any error encountered if any, otherwise nil.
func (scanner GitHubScanner) ScanRepo(
	url url.URL, publisher common.Publisher, repositories chan common.Repository,
) error {
	applog.Event("github_scanner", "scan_repository").
		WithField(applog.FieldRepository, url.String()).
		Debug("GitHub repository scan started")

	splitted := strings.Split(strings.Trim(url.Path, "/"), "/")
	if len(splitted) != 2 {
		return fmt.Errorf("doesn't look like a GitHub repo %s", url.String())
	}

	orgName, repoName := splitted[0], splitted[1]
	if isDotGitHubRepoName(repoName) {
		applog.Event("github_scanner", "skip_repository").WithFields(map[string]any{
			applog.FieldRepository: url.String(),
			applog.FieldReason:     "github_metadata_repository",
		}).Debug("GitHub repository skipped")

		return nil
	}

Retry:
	repo, resp, err := scanner.client.Repositories.Get(scanner.ctx, orgName, repoName)

	var rateLimitError *github.RateLimitError
	if errors.As(err, &rateLimitError) {
		applog.Event("github_scanner", "wait_for_rate_limit").WithFields(map[string]any{
			applog.FieldRepository: url.String(),
			applog.FieldResetTime:  resp.Rate.Reset.Time,
		}).Info("GitHub API rate limited; waiting before retry")
		time.Sleep(time.Until(resp.Rate.Reset.Time))

		goto Retry
	}

	var abuseRateLimitError *github.AbuseRateLimitError
	if errors.As(err, &abuseRateLimitError) {
		secondaryRateLimit(abuseRateLimitError)

		goto Retry
	}

	if err != nil {
		return fmt.Errorf("can't get repo %s: %w", url.String(), err)
	}

	if repo.GetPrivate() {
		return fmt.Errorf("%w: private repo %s", ErrRepositorySkipped, repo.GetFullName())
	}

	// List the root once instead of requesting each accepted file name.
	_, rootEntries, resp, err := scanner.client.Repositories.GetContents(scanner.ctx, orgName, repoName, "", nil)
	if errors.As(err, &rateLimitError) {
		applog.Event("github_scanner", "wait_for_rate_limit").WithFields(map[string]any{
			applog.FieldRepository: url.String(),
			applog.FieldResetTime:  resp.Rate.Reset.Time,
		}).Info("GitHub API rate limited; waiting before retry")
		time.Sleep(time.Until(resp.Rate.Reset.Time))

		goto Retry
	}

	if errors.As(err, &abuseRateLimitError) {
		secondaryRateLimit(abuseRateLimitError)

		goto Retry
	}

	var fileRawURL string

	if err != nil {
		// An empty repository has no root contents.
		if resp == nil || resp.StatusCode != http.StatusNotFound {
			return fmt.Errorf("[%s]: failed to list repository root: %w", *repo.FullName, err)
		}
	} else if file := githubPubliccodeEntry(rootEntries); file != nil {
		if file.DownloadURL == nil {
			applog.Event("github_scanner", "fetch_publiccode").WithFields(map[string]any{
				applog.FieldRepository: *repo.FullName,
				applog.FieldReason:     "not_regular_file",
			}).Warnf("%s could not be downloaded", file.GetName())
		} else {
			fileRawURL = *file.DownloadURL
		}
	}

	canonicalURL, err := url.Parse(*repo.CloneURL)
	if err != nil {
		return fmt.Errorf("failed to get canonical repo URL for %s: %w", url.String(), err)
	}

	repositories <- common.Repository{
		Name:         *repo.FullName,
		Title:        repo.GetName(),
		Description:  repo.GetDescription(),
		FileRawURL:   fileRawURL,
		URL:          url,
		CanonicalURL: *canonicalURL,
		IsFork:       githubRepositoryIsFork(repo),
		IsArchived:   repo.GetArchived(),
		GitBranch:    *repo.DefaultBranch,
		CreatedAt:    repo.GetCreatedAt().Time,
		UpdatedAt:    repo.GetUpdatedAt().Time,
		Publisher:    publisher,
		Headers:      make(map[string]string),
	}

	return nil
}

// LastCommitTimeFromAPI returns the last commit time for a GitHub repository.
func (scanner GitHubScanner) LastCommitTimeFromAPI(repoURL url.URL) (time.Time, error) {
	return lastCommitTimeWithRetry(githubProvider, func() (time.Time, error) {
		return scanner.lastCommitTimeFromAPI(repoURL)
	})
}

func (scanner GitHubScanner) lastCommitTimeFromAPI(repoURL url.URL) (time.Time, error) {
	owner, repo, err := splitRepoOwnerAndName(repoURL)
	if err != nil {
		return time.Time{}, err
	}

	if reset := githubCommitRateLimitReset(); !reset.IsZero() {
		return time.Time{}, RateLimitError{Provider: githubProvider, Reset: reset}
	}

	opts := &github.CommitsListOptions{
		ListOptions: github.ListOptions{PerPage: 1},
	}

	commits, _, err := scanner.client.Repositories.ListCommits(scanner.ctx, owner, repo, opts)
	if err != nil {
		var rateLimitError *github.RateLimitError
		if errors.As(err, &rateLimitError) {
			reset := rateLimitError.Rate.Reset.Time
			setGitHubCommitRateLimit(reset)

			return time.Time{}, RateLimitError{Provider: githubProvider, Reset: reset}
		}

		var abuseRateLimitError *github.AbuseRateLimitError
		if errors.As(err, &abuseRateLimitError) {
			reset := time.Now().Add(githubAbuseRetryAfter(abuseRateLimitError))
			setGitHubCommitRateLimit(reset)

			return time.Time{}, RateLimitError{Provider: githubProvider, Reset: reset}
		}

		return time.Time{}, err
	}

	if len(commits) == 0 || commits[0].Commit == nil {
		return time.Time{}, errors.New("no commits found")
	}

	commit := commits[0].Commit
	if commit.Committer != nil && commit.Committer.Date != nil {
		return commit.Committer.Date.Time, nil
	}

	if commit.Author != nil && commit.Author.Date != nil {
		return commit.Author.Date.Time, nil
	}

	return time.Time{}, errors.New("commit date missing")
}

func secondaryRateLimit(err *github.AbuseRateLimitError) {
	var duration time.Duration
	if err.RetryAfter != nil {
		duration = *err.RetryAfter
	} else {
		duration = time.Duration(rand.Intn(100)) * time.Second //nolint:gosec
	}

	applog.Event("github_scanner", "wait_for_secondary_rate_limit").
		WithField("wait_ms", duration.Milliseconds()).
		Info("GitHub secondary rate limit reached; waiting before retry")
	time.Sleep(duration)
}

func githubCommitRateLimitReset() time.Time {
	githubCommitRateLimit.mu.Lock()
	defer githubCommitRateLimit.mu.Unlock()

	if githubCommitRateLimit.reset.IsZero() {
		return time.Time{}
	}

	if !time.Now().Before(githubCommitRateLimit.reset) {
		githubCommitRateLimit.reset = time.Time{}

		return time.Time{}
	}

	return githubCommitRateLimit.reset
}

func setGitHubCommitRateLimit(reset time.Time) {
	if reset.IsZero() {
		return
	}

	githubCommitRateLimit.mu.Lock()
	defer githubCommitRateLimit.mu.Unlock()

	if reset.After(githubCommitRateLimit.reset) {
		githubCommitRateLimit.reset = reset
	}
}

func githubAbuseRetryAfter(err *github.AbuseRateLimitError) time.Duration {
	if err == nil || err.RetryAfter == nil {
		return 30 * time.Second
	}

	return *err.RetryAfter
}

func isDotGitHubRepoName(repoName string) bool {
	repoNameNormalized := strings.TrimSuffix(repoName, ".git")

	return strings.EqualFold(repoNameNormalized, ".github")
}

func githubRepositoryIsFork(repo *github.Repository) bool {
	return repo != nil && repo.GetFork()
}

// githubPubliccodeEntry returns the publiccode file among the root entries of a
// repository, preferring the names in [common.PubliccodeFileNames] in order.
func githubPubliccodeEntry(entries []*github.RepositoryContent) *github.RepositoryContent {
	for _, name := range common.PubliccodeFileNames {
		for _, entry := range entries {
			if entry.GetName() == name {
				return entry
			}
		}
	}

	return nil
}
