package common

import (
	"testing"

	ymlurl "github.com/developer-overheid-nl/don-crawler/internal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

// TestPublishersMarshalRoundTrip legt de uitvoer van download-publishers vast
// (yaml.Marshal van []Publisher) en controleert dat LoadPublishers die weer
// inleest.
func TestPublishersMarshalRoundTrip(t *testing.T) {
	publishers := []Publisher{
		{
			ID:              "kiesraad",
			Name:            "Kiesraad",
			Organization:    yamlURL(t, "https://code.overheid.nl/kiesraad"),
			Repositories:    []ymlurl.URL{yamlURL(t, "https://github.com/kiesraad/abacus")},
			OrganisationURL: "https://code.overheid.nl/kiesraad",
		},
		{
			ID:           "12345",
			Name:         "12345",
			Organization: yamlURL(t, "https://github.com/voorbeeld"),
		},
	}

	data, err := yaml.Marshal(publishers)
	require.NoError(t, err)
	assert.Equal(t, `- id: kiesraad
  name: Kiesraad
  org: https://code.overheid.nl/kiesraad
  repos:
    - https://github.com/kiesraad/abacus
  organisationUrl: https://code.overheid.nl/kiesraad
- id: "12345"
  name: "12345"
  org: https://github.com/voorbeeld
  repos: []
`, string(data))

	original := fileReaderInject
	fileReaderInject = FakeReadFiler{Str: string(data)}.ReadFile

	t.Cleanup(func() { fileReaderInject = original })

	loaded, err := LoadPublishers("publishers.yml")
	require.NoError(t, err)

	publishers[1].Repositories = []ymlurl.URL{}
	assert.Equal(t, publishers, loaded)
}
