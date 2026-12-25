package source

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// Spigot uses Spiget (https://spiget.org), a third-party mirror, because
// SpigotMC has no download API. Only the latest version of a free plugin
// hosted on SpigotMC can be downloaded, and no hashes are published.
type Spigot struct {
	*client
	base string
}

func NewSpigot() *Spigot {
	return &Spigot{newClient(1), "https://api.spiget.org/v2"}
}

func (s *Spigot) Resolve(ctx context.Context, q Query) (Release, error) {
	if _, err := strconv.Atoi(q.ID); err != nil {
		return Release{}, fmt.Errorf("spigot IDs are numbers, such as 28140 in spigotmc.org/resources/luckperms.28140 (got %q)", q.ID)
	}
	resource := s.base + "/resources/" + q.ID
	page := "https://www.spigotmc.org/resources/" + q.ID

	var info struct {
		Name     string
		Premium  bool
		External bool
		File     struct {
			Type        string
			ExternalURL string
		}
		TestedVersions []string
	}
	if err := s.getJSON(ctx, resource, &info); errors.Is(err, errNotFound) {
		return Release{}, fmt.Errorf("spigot has no resource %s", q.ID)
	} else if err != nil {
		return Release{}, err
	}
	name := clean(info.Name)
	switch {
	case info.Premium:
		return Release{}, fmt.Errorf("spigot: %s is a premium plugin, download it manually: %s", name, page)
	case info.External:
		return Release{}, fmt.Errorf("spigot: %s is hosted elsewhere, download it manually: %s", name, clean(info.File.ExternalURL))
	case info.File.Type != ".jar":
		return Release{}, fmt.Errorf("spigot: %s is a %s file, not a jar: %s", name, clean(info.File.Type), page)
	}

	var latest struct {
		ID   int
		Name string
	}
	if err := s.getJSON(ctx, resource+"/versions/latest", &latest); err != nil {
		return Release{}, fmt.Errorf("spigot: finding the latest version of %s: %w", name, err)
	}
	if q.Version != "" && q.Version != latest.Name && q.Version != strconv.Itoa(latest.ID) {
		return Release{}, fmt.Errorf("spigot only offers the latest version of %s (%s), not %s", name, latest.Name, q.Version)
	}

	r := Release{Version: latest.Name, VersionID: strconv.Itoa(latest.ID), URL: resource + "/download"}
	if !testedOn(info.TestedVersions, q.Minecraft) {
		r.Warning = fmt.Sprintf("%s does not list Minecraft %s as tested", name, q.Minecraft)
	}
	return r, nil
}

// testedOn reports whether a version is listed. Authors usually list only
// "1.21", meaning every 1.21.x release.
func testedOn(tested []string, minecraft string) bool {
	return slices.ContainsFunc(tested, func(v string) bool {
		return v == minecraft || strings.HasPrefix(minecraft, v+".")
	})
}

func (s *Spigot) Search(ctx context.Context, text string) ([]Result, error) {
	params := url.Values{"field": {"name"}, "size": {"5"}, "sort": {"-downloads"}, "fields": {"id,name,tag,downloads"}}
	var body []struct {
		ID        int
		Name, Tag string
		Downloads int
	}
	err := s.getJSON(ctx, s.base+"/search/resources/"+url.PathEscape(text)+"?"+params.Encode(), &body)
	if errors.Is(err, errNotFound) { // how Spiget reports no results
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var results []Result
	for _, r := range body {
		results = append(results, Result{ID: strconv.Itoa(r.ID), Name: clean(r.Name), Description: clean(r.Tag), Downloads: r.Downloads})
	}
	return results, nil
}
