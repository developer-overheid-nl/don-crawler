package cmd

import (
	"fmt"

	"github.com/developer-overheid-nl/don-crawler/internal"
)

func versionCmd() *command {
	return &command{
		name:      "version",
		use:       "version",
		short:     "Print the version number of the crawler.",
		long:      `All software has versions. This too.`,
		exactArgs: -1,
		run: func(_ []string, _ bool) {
			//nolint:forbidigo
			fmt.Println("Version:\t", internal.VERSION)
			//nolint:forbidigo
			fmt.Println("Build time:\t", internal.BuildTime)
		},
	}
}
