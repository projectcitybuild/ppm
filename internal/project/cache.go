package project

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"ppm/internal/source"
)

// Downloaded jars are kept in a cache, named by their SHA-256.

func (p *Project) cached(sum string) string {
	return filepath.Join(p.CacheDir, sum+".jar")
}

// download fetches a release into the cache, checks it against the hash the
// source published, and returns its SHA-256.
func (p *Project) download(ctx context.Context, src source.Source, r source.Release) (string, error) {
	if err := os.MkdirAll(p.CacheDir, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(p.CacheDir, "download-*.tmp")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name()) // does nothing once renamed
	defer tmp.Close()

	ours := sha256.New()
	var theirs hash.Hash
	switch r.HashAlgo {
	case "sha512":
		theirs = sha512.New()
	default:
		theirs = sha256.New()
	}
	if err := src.Download(ctx, r.URL, io.MultiWriter(tmp, ours, theirs)); err != nil {
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if got := hex.EncodeToString(theirs.Sum(nil)); r.HashAlgo != "" && !strings.EqualFold(got, r.Hash) {
		return "", fmt.Errorf("the download from %s does not match its published %s hash", r.URL, r.HashAlgo)
	}
	if _, err := readJar(tmp.Name()); err != nil {
		return "", fmt.Errorf("%s: %w", r.URL, err)
	}
	sum := hex.EncodeToString(ours.Sum(nil))
	return sum, os.Rename(tmp.Name(), p.cached(sum))
}

// ensureCached makes sure the exact jar in the lock file is in the cache.
func (p *Project) ensureCached(ctx context.Context, name string, entry Locked) error {
	if sum, err := hashFile(p.cached(entry.SHA256)); err == nil && sum == entry.SHA256 {
		return nil
	}
	src, ok := p.Sources[entry.Source]
	if !ok {
		return fmt.Errorf("%s: unknown source %q in %s", name, entry.Source, LockFile)
	}
	p.logf("downloading %s %s", name, entry.Version)
	sum, err := p.download(ctx, src, source.Release{URL: entry.URL})
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if sum != entry.SHA256 {
		if entry.Source == "spigot" {
			return fmt.Errorf("%s: spigot no longer offers the locked version %s: run `ppm update %s`", name, entry.Version, name)
		}
		return fmt.Errorf("%s: the download does not match the hash in %s, so it was not installed", name, LockFile)
	}
	return nil
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// copyFile puts a jar in place in one step. The temporary name does not end in
// .jar, so a server starting up at the same moment won't load it.
func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(to), ".ppm-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // does nothing once renamed
	_, err = io.Copy(tmp, in)
	if err := errors.Join(err, tmp.Chmod(0o644), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), to)
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, fs.ErrNotExist)
}
