package scanner

import "testing"

func TestGenerateGitlabRawURLUsesRepositoryFilesAPI(t *testing.T) {
	tests := []struct {
		name, webURL, branch, want string
	}{
		{"gitlab.com", "https://gitlab.com/koop/ld/lido/lido", "main", "https://gitlab.com/api/v4/projects/42/repository/files/publiccode.yml/raw?ref=main"},
		{"self-hosted", "https://gitlab.example.org/group/sub/project", "master", "https://gitlab.example.org/api/v4/projects/42/repository/files/publiccode.yml/raw?ref=master"},
		{"branch with slash", "https://gitlab.com/group/project", "release/1.0", "https://gitlab.com/api/v4/projects/42/repository/files/publiccode.yml/raw?ref=release%2F1.0"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := generateGitlabRawURL(tt.webURL, 42, tt.branch)
			if err != nil {
				t.Fatalf("generateGitlabRawURL() error = %v", err)
			}
			if got != tt.want {
				t.Fatalf("generateGitlabRawURL() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestGenerateGitlabRawURLRejectsURLWithoutHost(t *testing.T) {
	if _, err := generateGitlabRawURL("group/project", 42, "main"); err == nil {
		t.Fatal("generateGitlabRawURL() error = nil, want error")
	}
}
