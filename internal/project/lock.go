package project

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
)

const (
	LockFile    = "plugins.lock"
	lockVersion = 1
)

// Lock is plugins.lock: the exact files that make up the installed set.
type Lock struct {
	LockVersion int               `json:"lockVersion"`
	Plugins     map[string]Locked `json:"plugins"`
}

type Locked struct {
	Source    string `json:"source"`
	ID        string `json:"id"`
	Asset     string `json:"asset,omitempty"` // the pattern from the manifest
	Version   string `json:"version"`
	VersionID string `json:"versionId"`
	URL       string `json:"url"`
	SHA256    string `json:"sha256"`
}

var validSHA256 = regexp.MustCompile(`^[0-9a-f]{64}$`)

// satisfies reports whether a locked entry is still what the manifest asks for.
func (l Locked) satisfies(p Plugin) bool {
	return l.Source == p.Source && l.ID == p.ID && l.Asset == p.Asset &&
		(p.Version == "" || p.Version == l.Version || p.Version == l.VersionID)
}

func readLock() (Lock, error) {
	lock := Lock{LockVersion: lockVersion}
	if err := readJSON(LockFile, &lock); err != nil {
		return lock, err
	}
	if lock.LockVersion != lockVersion {
		return lock, fmt.Errorf("%s has version %d, but this ppm supports version %d", LockFile, lock.LockVersion, lockVersion)
	}
	if lock.Plugins == nil {
		lock.Plugins = map[string]Locked{}
	}
	for name, entry := range lock.Plugins {
		if err := checkName(name); err != nil {
			return lock, fmt.Errorf("%s: %w", LockFile, err)
		}
		if !validSHA256.MatchString(entry.SHA256) {
			return lock, fmt.Errorf("%s: %s has an invalid sha256", LockFile, name)
		}
	}
	return lock, nil
}

// readJSON leaves out unchanged if the file does not exist.
func readJSON(path string, out any) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(path, append(data, '\n'))
}

// writeFile replaces a file in one step, so a crash never leaves half a file.
func writeFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".ppm-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // does nothing once renamed
	_, err = tmp.Write(data)
	if err := errors.Join(err, tmp.Chmod(0o644), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
