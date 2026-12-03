package common //revive:disable:var-naming

import (
	"net/url"
	"time"
)

// Repository is a single code repository. FileRawURL contains the direct url to the raw file.
type Repository struct {
	Name         string
	Title        string
	Description  string
	URL          url.URL
	CanonicalURL url.URL
	IsFork       bool
	IsMirror     bool
	IsArchived   bool
	FileRawURL   string
	GitBranch    string
	CreatedAt    time.Time
	UpdatedAt    time.Time
	Publisher    Publisher
	Headers      map[string]string
}
