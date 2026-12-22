// Package vcshost herkent op welk type codehost (GitHub, Bitbucket, GitLab,
// Forgejo of Gitea) een repository- of organisatie-URL staat.
//
// De logica is overgenomen uit github.com/alranel/go-vcsurl/v2 v2.1.1
// (IsGitHub, IsBitBucket, IsGitLab, IsForgeJo en IsGitea), zodat de crawler die
// dependency niet meer nodig heeft. Copyright (c) 2019 Alessandro Ranellucci,
// MIT License; zie LICENSE in deze map.
package vcshost

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

// httpClient doet de herkennings-requests voor zelf-gehoste GitLab-, Forgejo- en
// Gitea-instanties. Net als in go-vcsurl is dat http.DefaultClient.
var httpClient = http.DefaultClient

// gitlabDomains onthoudt per host of het een GitLab-instantie is (true/false).
var gitlabDomains sync.Map

type giteaPlatform int8

const (
	platformUnknown giteaPlatform = iota // herkenning mislukt, niet gecachet
	platformNone
	platformForgejo
	platformGitea
)

// giteaLikeDomains onthoudt per host welk Gitea-achtig platform er draait.
var giteaLikeDomains sync.Map

// IsGitHub meldt of u op github.com of raw.githubusercontent.com staat.
func IsGitHub(u *url.URL) bool {
	return u.Host == "github.com" || u.Host == "raw.githubusercontent.com"
}

// IsBitBucket meldt of u op bitbucket.org staat.
func IsBitBucket(u *url.URL) bool {
	return u.Host == "bitbucket.org"
}

// IsGitLab meldt of u op gitlab.com of op een zelf-gehoste GitLab-instantie
// staat. Een zelf-gehoste instantie wordt herkend aan de _gitlab_session-cookie
// in het antwoord op <host>/api. Het resultaat wordt per host gecachet, ook als
// het request mislukt.
func IsGitLab(u *url.URL) bool {
	if u.Host == "gitlab.com" {
		return true
	}

	if v, seen := gitlabDomains.Load(u.Host); seen {
		isGitLab, _ := v.(bool)

		return isGitLab
	}

	isGitLab := probeGitLab(u)
	gitlabDomains.Store(u.Host, isGitLab)

	return isGitLab
}

func probeGitLab(u *url.URL) bool {
	probe, err := u.Parse(u.String())
	if err != nil {
		return false
	}

	probe.Path = "/api"
	probe.RawPath = ""

	resp, err := httpClient.Get(probe.String()) //nolint:noctx // gelijk aan go-vcsurl
	if err != nil {
		return false
	}
	defer resp.Body.Close()

	for _, cookie := range resp.Cookies() {
		if cookie.Name == "_gitlab_session" {
			return true
		}
	}

	return false
}

// IsForgejo meldt of u op een Forgejo-instantie staat.
func IsForgejo(u *url.URL) bool {
	return detectGiteaLike(u) == platformForgejo
}

// IsGitea meldt of u op een Gitea-instantie staat.
func IsGitea(u *url.URL) bool {
	return detectGiteaLike(u) == platformGitea
}

// detectGiteaLike haalt de eerste 512 bytes van <host>/swagger.v1.json op en
// zoekt naar de API-titel. Een geslaagde herkenning wordt per host gecachet; een
// mislukt request niet, zodat een volgende aanroep het opnieuw probeert.
func detectGiteaLike(u *url.URL) giteaPlatform {
	if v, seen := giteaLikeDomains.Load(u.Host); seen {
		p, _ := v.(giteaPlatform)

		return p
	}

	probe, err := u.Parse(u.String())
	if err != nil {
		return platformUnknown
	}

	probe.Path = "/swagger.v1.json"
	probe.RawPath = ""

	req, err := http.NewRequest(http.MethodGet, probe.String(), nil) //nolint:noctx // gelijk aan go-vcsurl
	if err != nil {
		return platformUnknown
	}

	req.Header.Set("Range", "bytes=0-511")

	resp, err := httpClient.Do(req)
	if err != nil {
		return platformUnknown
	}
	defer resp.Body.Close()

	buf, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	body := string(buf)

	p := platformNone

	switch {
	case strings.Contains(body, `"Forgejo API"`):
		p = platformForgejo
	case strings.Contains(body, `"Gitea API"`):
		p = platformGitea
	}

	giteaLikeDomains.Store(u.Host, p)

	return p
}
