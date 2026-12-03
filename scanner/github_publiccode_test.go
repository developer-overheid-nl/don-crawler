package scanner

import (
	"testing"

	"github.com/google/go-github/v90/github"
)

func TestGithubPubliccodeEntry(t *testing.T) {
	entry := func(name string) *github.RepositoryContent { return &github.RepositoryContent{Name: github.Ptr(name)} }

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
			got := githubPubliccodeEntry(tt.entries)
			if got.GetName() != tt.want {
				t.Fatalf("githubPubliccodeEntry() = %q, want %q", got.GetName(), tt.want)
			}
		})
	}
}
