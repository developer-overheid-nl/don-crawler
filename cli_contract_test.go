package main

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// cliTestEnv laat de testbinary zich gedragen als de crawler: TestMain roept
// dan run() aan met de argumenten uit cliTestArgs.
const (
	cliTestEnv  = "DON_CRAWLER_CLI_TEST"
	cliTestArgs = "DON_CRAWLER_CLI_TEST_ARGS"
)

var updateCLIGolden = flag.Bool("update-cli-golden", false, "herschrijf testdata/cli met de huidige uitvoer")

func TestMain(m *testing.M) {
	if os.Getenv(cliTestEnv) == "1" {
		args := []string{}
		if raw := os.Getenv(cliTestArgs); raw != "" {
			args = strings.Split(raw, "\x1f")
		}

		os.Args = append([]string{"publiccode-crawler"}, args...)
		os.Exit(run())
	}

	os.Exit(m.Run())
}

// runCLI start de testbinary als crawler met args en geeft stdout, stderr en
// de exitcode terug. De omgeving bevat geen GitHub App-configuratie.
func runCLI(t *testing.T, args ...string) (string, string, int) {
	t.Helper()

	cmd := exec.Command(os.Args[0], "-test.run=^$") //nolint:gosec // de eigen testbinary
	cmd.Dir = t.TempDir()
	cmd.Env = []string{
		cliTestEnv + "=1",
		cliTestArgs + "=" + strings.Join(args, "\x1f"),
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + t.TempDir(),
	}
	// Met go test -cover schrijft de testbinary anders "warning: GOCOVERDIR
	// not set" naar stderr.
	if dir, ok := os.LookupEnv("GOCOVERDIR"); ok {
		cmd.Env = append(cmd.Env, "GOCOVERDIR="+dir)
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()

	exitCode := 0

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		exitCode = exitErr.ExitCode()
	} else {
		require.NoError(t, err)
	}

	return stdout.String(), stderr.String(), exitCode
}

func assertGolden(t *testing.T, name, got string) {
	t.Helper()

	path := filepath.Join("testdata", "cli", name)
	if *updateCLIGolden {
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(got), 0o600))

		return
	}

	want, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(want), got, "uitvoer wijkt af van %s", path)
}

// TestCLIContract legt de commando's, flags, help-teksten en exitcodes van de
// command line vast.
func TestCLIContract(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantExit int
	}{
		{"root", nil, 0},
		{"root_help_long", []string{"--help"}, 0},
		{"root_help_short", []string{"-h"}, 0},
		{"help", []string{"help"}, 0},
		{"help_crawl", []string{"help", "crawl"}, 0},
		{"help_crawl_software", []string{"help", "crawl-software"}, 0},
		{"crawl_help", []string{"crawl", "--help"}, 0},
		{"crawl_help_short", []string{"crawl", "-h"}, 0},
		{"crawl_software_help", []string{"crawl-software", "--help"}, 0},
		{"download_publishers_help", []string{"download-publishers", "--help"}, 0},
		{"version_help", []string{"version", "--help"}, 0},
		{"version", []string{"version"}, 0},
		{"version_extra_args", []string{"version", "extra"}, 0},
		{"unknown_command", []string{"bogus"}, 1},
		{"unknown_command_suggestion", []string{"crawl-sofware"}, 1},
		{"unknown_command_prefix_suggestion", []string{"down"}, 1},
		{"help_unknown_topic", []string{"help", "bogus"}, 0},
		{"help_help", []string{"help", "help"}, 0},
		{"help_version_flag", []string{"help", "version", "--help"}, 0},
		{"unknown_root_flag", []string{"--bogus"}, 1},
		{"unknown_root_shorthand", []string{"-n"}, 1},
		{"unknown_crawl_flag", []string{"crawl", "--bogus"}, 1},
		{"unknown_crawl_shorthand", []string{"crawl", "-x"}, 1},
		{"unknown_version_shorthand", []string{"version", "-n"}, 1},
		{"crawl_software_too_few_args", []string{"crawl-software", "onlyone"}, 1},
		{"crawl_software_too_many_args", []string{"crawl-software", "-n", "a", "b", "c"}, 1},
		{"crawl_software_invalid_bool", []string{"crawl-software", "--dry-run=maybe", "a", "b"}, 1},
		{"download_publishers_too_few_args", []string{"download-publishers", "a"}, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, exitCode := runCLI(t, tt.args...)

			assert.Equal(t, tt.wantExit, exitCode)
			assertGolden(t, tt.name+".stdout", stdout)
			assertGolden(t, tt.name+".stderr", stderr)
		})
	}
}

// TestCLIContractCommandsRequireGitHubApp legt vast dat crawl en
// crawl-software (ook met -n of --dry-run, voor of na de argumenten) met
// exitcode 1 stoppen zonder GitHub App-configuratie.
func TestCLIContractCommandsRequireGitHubApp(t *testing.T) {
	for _, args := range [][]string{
		{"crawl"},
		{"crawl", "-n"},
		{"crawl", "--dry-run"},
		{"crawl", "publishers.yml", "-n"},
		{"crawl", "-n=false", "publishers.yml"},
		{"crawl-software", "--dry-run", "id", "publisher"},
		{"crawl-software", "id", "publisher", "-n"},
		{"crawl-software", "--", "-n", "publisher"},
		{"crawl-software", "-n=true", "id", "publisher"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			stdout, stderr, exitCode := runCLI(t, args...)

			assert.Equal(t, 1, exitCode)
			assert.Contains(t, stdout, `"msg":"GitHub App environment is not configured"`)
			assert.Empty(t, stderr)
		})
	}
}
