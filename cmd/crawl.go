package cmd

import (
	"github.com/developer-overheid-nl/don-crawler/apiclient"
	"github.com/developer-overheid-nl/don-crawler/common"
	"github.com/developer-overheid-nl/don-crawler/crawler"
	githubapp "github.com/developer-overheid-nl/don-crawler/internal/githubapp"
	applog "github.com/developer-overheid-nl/don-crawler/internal/logging"
)

func crawlCmd() *command {
	return &command{
		name:  "crawl",
		use:   "crawl [publishers.yml] [directory/*.yml ...]",
		short: "Crawl publiccode.yml files in publishers' repos.",
		long: `Crawl publiccode.yml files in publishers' repos.

When run with no arguments, the publishers are fetched from the API,
otherwise the passed YAML files are used.`,
		example: `
# Crawl publishers fetched from the API
crawl

# Crawl using a specific publishers.yml file
crawl publishers.yml

# Crawl all YAML files in a specific directory
crawl directory/*.yml`,
		hasDryRun: true,
		exactArgs: -1,
		run:       runCrawl,
	}
}

func runCrawl(args []string, dryRun bool) {
	if !githubapp.HasEnv() {
		applog.Event("command", "validate_github_auth").Fatal("GitHub App environment is not configured")
	}

	c := crawler.NewCrawler(dryRun)

	var publishers []common.Publisher

	if len(args) == 0 {
		var err error

		apiclient := apiclient.NewClient()

		publishers, err = apiclient.GetGitOrganisations()
		if err != nil {
			applog.Event("command", "load_publishers").WithError(err).Fatal("Publishers could not be loaded from the API")
		}
	} else {
		for _, yamlFile := range args {
			filePublishers, err := common.LoadPublishers(yamlFile)
			if err != nil {
				applog.Event("command", "load_publishers").WithFields(map[string]any{
					"source":          yamlFile,
					applog.FieldError: err,
				}).Fatal("Publishers could not be loaded from file")
			}

			publishers = append(publishers, filePublishers...)
		}
	}

	if err := c.CrawlPublishers(publishers); err != nil {
		applog.Event("command", "crawl_publishers").WithError(err).Fatal("Publisher crawl failed")
	}
}
