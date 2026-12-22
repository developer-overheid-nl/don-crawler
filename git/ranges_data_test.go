package git

import (
	"encoding/json"
	"flag"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var updateGolden = flag.Bool("update", false, "schrijf testdata/vitality-ranges.golden.json opnieuw")

// TestParseRangesDataMatchesGolden legt vast hoe vitality-ranges.yml wordt
// ingelezen. De golden-file is gemaakt met gopkg.in/yaml.v2, vóór de overstap
// naar go.yaml.in/yaml/v3.
func TestParseRangesDataMatchesGolden(t *testing.T) {
	data, err := os.ReadFile("../vitality-ranges.yml")
	require.NoError(t, err)

	parsed, err := parseRangesData(data)
	require.NoError(t, err)

	got, err := json.MarshalIndent(parsed, "", "  ")
	require.NoError(t, err)

	const golden = "testdata/vitality-ranges.golden.json"
	if *updateGolden {
		require.NoError(t, os.WriteFile(golden, append(got, '\n'), 0o644))
	}

	want, err := os.ReadFile(golden)
	require.NoError(t, err)
	assert.JSONEq(t, string(want), string(got))

	names := make([]string, 0, len(parsed))
	for _, r := range parsed {
		names = append(names, r.Name)
		assert.NotEmpty(t, r.Ranges, r.Name)
	}

	assert.Equal(t, []string{"userCommunity", "codeActivity", "releaseHistory", "longevity"}, names)
}

func TestParseRangesDataFieldForms(t *testing.T) {
	// Veldnamen zonder yaml-tag: kleine letters, ook ints en floats als float64.
	parsed, err := parseRangesData([]byte(`
- name: codeActivity
  ranges:
    - min: 0
      max: 2.5
      points: 4
    - {min: 2.5, max: 1e3, points: -1}
`))
	require.NoError(t, err)
	assert.Equal(t, RangesData{{
		Name: "codeActivity",
		Ranges: []Range{
			{Min: 0, Max: 2.5, Points: 4},
			{Min: 2.5, Max: 1000, Points: -1},
		},
	}}, parsed)

	_, err = parseRangesData([]byte("- name: x\n  ranges:\n    - min: veel\n"))
	require.Error(t, err)
}
