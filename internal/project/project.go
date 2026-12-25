// Package project manages the plugins of one server: plugins.toml,
// plugins.lock, and the jars in the plugins folder.
package project

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"ppm/internal/source"
)

// Project is the server in the current directory.
type Project struct {
	Sources  map[string]source.Source
	CacheDir string
	Out      io.Writer
}

func (p *Project) logf(format string, args ...any) {
	fmt.Fprintf(p.Out, format+"\n", args...)
}

// Add starts managing a plugin and installs it. If name is empty, the plugin's
// own name is used.
func (p *Project) Add(ctx context.Context, name string, want Plugin) error {
	text, m, err := readManifest()
	if err != nil {
		return err
	}
	lock, err := readLock()
	if err != nil {
		return err
	}
	for key, have := range m.Plugins {
		if have.Source == want.Source && have.ID == want.ID && have.Asset == want.Asset {
			return fmt.Errorf("%s:%s is already managed as %s: use `ppm update %s`", want.Source, want.ID, key, key)
		}
	}

	entry, err := p.lockLatest(ctx, m, want, Locked{})
	if err != nil {
		return err
	}
	if name == "" {
		info, err := readJar(p.cached(entry.SHA256))
		if err != nil {
			return err
		}
		name = info.Name
	}
	if err := checkName(name); err != nil {
		return fmt.Errorf("%w (choose one with --name)", err)
	}
	if key, ok := m.find(name); ok {
		return fmt.Errorf("%s is already managed, from %s: remove it first, or choose another name with --name", key, m.Plugins[key].Source)
	}
	if text, err = addToManifest(text, name, want); err != nil {
		return err
	}
	lock.Plugins[name] = entry
	return p.apply(ctx, m, lock, text)
}

// Remove stops managing a plugin and deletes its jar. Its config folder stays.
func (p *Project) Remove(ctx context.Context, name string) error {
	text, m, err := readManifest()
	if err != nil {
		return err
	}
	lock, err := readLock()
	if err != nil {
		return err
	}
	key, ok := m.find(name)
	if !ok {
		return fmt.Errorf("%s is not in %s", name, ManifestFile)
	}
	if text, err = removeFromManifest(text, key); err != nil {
		return err
	}
	delete(lock.Plugins, key)
	return p.apply(ctx, m, lock, text)
}

// Install makes the plugins folder match the lock file. Plugins that were
// added to or changed in plugins.toml by hand are locked first, unless frozen
// is set, in which case that is an error.
func (p *Project) Install(ctx context.Context, frozen bool) error {
	_, m, err := readManifest()
	if err != nil {
		return err
	}
	old, err := readLock()
	if err != nil {
		return err
	}
	next := Lock{LockVersion: lockVersion, Plugins: map[string]Locked{}}
	for _, name := range slices.Sorted(maps.Keys(m.Plugins)) {
		entry, ok := old.Plugins[name]
		if !ok || !entry.satisfies(m.Plugins[name]) {
			if frozen {
				return fmt.Errorf("%s in %s does not match %s: run `ppm install` without --frozen", name, ManifestFile, LockFile)
			}
			if entry, err = p.lockLatest(ctx, m, m.Plugins[name], Locked{}); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			p.logf("locked %s %s", name, entry.Version)
		}
		next.Plugins[name] = entry
	}
	if frozen && len(next.Plugins) != len(old.Plugins) {
		return fmt.Errorf("%s has plugins that are not in %s: run `ppm install` without --frozen", LockFile, ManifestFile)
	}
	return p.apply(ctx, m, next, "")
}

// Update moves the named plugins, or all of them, to the newest version that
// plugins.toml allows. One plugin failing doesn't stop the others.
func (p *Project) Update(ctx context.Context, names []string, dryRun bool) error {
	_, m, err := readManifest()
	if err != nil {
		return err
	}
	lock, err := readLock()
	if err != nil {
		return err
	}
	var keys []string
	for _, name := range names {
		key, ok := m.find(name)
		if !ok {
			return fmt.Errorf("%s is not in %s", name, ManifestFile)
		}
		keys = append(keys, key)
	}
	if len(names) == 0 {
		keys = slices.Sorted(maps.Keys(m.Plugins))
	}

	var failures []error
	for _, name := range keys {
		want, have := m.Plugins[name], lock.Plugins[name]
		if want.Version != "" && have.satisfies(want) {
			p.logf("%s is pinned to %s", name, want.Version)
			continue
		}
		var version, versionID string
		if dryRun {
			var r source.Release
			r, err = p.resolve(ctx, m, want)
			version, versionID = r.Version, r.VersionID
		} else {
			var entry Locked
			if entry, err = p.lockLatest(ctx, m, want, have); err == nil {
				lock.Plugins[name] = entry
				version, versionID = entry.Version, entry.VersionID
			}
		}
		switch {
		case err != nil:
			failures = append(failures, fmt.Errorf("%s: %w", name, err))
		case versionID == have.VersionID:
			p.logf("%s %s is up to date", name, version)
		case have.Version == "":
			p.logf("%s (new) -> %s", name, version)
		case version == have.Version:
			p.logf("%s %s has a new build", name, version)
		default:
			p.logf("%s %s -> %s", name, have.Version, version)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	if !dryRun {
		failures = append(failures, p.apply(ctx, m, lock, ""))
	}
	return errors.Join(failures...)
}

func (p *Project) resolve(ctx context.Context, m Manifest, want Plugin) (source.Release, error) {
	r, err := p.Sources[want.Source].Resolve(ctx, source.Query{
		ID:         want.ID,
		Version:    want.Version,
		Prerelease: want.Prerelease,
		Asset:      want.Asset,
		Minecraft:  m.Server.Minecraft,
		Platform:   m.Server.Platform,
	})
	if err == nil && r.Warning != "" {
		p.logf("warning: %s", r.Warning)
	}
	return r, err
}

// lockLatest finds the release the manifest asks for and downloads it to work
// out its lock entry. If that release is already locked, it returns have.
func (p *Project) lockLatest(ctx context.Context, m Manifest, want Plugin, have Locked) (Locked, error) {
	r, err := p.resolve(ctx, m, want)
	if err != nil {
		return Locked{}, err
	}
	if have.satisfies(want) && have.VersionID == r.VersionID {
		return have, nil
	}
	p.logf("downloading %s:%s %s", want.Source, want.ID, r.Version)
	sum, err := p.download(ctx, p.Sources[want.Source], r)
	if err != nil {
		return Locked{}, err
	}
	return Locked{
		Source:    want.Source,
		ID:        want.ID,
		Asset:     want.Asset,
		Version:   r.Version,
		VersionID: r.VersionID,
		URL:       r.URL,
		SHA256:    sum,
	}, nil
}

// stateFile lives in the plugins folder and records which jars ppm put there
// (filename to SHA-256). Jars that are not listed are never touched.
const stateFile = ".ppm-state.json"

// apply makes the plugins folder match lock, then warns about likely problems.
// Everything that can reasonably fail happens before any file is changed.
// manifest is the new text of plugins.toml, or empty to leave it alone.
func (p *Project) apply(ctx context.Context, m Manifest, lock Lock, manifest string) error {
	dir := m.Server.PluginsDir
	owned := map[string]string{}
	if err := readJSON(filepath.Join(dir, stateFile), &owned); err != nil {
		return err
	}

	wanted := map[string]string{}
	var changed []string
	for _, name := range slices.Sorted(maps.Keys(lock.Plugins)) {
		entry := lock.Plugins[name]
		file := name + ".jar"
		path := filepath.Join(dir, file)
		wanted[file] = entry.SHA256
		if exists(path) {
			sum, err := hashFile(path)
			if err != nil {
				return err
			}
			if sum == entry.SHA256 {
				continue
			}
			if _, ok := owned[file]; !ok {
				return fmt.Errorf("%s exists but was not installed by ppm: move or delete it, then try again", path)
			}
		}
		if err := p.ensureCached(ctx, name, entry); err != nil {
			return err
		}
		changed = append(changed, name)
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if manifest != "" {
		if err := writeFile(ManifestFile, []byte(manifest)); err != nil {
			return err
		}
	}
	if err := writeJSON(LockFile, lock); err != nil {
		return err
	}

	for _, name := range changed {
		entry := lock.Plugins[name]
		if err := copyFile(p.cached(entry.SHA256), filepath.Join(dir, name+".jar")); err != nil {
			return err
		}
		p.logf("installed %s.jar (%s)", name, entry.Version)
	}
	removed, err := p.prune(dir, owned, wanted)
	if err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(dir, stateFile), wanted); err != nil {
		return err
	}
	p.warn(dir, lock)
	if len(changed)+removed > 0 {
		p.logf("restart the server to apply the changes")
	} else {
		p.logf("%d plugins installed, nothing to change", len(lock.Plugins))
	}
	return nil
}

// prune deletes jars that ppm installed and that are no longer wanted.
func (p *Project) prune(dir string, owned, wanted map[string]string) (int, error) {
	removed := 0
	for _, file := range slices.Sorted(maps.Keys(owned)) {
		path := filepath.Join(dir, file)
		if _, ok := wanted[file]; ok || filepath.Base(file) != file || !exists(path) {
			continue
		}
		// After a rename that only changes case, some filesystems see the old
		// and new names as the same file.
		if slices.ContainsFunc(slices.Collect(maps.Keys(wanted)), func(w string) bool {
			return strings.EqualFold(w, file) && sameFile(path, filepath.Join(dir, w))
		}) {
			continue
		}
		sum, err := hashFile(path)
		if err != nil {
			return removed, err
		}
		if sum != owned[file] {
			p.logf("warning: %s was changed since ppm installed it, so it was left in place", path)
			continue
		}
		if err := os.Remove(path); err != nil {
			return removed, err
		}
		p.logf("removed %s", file)
		removed++
	}
	return removed, nil
}

// warn reports duplicate plugins and missing dependencies, looking at every
// jar in the folder, including ones ppm does not manage.
func (p *Project) warn(dir string, lock Lock) {
	jars, _ := filepath.Glob(filepath.Join(dir, "*.jar"))
	provider := map[string]string{} // plugin name -> file
	requires := map[string][]string{}
	for _, path := range jars {
		file := filepath.Base(path)
		info, err := readJar(path)
		if err != nil {
			p.logf("warning: %s: %v", file, err)
			continue
		}
		if other, ok := provider[info.Name]; ok {
			p.logf("warning: %s and %s are both the plugin %s: delete one of them", other, file, info.Name)
		}
		provider[info.Name] = file
		for _, name := range info.Provides {
			if _, ok := provider[name]; !ok {
				provider[name] = file
			}
		}
		if _, managed := lock.Plugins[strings.TrimSuffix(file, ".jar")]; managed {
			requires[file] = info.Requires
		}
	}
	for _, file := range slices.Sorted(maps.Keys(requires)) {
		for _, name := range requires[file] {
			if _, ok := provider[name]; !ok {
				p.logf("warning: %s needs the plugin %s, which is not installed", file, name)
			}
		}
	}
}

func sameFile(a, b string) bool {
	x, errA := os.Stat(a)
	y, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(x, y)
}
