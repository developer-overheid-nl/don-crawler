package common

import (
	"net/url"
	"os"
	"testing"

	ymlurl "github.com/developer-overheid-nl/don-crawler/internal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func yamlURL(t *testing.T, raw string) ymlurl.URL {
	t.Helper()

	u, err := url.Parse(raw)
	require.NoError(t, err)

	return ymlurl.URL(*u)
}

func TestLoadPublishersFixture(t *testing.T) {
	original := fileReaderInject
	fileReaderInject = os.ReadFile

	t.Cleanup(func() { fileReaderInject = original })

	publishers, err := LoadPublishers("testdata/publishers.yml")
	require.NoError(t, err)

	want := []Publisher{
		{
			ID:           "kiesraad",
			Name:         "Kiesraad",
			Organization: yamlURL(t, "https://code.overheid.nl/kiesraad"),
			Repositories: []ymlurl.URL{
				yamlURL(t, "https://github.com/kiesraad/abacus"),
				yamlURL(t, "https://gitlab.com/kiesraad/osv2020"),
			},
			OrganisationURL: "https://www.kiesraad.nl",
		},
		{
			ID:           "00000001234567890000",
			Name:         "Gemeente Voorbeeld",
			Organization: yamlURL(t, "https://github.com/gemeente-voorbeeld/"),
			Repositories: []ymlurl.URL{},
		},
		{
			// Niet-string scalars komen letterlijk in string-velden terecht.
			ID:           "12345",
			Name:         "yes",
			Organization: yamlURL(t, "https://bitbucket.org/voorbeeld?tab=repos#top"),
		},
		{
			ID:   "alleen-repos",
			Name: "Alleen repos",
			// Een lege org (null) laat de URL leeg.
			Repositories: []ymlurl.URL{
				yamlURL(t, "https://github.com/org/repo.git"),
				yamlURL(t, "http://git.example.org:8080/group/sub/project"),
			},
		},
	}

	assert.Equal(t, want, publishers)
}

func TestLoadPublishersRejectsInvalidYAML(t *testing.T) {
	tests := map[string]string{
		"geen lijst":    "id: kiesraad\n",
		"ongeldige url": "- id: x\n  org: \"http://[::1\"\n",
		"syntaxfout":    "- id: [kiesraad\n",
	}

	for name, payload := range tests {
		t.Run(name, func(t *testing.T) {
			original := fileReaderInject
			fileReaderInject = FakeReadFiler{Str: payload}.ReadFile

			t.Cleanup(func() { fileReaderInject = original })

			_, err := LoadPublishers("publishers.yml")
			require.Error(t, err)
		})
	}
}

// Met yaml.v2 won stilzwijgend de laatste waarde van een dubbele sleutel;
// go.yaml.in/yaml/v3 meldt dat als fout.
func TestLoadPublishersRejectsDuplicateKey(t *testing.T) {
	original := fileReaderInject
	fileReaderInject = FakeReadFiler{Str: "- id: a\n  id: b\n"}.ReadFile

	t.Cleanup(func() { fileReaderInject = original })

	_, err := LoadPublishers("publishers.yml")
	require.ErrorContains(t, err, `mapping key "id" already defined`)
}
