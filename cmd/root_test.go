package cmd

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExecuteReturnsCommandErrorsToTheCaller(t *testing.T) {
	var stdout, stderr bytes.Buffer

	err := execute([]string{"does-not-exist"}, &stdout, &stderr)

	require.ErrorContains(t, err, "unknown command")
	assert.Empty(t, stdout.String())
	assert.Contains(t, stderr.String(), `Error: unknown command "does-not-exist" for "publiccode-crawler"`)
}

func TestParseFlags(t *testing.T) {
	tests := []struct {
		args       []string
		positional []string
		dryRun     bool
		help       bool
		err        string
	}{
		{args: nil},
		{args: []string{"a.yml", "-n", "b.yml"}, positional: []string{"a.yml", "b.yml"}, dryRun: true},
		{args: []string{"--dry-run=false", "a"}, positional: []string{"a"}},
		{args: []string{"-n=true"}, dryRun: true},
		{args: []string{"-nh"}, dryRun: true, help: true},
		{args: []string{"--help"}, help: true},
		{args: []string{"--", "-n", "-"}, positional: []string{"-n", "-"}},
		{args: []string{"-"}, positional: []string{"-"}},
		{args: []string{"-x"}, err: "unknown shorthand flag: 'x' in -x"},
		{args: []string{"-nx"}, err: "unknown shorthand flag: 'x' in -nx"},
		{args: []string{"--bogus=1"}, err: "unknown flag: --bogus"},
		{args: []string{"--help=maybe"}, err: `invalid argument "maybe" for "-h, --help" flag`},
	}

	for _, tt := range tests {
		positional, opts, err := parseFlags(crawlCmd(), tt.args)
		if tt.err != "" {
			require.ErrorContains(t, err, tt.err, tt.args)

			continue
		}

		require.NoError(t, err, tt.args)
		assert.Equal(t, tt.positional, positional, tt.args)
		assert.Equal(t, tt.dryRun, opts.dryRun, tt.args)
		assert.Equal(t, tt.help, opts.help, tt.args)
	}
}

func TestDryRunIsOnlyAFlagOfTheCrawlCommands(t *testing.T) {
	_, _, err := parseFlags(versionCmd(), []string{"--dry-run"})
	require.EqualError(t, err, "unknown flag: --dry-run")
}

func TestSuggestions(t *testing.T) {
	assert.Equal(t, "\n\nDid you mean this?\n\tcrawl\n\tcrawl-software\n", suggestions("craw"))
	assert.Empty(t, suggestions("something-else"))
	assert.Equal(t, 3, levenshtein("kitten", "sitting"))
}
