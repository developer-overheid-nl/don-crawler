package scanner

import (
	"testing"

	"github.com/developer-overheid-nl/don-crawler/internal/forge/github"
)

func TestGithubPubliccodeEntry(t *testing.T) {
	entry := func(name string) *github.RepositoryContent { return &github.RepositoryContent{Name: name} }

	tests := []struct {
		name    string
		entries []*github.RepositoryContent
		want    string
	}{
		{"yml", []*github.RepositoryContent{entry("README.md"), entry("publiccode.yml")}, "publiccode.yml"},
		{"yaml", []*github.RepositoryContent{entry("publiccode.yaml"), entry("LICENSE")}, "publiccode.yaml"},
		{"both prefers yml", []*github.RepositoryContent{entry("publiccode.yaml"), entry("publiccode.yml")}, "publiccode.yml"},
		{"none", []*github.RepositoryContent{entry("README.md"), entry("Publiccode.YML")}, ""},
		{"empty", nil, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ""
			if entry := githubPubliccodeEntry(tt.entries); entry != nil {
				got = entry.Name
			}

			if got != tt.want {
				t.Fatalf("githubPubliccodeEntry() = %q, want %q", got, tt.want)
			}
		})
	}
}
