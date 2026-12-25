package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Modrinth uses the official API: https://docs.modrinth.com/api/
type Modrinth struct {
	*client
	base string
}

func NewModrinth() *Modrinth {
	// The limit is 300 requests a minute; we use at most 240.
	return &Modrinth{newClient(4), "https://api.modrinth.com/v2"}
}

type modrinthVersion struct {
	ID        string    `json:"id"`
	Number    string    `json:"version_number"`
	Type      string    `json:"version_type"`
	Published time.Time `json:"date_published"`
	Files     []struct {
		URL      string            `json:"url"`
		Filename string            `json:"filename"`
		Primary  bool              `json:"primary"`
		Hashes   map[string]string `json:"hashes"`
	} `json:"files"`
}

func (m *Modrinth) Resolve(ctx context.Context, q Query) (Release, error) {
	params := url.Values{
		"loaders":           {jsonList(loaders(q.Platform)...)},
		"include_changelog": {"false"},
	}
	// An exact version is the user's explicit choice, so don't filter it out
	// for not listing this Minecraft version.
	if q.Version == "" {
		params.Set("game_versions", jsonList(q.Minecraft))
	}
	var versions []modrinthVersion
	endpoint := fmt.Sprintf("%s/project/%s/version?%s", m.base, url.PathEscape(q.ID), params.Encode())
	if err := m.getJSON(ctx, endpoint, &versions); errors.Is(err, errNotFound) {
		return Release{}, fmt.Errorf("modrinth has no project %q", q.ID)
	} else if err != nil {
		return Release{}, err
	}

	slices.SortStableFunc(versions, func(a, b modrinthVersion) int { return b.Published.Compare(a.Published) })
	for _, v := range versions {
		if q.Version != "" && q.Version != v.Number && q.Version != v.ID {
			continue
		}
		if q.Version == "" && !q.Prerelease && v.Type != "release" {
			continue
		}
		if r, ok := v.release(); ok {
			return r, nil
		}
	}
	return Release{}, noMatch("modrinth", q)
}

// release picks the version's main jar.
func (v modrinthVersion) release() (Release, bool) {
	best := -1
	for i, f := range v.Files {
		if strings.HasSuffix(f.Filename, ".jar") && (best < 0 || f.Primary) {
			best = i
		}
	}
	if best < 0 {
		return Release{}, false
	}
	f := v.Files[best]
	r := Release{Version: v.Number, VersionID: v.ID, URL: f.URL}
	if f.Hashes["sha512"] != "" {
		r.HashAlgo, r.Hash = "sha512", f.Hashes["sha512"]
	}
	return r, true
}

func (m *Modrinth) Search(ctx context.Context, text string) ([]Result, error) {
	params := url.Values{
		"query":  {text},
		"limit":  {"5"},
		"facets": {`[["project_type:plugin"],["categories:paper","categories:spigot","categories:bukkit"]]`},
	}
	var body struct {
		Hits []struct {
			Slug, Title, Description string
			Downloads                int
		}
	}
	if err := m.getJSON(ctx, m.base+"/search?"+params.Encode(), &body); err != nil {
		return nil, err
	}
	var results []Result
	for _, h := range body.Hits {
		results = append(results, Result{ID: clean(h.Slug), Name: clean(h.Title), Description: clean(h.Description), Downloads: h.Downloads})
	}
	return results, nil
}

// loaders lists the plugin types a server platform can run.
func loaders(platform string) []string {
	switch platform {
	case "spigot":
		return []string{"spigot", "bukkit"}
	case "purpur":
		return []string{"purpur", "paper", "spigot", "bukkit"}
	default:
		return []string{"paper", "spigot", "bukkit"}
	}
}

func jsonList(items ...string) string {
	data, _ := json.Marshal(items) // cannot fail for strings
	return string(data)
}

func noMatch(source string, q Query) error {
	if q.Version != "" {
		return fmt.Errorf("%s has no version %q of %s for %s", source, q.Version, q.ID, q.Platform)
	}
	hint := ""
	if !q.Prerelease {
		hint = " (set prerelease = true to allow betas and snapshots)"
	}
	return fmt.Errorf("%s has no release of %s for %s %s%s", source, q.ID, q.Platform, q.Minecraft, hint)
}
