// Package source talks to the sites that host plugins.
package source

import (
	"context"
	"io"
	"strings"
	"unicode"
)

// Source is a site that plugins can be found on and downloaded from.
type Source interface {
	Search(ctx context.Context, text string) ([]Result, error)
	Resolve(ctx context.Context, q Query) (Release, error)
	Download(ctx context.Context, url string, w io.Writer) error
}

// Names lists every supported source, in the order search results are shown.
var Names = []string{"modrinth", "hangar", "spigot", "github"}

// All returns a client for every supported source, keyed by name.
func All() map[string]Source {
	return map[string]Source{
		"modrinth": NewModrinth(),
		"hangar":   NewHangar(),
		"spigot":   NewSpigot(),
		"github":   NewGitHub(),
	}
}

// Query describes the release we want.
type Query struct {
	ID         string
	Version    string // exact version, or empty for the newest compatible one
	Prerelease bool   // also consider betas and snapshots
	Asset      string // which file to use, as a pattern; only for GitHub
	Minecraft  string
	Platform   string
}

// Release is one downloadable version of a plugin.
type Release struct {
	Version   string
	VersionID string
	URL       string
	HashAlgo  string // "sha256", "sha512", or empty if the source publishes no hash
	Hash      string
	Warning   string
}

// Result is one search hit.
type Result struct {
	ID          string
	Name        string
	Description string
	Downloads   int
	Stars       int // for GitHub, which has no download counts
}

// clean makes third-party text safe to print on one terminal line.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}
