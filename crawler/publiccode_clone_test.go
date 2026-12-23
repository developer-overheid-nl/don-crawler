package crawler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/developer-overheid-nl/don-crawler/common"
	"github.com/developer-overheid-nl/don-crawler/internal/config/configtest"
)

const filesAPIPath = "/api/v4/projects/42/repository/files/publiccode.yml/raw?ref=main"

func TestResolvePubliccodeFileUsesCloneWithoutHTTP(t *testing.T) {
	tests := []struct {
		name  string
		files []string
		want  string
	}{
		{"yml in clone", []string{"publiccode.yml"}, "/api/v4/projects/42/repository/files/publiccode.yml/raw?ref=main"},
		{"yaml in clone", []string{"publiccode.yaml"}, "/api/v4/projects/42/repository/files/publiccode.yaml/raw?ref=main"},
		{"none in clone", nil, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				w.WriteHeader(http.StatusTooManyRequests)
			}))
			defer server.Close()

			repository := createCloneWithFiles(t, tt.files...)
			repository.FileRawURL = server.URL + filesAPIPath

			(&Crawler{}).resolvePubliccodeFile(context.Background(), &repository)

			want := ""
			if tt.want != "" {
				want = server.URL + tt.want
			}

			if repository.FileRawURL != want {
				t.Fatalf("FileRawURL = %q, want %q", repository.FileRawURL, want)
			}

			if n := requests.Load(); n != 0 {
				t.Fatalf("HTTP requests = %d, want 0", n)
			}
		})
	}
}

func TestResolvePubliccodeFileFallsBackToHTTPWithoutClone(t *testing.T) {
	var requests atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
	}))
	defer server.Close()

	configtest.SetDataDir(t, t.TempDir())

	repository := common.Repository{
		Name:       "org/repo",
		URL:        url.URL{Scheme: "https", Host: "gitlab.example.org"},
		FileRawURL: server.URL + filesAPIPath,
	}

	(&Crawler{}).resolvePubliccodeFile(context.Background(), &repository)

	if repository.FileRawURL != server.URL+filesAPIPath {
		t.Fatalf("FileRawURL = %q, want the HTTP-checked URL", repository.FileRawURL)
	}

	if n := requests.Load(); n != 1 {
		t.Fatalf("HTTP requests = %d, want 1", n)
	}
}

func TestResolvePubliccodeFileKeepsEmptyURL(t *testing.T) {
	repository := createCloneWithFiles(t, "publiccode.yml")

	(&Crawler{}).resolvePubliccodeFile(context.Background(), &repository)

	if repository.FileRawURL != "" {
		t.Fatalf("FileRawURL = %q, want empty", repository.FileRawURL)
	}
}

// createCloneWithFiles makes a bare clone at the path git.CloneRepository uses,
// with the given files committed in the root, and returns the repository.
func createCloneWithFiles(t *testing.T, files ...string) common.Repository {
	t.Helper()

	dataDir := t.TempDir()
	configtest.SetDataDir(t, dataDir)

	work := t.TempDir()
	gitRun(t, work, "init", "-q", "-b", "main")

	for _, f := range append([]string{"README.md"}, files...) {
		if err := os.WriteFile(filepath.Join(work, f), []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	gitRun(t, work, "add", ".")
	gitRun(t, work, "-c", "user.name=test", "-c", "user.email=test@example.org", "commit", "-q", "-m", "init")

	clone := filepath.Join(dataDir, "repos", "gitlab.example.org", "org", "repo", "gitClone")
	gitRun(t, "", "clone", "-q", "--bare", work, clone)

	return common.Repository{Name: "org/repo", URL: url.URL{Scheme: "https", Host: "gitlab.example.org"}}
}

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()

	cmd := exec.Command("git", args...)
	cmd.Dir = dir

	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %s: %v", args, out, err)
	}
}
