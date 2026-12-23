package git

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/developer-overheid-nl/don-crawler/common"
	"github.com/developer-overheid-nl/don-crawler/internal/config"
)

// ErrPubliccodeNotFound is returned when the root of a clone has no publiccode file.
var ErrPubliccodeNotFound = errors.New("publiccode file not found in clone")

// FindPubliccodeFile returns the name of the publiccode file in the root of the
// local clone of repository, in the order of common.PubliccodeFileNames. It does
// not contact the code host, so it is not subject to its HTTP rate limits.
func FindPubliccodeFile(repository common.Repository) (string, error) {
	if repository.Name == "" {
		return "", errors.New("cannot look for publiccode without repository name")
	}

	vendor, repo := common.SplitFullName(repository.Name)
	path := filepath.Join(config.Get().DataDir, "repos", repository.URL.Host, vendor, repo, "gitClone")

	if _, err := os.Stat(path); err != nil {
		return "", err
	}

	out, err := exec.Command("git", "-C", path, "ls-tree", "--name-only", "HEAD").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("cannot list repository files: %s: %w", out, err)
	}

	return pickPubliccodeName(strings.Split(string(out), "\n"))
}

func pickPubliccodeName(names []string) (string, error) {
	present := make(map[string]bool, len(names))
	for _, name := range names {
		present[strings.TrimSpace(name)] = true
	}

	for _, name := range common.PubliccodeFileNames {
		if present[name] {
			return name, nil
		}
	}

	return "", ErrPubliccodeNotFound
}
