package project

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"

	"ppm/internal/source"

	"github.com/BurntSushi/toml"
)

const ManifestFile = "plugins.toml"

// Manifest is plugins.toml: the plugins the user wants.
type Manifest struct {
	Server  Server            `toml:"server"`
	Plugins map[string]Plugin `toml:"plugins"`
}

type Server struct {
	Minecraft  string `toml:"minecraft"`
	Platform   string `toml:"platform"`
	PluginsDir string `toml:"plugins_dir"`
}

type Plugin struct {
	Source     string `toml:"source"`
	ID         string `toml:"id"`
	Version    string `toml:"version"`
	Prerelease bool   `toml:"prerelease"`
	Asset      string `toml:"asset"` // which jar in a GitHub release, such as "Name-*.jar"
}

var (
	platforms = []string{"paper", "purpur", "spigot"}
	validName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.+-]*$`)
	bareKey   = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
)

// NewManifest returns the text of a fresh plugins.toml.
func NewManifest(minecraft, platform string) (string, error) {
	text := fmt.Sprintf("[server]\nminecraft = %q\nplatform = %q\n\n[plugins]\n", minecraft, platform)
	_, err := parseManifest(text)
	return text, err
}

func readManifest() (string, Manifest, error) {
	data, err := os.ReadFile(ManifestFile)
	if errors.Is(err, fs.ErrNotExist) {
		return "", Manifest{}, fmt.Errorf("no %s here: run `ppm init` first", ManifestFile)
	}
	if err != nil {
		return "", Manifest{}, err
	}
	m, err := parseManifest(string(data))
	return string(data), m, err
}

func parseManifest(text string) (Manifest, error) {
	m := Manifest{Server: Server{PluginsDir: "plugins"}}
	meta, err := toml.Decode(text, &m)
	if err != nil {
		return m, fmt.Errorf("%s: %w", ManifestFile, err)
	}
	fail := func(format string, args ...any) (Manifest, error) {
		return m, fmt.Errorf(ManifestFile+": "+format, args...)
	}
	if unknown := meta.Undecoded(); len(unknown) > 0 {
		return fail("unknown setting %q", unknown[0].String())
	}
	if m.Server.Minecraft == "" {
		return fail("server.minecraft is required, for example \"1.21.4\"")
	}
	if !slices.Contains(platforms, m.Server.Platform) {
		return fail("server.platform must be one of %s", strings.Join(platforms, ", "))
	}
	if m.Server.PluginsDir == "" {
		return fail("server.plugins_dir must not be empty")
	}
	seen := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(m.Plugins)) {
		p := m.Plugins[name]
		// The name becomes a filename, and some filesystems ignore case.
		if err := checkName(name); err != nil {
			return fail("%w", err)
		}
		if seen[strings.ToLower(name)] {
			return fail("%s is listed twice", name)
		}
		seen[strings.ToLower(name)] = true
		if !slices.Contains(source.Names, p.Source) {
			return fail("%s: source must be one of %s", name, strings.Join(source.Names, ", "))
		}
		if p.ID == "" {
			return fail("%s: id is required", name)
		}
		if p.Asset != "" && p.Source != "github" {
			return fail("%s: asset only works with the github source", name)
		}
	}
	return m, nil
}

func checkName(name string) error {
	if !validName.MatchString(name) {
		return fmt.Errorf("invalid plugin name %q: use letters, digits, and _ . + -", name)
	}
	return nil
}

// find looks a plugin up by name, ignoring case.
func (m Manifest) find(name string) (string, bool) {
	for key := range m.Plugins {
		if strings.EqualFold(key, name) {
			return key, true
		}
	}
	return "", false
}

// The two functions below edit plugins.toml as text, so that the user's
// comments and layout survive.

func addToManifest(text, name string, p Plugin) (string, error) {
	key := name
	if !bareKey.MatchString(name) {
		key = fmt.Sprintf("%q", name)
	}
	line := fmt.Sprintf("%s = { source = %q, id = %q", key, p.Source, p.ID)
	if p.Version != "" {
		line += fmt.Sprintf(", version = %q", p.Version)
	}
	if p.Prerelease {
		line += ", prerelease = true"
	}
	if p.Asset != "" {
		line += fmt.Sprintf(", asset = %q", p.Asset)
	}
	line += " }"

	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	start, end := pluginsSection(lines)
	if start < 0 {
		lines = append(lines, "", "[plugins]", line)
	} else {
		for end > start+1 && strings.TrimSpace(lines[end-1]) == "" {
			end--
		}
		lines = slices.Insert(lines, end, line)
	}
	edited := strings.Join(lines, "\n") + "\n"
	if m, err := parseManifest(edited); err != nil || m.Plugins[name] != p {
		return "", fmt.Errorf("could not edit %s automatically; add this under [plugins] yourself:\n%s", ManifestFile, line)
	}
	return edited, nil
}

func removeFromManifest(text, name string) (string, error) {
	before, err := parseManifest(text)
	if err != nil {
		return "", err
	}
	entry := regexp.MustCompile(`^\s*["']?` + regexp.QuoteMeta(name) + `["']?\s*=`)
	lines := strings.Split(text, "\n")
	start, end := pluginsSection(lines)
	for i := start + 1; start >= 0 && i < end; i++ {
		if entry.MatchString(lines[i]) {
			lines = slices.Delete(lines, i, i+1)
			break
		}
	}
	edited := strings.Join(lines, "\n")

	delete(before.Plugins, name)
	if after, err := parseManifest(edited); err != nil || !maps.Equal(after.Plugins, before.Plugins) {
		return "", fmt.Errorf("could not edit %s automatically; delete the %s entry yourself, then run `ppm install`", ManifestFile, name)
	}
	return edited, nil
}

// pluginsSection returns the index of the [plugins] line and of the line after
// the section's end, or -1 if there is no such section.
func pluginsSection(lines []string) (start, end int) {
	start = -1
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "[") {
			continue
		}
		if start >= 0 {
			return start, i
		}
		header, _, _ := strings.Cut(line, "#")
		if strings.TrimSpace(header) == "[plugins]" {
			start = i
		}
	}
	return start, len(lines)
}
