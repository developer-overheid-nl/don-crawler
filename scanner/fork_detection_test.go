package scanner

import (
	"testing"

	"github.com/developer-overheid-nl/don-crawler/internal/forge/bitbucket"
	"github.com/developer-overheid-nl/don-crawler/internal/forge/github"
	"github.com/developer-overheid-nl/don-crawler/internal/forge/gitlab"
	"github.com/stretchr/testify/assert"
)

func TestGitHubRepositoryIsFork(t *testing.T) {
	assert.True(t, githubRepositoryIsFork(&github.Repository{Fork: true}))
	assert.False(t, githubRepositoryIsFork(&github.Repository{Fork: false}))
	assert.False(t, githubRepositoryIsFork(nil))
}

func TestGitLabProjectIsFork(t *testing.T) {
	assert.True(t, gitlabProjectIsFork(&gitlab.Project{
		ForkedFromProject: &gitlab.ForkParent{ID: 1},
	}))
	assert.False(t, gitlabProjectIsFork(&gitlab.Project{}))
	assert.False(t, gitlabProjectIsFork(nil))
}

func TestBitbucketRepositoryIsFork(t *testing.T) {
	assert.True(t, bitbucketRepositoryIsFork(&bitbucket.Repository{
		Parent: &bitbucket.Repository{Slug: "upstream"},
	}))
	assert.False(t, bitbucketRepositoryIsFork(&bitbucket.Repository{}))
	assert.False(t, bitbucketRepositoryIsFork(nil))
}
