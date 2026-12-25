package source

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
)

// Hangar uses PaperMC's official API: https://hangar.papermc.io/api-docs
type Hangar struct {
	*client
	base string
}

func NewHangar() *Hangar {
	return &Hangar{newClient(2), "https://hangar.papermc.io/api/v1"}
}

type hangarVersion struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	Downloads map[string]struct {
		FileInfo *struct {
			SHA256 string `json:"sha256Hash"`
		} `json:"fileInfo"`
		ExternalURL string `json:"externalUrl"`
		DownloadURL string `json:"downloadUrl"`
	} `json:"downloads"`
}

func (h *Hangar) Resolve(ctx context.Context, q Query) (Release, error) {
	endpoint := fmt.Sprintf("%s/projects/%s/versions", h.base, url.PathEscape(q.ID))
	var version hangarVersion
	var err error
	if q.Version != "" {
		err = h.getJSON(ctx, endpoint+"/"+url.PathEscape(q.Version), &version)
	} else {
		params := url.Values{"limit": {"1"}, "platform": {"PAPER"}, "platformVersion": {q.Minecraft}}
		if !q.Prerelease {
			params.Set("channel", "Release")
		}
		var page struct{ Result []hangarVersion }
		err = h.getJSON(ctx, endpoint+"?"+params.Encode(), &page)
		if err == nil && len(page.Result) == 0 {
			return Release{}, noMatch("hangar", q)
		}
		if err == nil {
			version = page.Result[0] // newest first
		}
	}
	if errors.Is(err, errNotFound) {
		if q.Version != "" {
			return Release{}, noMatch("hangar", q)
		}
		return Release{}, fmt.Errorf("hangar has no project %q", q.ID)
	}
	if err != nil {
		return Release{}, err
	}

	file, ok := version.Downloads["PAPER"]
	if !ok {
		return Release{}, fmt.Errorf("hangar: %s %s has no Paper download", q.ID, version.Name)
	}
	if file.DownloadURL == "" {
		return Release{}, fmt.Errorf("hangar: %s %s is hosted elsewhere, download it manually: %s", q.ID, version.Name, file.ExternalURL)
	}
	r := Release{Version: version.Name, VersionID: strconv.Itoa(version.ID), URL: file.DownloadURL}
	if file.FileInfo != nil && file.FileInfo.SHA256 != "" {
		r.HashAlgo, r.Hash = "sha256", file.FileInfo.SHA256
	}
	return r, nil
}

func (h *Hangar) Search(ctx context.Context, text string) ([]Result, error) {
	params := url.Values{"query": {text}, "limit": {"5"}, "platform": {"PAPER"}}
	var body struct {
		Result []struct {
			Name        string
			Description string
			Namespace   struct{ Slug string }
			Stats       struct{ Downloads int }
		}
	}
	if err := h.getJSON(ctx, h.base+"/projects?"+params.Encode(), &body); err != nil {
		return nil, err
	}
	var results []Result
	for _, p := range body.Result {
		results = append(results, Result{ID: clean(p.Namespace.Slug), Name: clean(p.Name), Description: clean(p.Description), Downloads: p.Stats.Downloads})
	}
	return results, nil
}
