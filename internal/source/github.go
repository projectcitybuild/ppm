package source

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
)

// GitHub installs jars attached to GitHub releases. A plugin's ID is
// "owner/repo". GitHub doesn't know which Minecraft versions a jar supports.
type GitHub struct {
	*client         // downloads, which don't count towards the API limit
	api     *client // has its own rate limit, and sends the token if there is one
	base    string
}

func NewGitHub() *GitHub {
	g := &GitHub{newClient(2), newClient(1), "https://api.github.com"}
	g.api.token = os.Getenv("GITHUB_TOKEN")
	if g.api.token == "" {
		g.api.limitHint = "set GITHUB_TOKEN to raise GitHub's limit from 60 to 5,000 requests an hour"
	}
	return g
}

type githubRelease struct {
	Tag    string `json:"tag_name"`
	Draft  bool   `json:"draft"`
	Assets []githubAsset
}

type githubAsset struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Digest string `json:"digest"` // "sha256:...", or empty on older files
}

func (g *GitHub) Resolve(ctx context.Context, q Query) (Release, error) {
	owner, repo, _ := strings.Cut(q.ID, "/")
	if owner == "" || repo == "" || strings.Contains(repo, "/") {
		return Release{}, fmt.Errorf("github IDs look like owner/repo (got %q)", q.ID)
	}
	releases := fmt.Sprintf("%s/repos/%s/%s/releases", g.base, url.PathEscape(owner), url.PathEscape(repo))

	var release githubRelease
	var err error
	switch {
	case q.Version != "":
		err = g.api.getJSON(ctx, releases+"/tags/"+url.PathEscape(q.Version), &release)
	case q.Prerelease:
		var list []githubRelease // newest first
		err = g.api.getJSON(ctx, releases+"?per_page=10", &list)
		for _, r := range list {
			if !r.Draft {
				release = r
				break
			}
		}
	default:
		// The release the maintainers mark as latest; never a prerelease.
		err = g.api.getJSON(ctx, releases+"/latest", &release)
	}
	if errors.Is(err, errNotFound) || err == nil && release.Tag == "" {
		if q.Version != "" {
			return Release{}, fmt.Errorf("github: %s has no release tagged %q", q.ID, q.Version)
		}
		return Release{}, fmt.Errorf("github: %s does not exist or has no releases", q.ID)
	}
	if err != nil {
		return Release{}, err
	}

	asset, err := pickAsset(release.Assets, q.Asset)
	if err != nil {
		return Release{}, fmt.Errorf("github: %s %s %w", q.ID, release.Tag, err)
	}
	// Use the file's ID, not the release's, so that we notice when a project
	// replaces the file in a rolling release such as "nightly".
	r := Release{Version: release.Tag, VersionID: strconv.FormatInt(asset.ID, 10), URL: asset.URL}
	if sum, ok := strings.CutPrefix(asset.Digest, "sha256:"); ok {
		r.HashAlgo, r.Hash = "sha256", sum
	}
	return r, nil
}

// pickAsset finds the one jar to install. It never guesses between several.
func pickAsset(assets []githubAsset, pattern string) (githubAsset, error) {
	var matches []githubAsset
	var jars, names []string
	for _, a := range assets {
		if !strings.HasSuffix(a.Name, ".jar") {
			continue
		}
		jars = append(jars, clean(a.Name))
		if pattern != "" {
			if ok, err := path.Match(pattern, a.Name); err != nil {
				return githubAsset{}, fmt.Errorf("cannot be matched: bad asset pattern %q", pattern)
			} else if !ok {
				continue
			}
		} else if strings.HasSuffix(a.Name, "-sources.jar") || strings.HasSuffix(a.Name, "-javadoc.jar") {
			continue
		}
		matches = append(matches, a)
		names = append(names, clean(a.Name))
	}
	switch {
	case len(matches) == 1:
		return matches[0], nil
	case len(matches) > 1:
		return githubAsset{}, fmt.Errorf("has several matching jars; choose one with an asset pattern, such as \"Name-*.jar\":\n  %s", strings.Join(names, "\n  "))
	case len(jars) > 0:
		return githubAsset{}, fmt.Errorf("has no suitable jar; it has:\n  %s", strings.Join(jars, "\n  "))
	default:
		return githubAsset{}, errors.New("has no jar attached")
	}
}

func (g *GitHub) Search(ctx context.Context, text string) ([]Result, error) {
	// Without the topic, most results are not plugins.
	params := url.Values{"q": {text + " topic:minecraft-plugin"}, "per_page": {"5"}}
	var body struct {
		Items []struct {
			FullName    string `json:"full_name"`
			Name        string `json:"name"`
			Description string `json:"description"`
			Stars       int    `json:"stargazers_count"`
		}
	}
	if err := g.api.getJSON(ctx, g.base+"/search/repositories?"+params.Encode(), &body); err != nil {
		return nil, err
	}
	var results []Result
	for _, r := range body.Items {
		results = append(results, Result{ID: clean(r.FullName), Name: clean(r.Name), Description: clean(r.Description), Stars: r.Stars})
	}
	return results, nil
}
