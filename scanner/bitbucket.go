package scanner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"github.com/developer-overheid-nl/don-crawler/common"
	"github.com/developer-overheid-nl/don-crawler/internal/forge/bitbucket"
	applog "github.com/developer-overheid-nl/don-crawler/internal/logging"
)

type BitBucketScanner struct {
	client *bitbucket.Client
}

// NewBitBucketScanner returns an unauthenticated scanner for the Bitbucket
// API in BITBUCKET_API_BASE_URL (Bitbucket Cloud by default).
func NewBitBucketScanner() Scanner {
	client, err := bitbucket.NewClientFromEnv()
	if err != nil {
		applog.Event("bitbucket_scanner", "create_client").WithError(err).Error("Bitbucket client could not be created")
	}

	return BitBucketScanner{client: client}
}

func bitbucketTime(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}

	return *t
}

const defaultBitbucketAPIBaseURL = "https://api.bitbucket.org/2.0"

// RegisterBitbucketAPI register the crawler function for Bitbucket API.
func (scanner BitBucketScanner) ScanGroupOfRepos(
	url url.URL, publisher common.Publisher, repositories chan common.Repository,
) error {
	applog.Event("bitbucket_scanner", "scan_group").WithField("source", url.String()).Debug("Bitbucket group scan started")

	splitted := strings.Split(strings.Trim(url.Path, "/"), "/")

	if len(splitted) != 1 {
		return fmt.Errorf("bitbucket URL %s doesn't look like a group of repos", url.String())
	}

	owner := splitted[0]

	repos, err := scanner.client.ListRepositories(context.Background(), owner)
	if err != nil {
		return fmt.Errorf("can't list repositories in %s: %w", url.String(), err)
	}

	for _, r := range repos {
		if r.IsPrivate {
			applog.Event("bitbucket_scanner", "skip_repository").WithFields(map[string]any{
				applog.FieldRepository: r.FullName,
				applog.FieldReason:     "private",
			}).Debug("Bitbucket repository skipped")

			continue
		}

		fileName, err := scanner.bitbucketPubliccodeFileName(owner, r.Slug, r.MainBranch)
		if err != nil {
			applog.Event("bitbucket_scanner", "fetch_publiccode").WithFields(map[string]any{
				applog.FieldRepository: r.FullName,
				applog.FieldError:      err,
			}).Debug("publiccode.yml not found")

			continue
		}

		u, err := url.Parse(fmt.Sprintf("https://bitbucket.org/%s/%s.git", owner, r.Slug))
		if err != nil {
			return fmt.Errorf("failed to get canonical repo URL for %s: %w", url.String(), err)
		}

		repositories <- common.Repository{
			Name:         r.FullName,
			Title:        r.Name,
			Description:  r.Description,
			FileRawURL:   fmt.Sprintf("https://bitbucket.org/%s/%s/raw/%s/%s", owner, r.Slug, r.MainBranch, fileName),
			URL:          *u,
			CanonicalURL: *u,
			IsFork:       bitbucketRepositoryIsFork(&r),
			IsArchived:   scanner.bitbucketRepositoryIsArchived(owner, r.Slug),
			GitBranch:    r.MainBranch,
			CreatedAt:    bitbucketTime(r.CreatedOn),
			UpdatedAt:    bitbucketTime(r.UpdatedOn),
			Publisher:    publisher,
		}
	}

	return nil
}

// RegisterSingleBitbucketAPI register the crawler function for single Bitbucket repository.
func (scanner BitBucketScanner) ScanRepo(
	url url.URL, publisher common.Publisher, repositories chan common.Repository,
) error {
	applog.Event("bitbucket_scanner", "scan_repository").
		WithField(applog.FieldRepository, url.String()).
		Debug("Bitbucket repository scan started")

	splitted := strings.Split(strings.Trim(url.Path, "/"), "/")
	if len(splitted) != 2 {
		return fmt.Errorf("bitbucket URL %s doesn't look like a repo", url.String())
	}

	owner := splitted[0]
	slug := splitted[1]

	repo, err := scanner.client.GetRepository(context.Background(), owner, slug)
	if err != nil {
		return err
	}

	fileName, err := scanner.bitbucketPubliccodeFileName(owner, slug, "HEAD")
	if err != nil {
		return fmt.Errorf("[%s]: no publiccode.yml: %w", url.String(), err)
	}

	canonicalURL, err := url.Parse(fmt.Sprintf("https://bitbucket.org/%s/%s.git", owner, repo.Slug))
	if err != nil {
		return fmt.Errorf("failed to get canonical repo URL for %s: %w", url.String(), err)
	}

	repositories <- common.Repository{
		Name:         repo.FullName,
		Title:        repo.Name,
		Description:  repo.Description,
		FileRawURL:   fmt.Sprintf("https://bitbucket.org/%s/%s/raw/%s/%s", owner, slug, repo.MainBranch, fileName),
		URL:          url,
		CanonicalURL: *canonicalURL,
		IsFork:       bitbucketRepositoryIsFork(repo),
		IsArchived:   scanner.bitbucketRepositoryIsArchived(owner, repo.Slug),
		GitBranch:    repo.MainBranch,
		CreatedAt:    bitbucketTime(repo.CreatedOn),
		UpdatedAt:    bitbucketTime(repo.UpdatedOn),
		Publisher:    publisher,
	}

	return nil
}

// LastCommitTimeFromAPI returns the last commit time for a Bitbucket repository.
func (scanner BitBucketScanner) LastCommitTimeFromAPI(_ url.URL) (time.Time, error) {
	// implement Bitbucket last commit lookup when we have Bitbucket repos.
	return time.Time{}, errors.New("bitbucket last commit lookup not implemented")
}

func bitbucketRepositoryIsFork(repo *bitbucket.Repository) bool {
	return repo != nil && repo.Parent != nil
}

func (scanner BitBucketScanner) bitbucketRepositoryIsArchived(owner, slug string) bool {
	archived, err := bitbucketRepositoryArchiveStatus(context.Background(), scanner.client.HTTPClient(), owner, slug)
	if err != nil {
		applog.Event("bitbucket_scanner", "fetch_archived_status").WithFields(map[string]any{
			applog.FieldRepository: owner + "/" + slug,
			applog.FieldError:      err,
		}).Warn("Bitbucket archived status could not be determined")

		return false
	}

	return archived
}

func bitbucketRepositoryArchiveStatus(ctx context.Context, client *http.Client, owner, slug string) (bool, error) {
	endpoint, err := bitbucketRepositoryAPIURL(owner, slug)
	if err != nil {
		return false, err
	}

	if client == nil {
		client = http.DefaultClient
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return false, err
	}

	res, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer res.Body.Close()

	if res.StatusCode < http.StatusOK || res.StatusCode >= http.StatusMultipleChoices {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 1024))

		return false, fmt.Errorf("bitbucket API replied with HTTP %s: %s", res.Status, strings.TrimSpace(string(body)))
	}

	var payload map[string]any
	if err := json.NewDecoder(res.Body).Decode(&payload); err != nil {
		return false, err
	}

	return bitbucketArchivedFromPayload(payload), nil
}

func bitbucketRepositoryAPIURL(owner, slug string) (string, error) {
	baseRaw := strings.TrimSpace(os.Getenv("BITBUCKET_API_BASE_URL"))
	if baseRaw == "" {
		baseRaw = defaultBitbucketAPIBaseURL
	}

	baseURL, err := url.Parse(baseRaw)
	if err != nil {
		return "", err
	}

	baseURL.Path = path.Join(baseURL.Path, "repositories", owner, slug)

	return baseURL.String(), nil
}

func bitbucketArchivedFromPayload(payload map[string]any) bool {
	for _, key := range []string{"archived", "is_archived", "isArchived"} {
		if archived, ok := payload[key].(bool); ok {
			return archived
		}
	}

	return false
}

// bitbucketPubliccodeFileName returns the first name in [common.PubliccodeFileNames]
// that exists at ref, or the error of the last lookup if none does.
func (scanner BitBucketScanner) bitbucketPubliccodeFileName(owner, slug, ref string) (string, error) {
	var lastErr error

	for _, name := range common.PubliccodeFileNames {
		res, err := scanner.client.GetFileContent(context.Background(), owner, slug, ref, name)
		if err == nil && res != nil {
			return name, nil
		}

		lastErr = err
	}

	if lastErr == nil {
		lastErr = ErrPubliccodeNotFound
	}

	return "", lastErr
}
