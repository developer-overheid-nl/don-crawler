package common

import (
	"net/url"
	"strings"
)

// PubliccodeFileNames are the accepted names of a publiccode file in the root of a
// repository, in order of preference. The publiccode.yml standard uses .yml; .yaml
// is the usual YAML extension and is accepted as well.
var PubliccodeFileNames = []string{"publiccode.yml", "publiccode.yaml"}

// AlternativePubliccodeURL returns rawURL with publiccode.yml replaced by
// publiccode.yaml. The file name is either the last path segment, or the segment
// before /raw as in the GitLab repository files API
// (.../repository/files/publiccode.yml/raw). It reports false otherwise.
func AlternativePubliccodeURL(rawURL string) (string, bool) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", false
	}

	for _, suffix := range []string{"/publiccode.yml", "/publiccode.yml/raw"} {
		if !strings.HasSuffix(u.Path, suffix) {
			continue
		}

		replacement := strings.Replace(suffix, "publiccode.yml", "publiccode.yaml", 1)
		u.Path = strings.TrimSuffix(u.Path, suffix) + replacement

		if u.RawPath != "" {
			u.RawPath = strings.TrimSuffix(u.RawPath, suffix) + replacement
		}

		return u.String(), true
	}

	return "", false
}
