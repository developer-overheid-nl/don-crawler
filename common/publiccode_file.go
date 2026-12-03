package common

import (
	"net/url"
	"strings"
)

// PubliccodeFileNames are the accepted names of a publiccode file in the root of a
// repository, in order of preference. The publiccode.yml standard uses .yml; .yaml
// is the usual YAML extension and is accepted as well.
var PubliccodeFileNames = []string{"publiccode.yml", "publiccode.yaml"}

// AlternativePubliccodeURL returns rawURL with a trailing publiccode.yml replaced by
// publiccode.yaml. It reports false if rawURL does not end in publiccode.yml.
func AlternativePubliccodeURL(rawURL string) (string, bool) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", false
	}

	const ymlSuffix = "/publiccode.yml"
	if !strings.HasSuffix(u.Path, ymlSuffix) {
		return "", false
	}

	u.Path = strings.TrimSuffix(u.Path, ymlSuffix) + "/publiccode.yaml"
	if u.RawPath != "" {
		u.RawPath = strings.TrimSuffix(u.RawPath, ymlSuffix) + "/publiccode.yaml"
	}

	return u.String(), true
}
