package project

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"ppm/internal/source"
)

// fakeSource serves jars from memory. latest maps a plugin ID to its version.
type fakeSource struct {
	latest    map[string]string
	files     map[string][]byte
	badHash   bool
	downloads int
}

func (f *fakeSource) Search(context.Context, string) ([]source.Result, error) { return nil, nil }

func (f *fakeSource) Resolve(_ context.Context, q source.Query) (source.Release, error) {
	version := f.latest[q.ID]
	if q.Version != "" {
		version = q.Version
	}
	url := q.ID + "/" + version
	if f.files[url] == nil {
		return source.Release{}, errors.New("no such version")
	}
	sum := sha512.Sum512(f.files[url])
	if f.badHash {
		sum[0]++
	}
	return source.Release{Version: version, VersionID: version, URL: url, HashAlgo: "sha512", Hash: hex.EncodeToString(sum[:])}, nil
}

func (f *fakeSource) Download(_ context.Context, url string, w io.Writer) error {
	f.downloads++
	_, err := w.Write(f.files[url])
	return err
}

func jar(t *testing.T, yml string) []byte {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	w, err := z.Create("plugin.yml")
	check(t, err)
	_, err = w.Write([]byte(yml))
	check(t, err)
	check(t, z.Close())
	return buf.Bytes()
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func mustFail(t *testing.T, err error, text string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), text) {
		t.Fatalf("got error %v, want one containing %q", err, text)
	}
}

// setup makes an empty project in a temporary directory, with plugin "foo"
// available as versions 1 and 2, and "bar" as version 1.
func setup(t *testing.T) (*Project, *fakeSource, *bytes.Buffer) {
	t.Chdir(t.TempDir())
	text, err := NewManifest("1.21.4", "paper")
	check(t, err)
	check(t, os.WriteFile(ManifestFile, []byte(text), 0o644))
	fake := &fakeSource{
		latest: map[string]string{"foo": "1", "bar": "1"},
		files: map[string][]byte{
			"foo/1": jar(t, "name: Foo\nversion: 1"),
			"foo/2": jar(t, "name: Foo\nversion: 2"),
			"bar/1": jar(t, "name: Bar\ndepend: [Vault]"),
		},
	}
	out := &bytes.Buffer{}
	return &Project{Sources: map[string]source.Source{"modrinth": fake}, CacheDir: t.TempDir(), Out: out}, fake, out
}

func plugin(id string) Plugin { return Plugin{Source: "modrinth", ID: id} }

func assertFile(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if want == nil {
		if err == nil {
			t.Fatalf("%s should not exist", path)
		}
		return
	}
	check(t, err)
	if !bytes.Equal(got, want) {
		t.Fatalf("%s has the wrong content", path)
	}
}

func TestLifecycle(t *testing.T) {
	p, fake, _ := setup(t)
	ctx := t.Context()
	check(t, p.Add(ctx, "", plugin("foo")))
	check(t, p.Add(ctx, "", plugin("bar")))
	assertFile(t, "plugins/Foo.jar", fake.files["foo/1"])

	// install follows the lock file, not the newest version.
	fake.latest["foo"] = "2"
	check(t, os.RemoveAll("plugins"))
	p.CacheDir = t.TempDir()
	check(t, p.Install(ctx, true))
	assertFile(t, "plugins/Foo.jar", fake.files["foo/1"])

	// Updating another plugin or a dry run leaves Foo alone.
	check(t, p.Update(ctx, []string{"Bar"}, false))
	check(t, p.Update(ctx, nil, true))
	assertFile(t, "plugins/Foo.jar", fake.files["foo/1"])

	check(t, p.Update(ctx, []string{"foo"}, false))
	assertFile(t, "plugins/Foo.jar", fake.files["foo/2"])
	lock, err := readLock()
	check(t, err)
	if lock.Plugins["Foo"].Version != "2" {
		t.Fatalf("lock %+v", lock)
	}

	check(t, os.MkdirAll("plugins/Foo", 0o755))
	check(t, os.WriteFile("plugins/Foo/config.yml", []byte("x"), 0o644))
	check(t, p.Remove(ctx, "foo"))
	assertFile(t, "plugins/Foo.jar", nil)
	assertFile(t, "plugins/Foo/config.yml", []byte("x"))
	assertFile(t, "plugins/Bar.jar", fake.files["bar/1"])
}

func TestNeverOverwritesUnmanagedJar(t *testing.T) {
	p, _, _ := setup(t)
	mine := []byte("mine")
	check(t, os.Mkdir("plugins", 0o755))
	check(t, os.WriteFile("plugins/Foo.jar", mine, 0o644))
	mustFail(t, p.Add(t.Context(), "", plugin("foo")), "not installed by ppm")
	assertFile(t, "plugins/Foo.jar", mine)
	assertFile(t, LockFile, nil)
	_, m, err := readManifest()
	check(t, err)
	if len(m.Plugins) != 0 {
		t.Fatal("manifest was changed")
	}
}

func TestInstallPrunesOnlyItsOwnJars(t *testing.T) {
	p, _, _ := setup(t)
	ctx := t.Context()
	check(t, p.Add(ctx, "", plugin("foo")))
	other := jar(t, "name: Other")
	check(t, os.WriteFile("plugins/Other.jar", other, 0o644))

	text, _ := NewManifest("1.21.4", "paper")
	check(t, os.WriteFile(ManifestFile, []byte(text), 0o644))
	mustFail(t, p.Install(ctx, true), "--frozen")
	check(t, p.Install(ctx, false))
	assertFile(t, "plugins/Foo.jar", nil)
	assertFile(t, "plugins/Other.jar", other)
}

func TestRejectsBadDownloads(t *testing.T) {
	p, fake, _ := setup(t)
	fake.badHash = true
	mustFail(t, p.Add(t.Context(), "", plugin("foo")), "published sha512")
	fake.badHash = false
	fake.files["foo/1"] = []byte("<html>")
	mustFail(t, p.Add(t.Context(), "", plugin("foo")), "not a valid jar")
	assertFile(t, "plugins/Foo.jar", nil)
}

func TestLockedHashIsEnforcedAndCacheIsUsed(t *testing.T) {
	p, fake, _ := setup(t)
	ctx := t.Context()
	check(t, p.Add(ctx, "", plugin("foo")))
	original := fake.files["foo/1"]
	fake.files["foo/1"] = fake.files["foo/2"] // the file changes upstream

	check(t, os.Remove("plugins/Foo.jar"))
	before := fake.downloads
	check(t, p.Install(ctx, true))
	assertFile(t, "plugins/Foo.jar", original)
	if fake.downloads != before {
		t.Fatal("the cache was not used")
	}

	check(t, os.Remove("plugins/Foo.jar"))
	p.CacheDir = t.TempDir()
	mustFail(t, p.Install(ctx, true), "does not match the hash")
	assertFile(t, "plugins/Foo.jar", nil)
}

func TestPinnedVersion(t *testing.T) {
	p, fake, out := setup(t)
	fake.latest["foo"] = "2"
	want := plugin("foo")
	want.Version = "1"
	check(t, p.Add(t.Context(), "", want))
	check(t, p.Update(t.Context(), nil, false))
	assertFile(t, "plugins/Foo.jar", fake.files["foo/1"])
	if !strings.Contains(out.String(), "pinned to 1") {
		t.Fatal(out)
	}
}

func TestUpdateKeepsGoingAfterFailure(t *testing.T) {
	p, fake, _ := setup(t)
	check(t, p.Add(t.Context(), "", plugin("foo")))
	check(t, p.Add(t.Context(), "", plugin("bar")))
	fake.latest = map[string]string{"foo": "2", "bar": "gone"}
	mustFail(t, p.Update(t.Context(), nil, false), "Bar: no such version")
	assertFile(t, "plugins/Foo.jar", fake.files["foo/2"])
	assertFile(t, "plugins/Bar.jar", fake.files["bar/1"])
}

func TestWarnings(t *testing.T) {
	p, fake, out := setup(t)
	check(t, os.Mkdir("plugins", 0o755))
	check(t, os.WriteFile("plugins/foo-old.jar", fake.files["foo/2"], 0o644))
	check(t, p.Add(t.Context(), "", plugin("foo")))
	check(t, p.Add(t.Context(), "", plugin("bar")))
	for _, want := range []string{"both the plugin Foo", "Bar.jar needs the plugin Vault"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
}

func TestManifestEditsKeepComments(t *testing.T) {
	const text = "# ours\n[server]\nminecraft = \"1.21.4\"\nplatform = \"paper\"\n\n[plugins] # list\n# permissions\nA = { source = \"hangar\", id = \"a\" }\n"
	edited, err := addToManifest(text, "B.x", Plugin{Source: "spigot", ID: "1", Version: "2", Prerelease: true})
	check(t, err)
	if want := text + "\"B.x\" = { source = \"spigot\", id = \"1\", version = \"2\", prerelease = true }\n"; edited != want {
		t.Fatalf("got:\n%s", edited)
	}
	back, err := removeFromManifest(edited, "B.x")
	check(t, err)
	if back != text {
		t.Fatalf("got:\n%s", back)
	}
}

func TestRejectsUnsafeNames(t *testing.T) {
	_, err := parseManifest("[server]\nminecraft=\"1\"\nplatform=\"paper\"\n[plugins]\n\"../x\" = { source=\"hangar\", id=\"a\" }")
	mustFail(t, err, "invalid plugin name")
}

func TestChangingAssetRelocks(t *testing.T) {
	entry := Locked{Source: "github", ID: "o/r", Asset: "A-*.jar", Version: "1"}
	if !entry.satisfies(Plugin{Source: "github", ID: "o/r", Asset: "A-*.jar"}) || entry.satisfies(Plugin{Source: "github", ID: "o/r", Asset: "B-*.jar"}) {
		t.Fatal("asset is not compared")
	}
}
