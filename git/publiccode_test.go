package git

import (
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/developer-overheid-nl/don-crawler/common"
	"github.com/developer-overheid-nl/don-crawler/internal/config/configtest"
)

func TestPickPubliccodeName(t *testing.T) {
	tests := []struct {
		name  string
		files []string
		want  string
	}{
		{"yml", []string{"README.md", "publiccode.yml"}, "publiccode.yml"},
		{"yaml", []string{"publiccode.yaml", "main.go"}, "publiccode.yaml"},
		{"both prefers yml", []string{"publiccode.yaml", "publiccode.yml"}, "publiccode.yml"},
		{"none", []string{"README.md", "docs"}, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := pickPubliccodeName(tt.files)
			if tt.want == "" {
				if !errors.Is(err, ErrPubliccodeNotFound) {
					t.Fatalf("pickPubliccodeName() error = %v, want ErrPubliccodeNotFound", err)
				}

				return
			}

			if err != nil || got != tt.want {
				t.Fatalf("pickPubliccodeName() = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

// createCloneWithFiles makes a bare clone at the path CloneRepository uses, with
// the given files committed in the root, and returns the repository.
func createCloneWithFiles(t *testing.T, files ...string) common.Repository {
	t.Helper()

	dataDir := t.TempDir()
	configtest.SetDataDir(t, dataDir)

	work := t.TempDir()
	run(t, work, "init", "-q", "-b", "main")

	for _, f := range append([]string{"README.md"}, files...) {
		if err := os.WriteFile(filepath.Join(work, f), []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	run(t, work, "add", ".")
	run(t, work, "-c", "user.name=test", "-c", "user.email=test@example.org", "commit", "-q", "-m", "init")

	repository := common.Repository{Name: "org/repo", URL: url.URL{Scheme: "https", Host: "gitlab.example.org"}}
	clone := filepath.Join(dataDir, "repos", "gitlab.example.org", "org", "repo", "gitClone")
	run(t, "", "clone", "-q", "--bare", work, clone)

	return repository
}

func run(t *testing.T, dir string, args ...string) {
	t.Helper()

	cmd := exec.Command("git", args...)
	cmd.Dir = dir

	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %s: %v", args, out, err)
	}
}

func TestFindPubliccodeFileReadsClone(t *testing.T) {
	tests := []struct {
		name  string
		files []string
		want  string
	}{
		{"yml", []string{"publiccode.yml"}, "publiccode.yml"},
		{"yaml", []string{"publiccode.yaml"}, "publiccode.yaml"},
		{"none", nil, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repository := createCloneWithFiles(t, tt.files...)

			got, err := FindPubliccodeFile(repository)
			if tt.want == "" {
				if !errors.Is(err, ErrPubliccodeNotFound) {
					t.Fatalf("FindPubliccodeFile() error = %v, want ErrPubliccodeNotFound", err)
				}

				return
			}

			if err != nil || got != tt.want {
				t.Fatalf("FindPubliccodeFile() = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestFindPubliccodeFileWithoutCloneFails(t *testing.T) {
	configtest.SetDataDir(t, t.TempDir())

	_, err := FindPubliccodeFile(common.Repository{Name: "org/repo", URL: url.URL{Host: "gitlab.example.org"}})
	if err == nil || errors.Is(err, ErrPubliccodeNotFound) {
		t.Fatalf("FindPubliccodeFile() error = %v, want a missing-clone error", err)
	}
}
