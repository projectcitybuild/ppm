package project

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"

	"go.yaml.in/yaml/v3"
)

// jarInfo is what a plugin says about itself.
type jarInfo struct {
	Name     string
	Provides []string
	Requires []string
}

// readJar reads a jar's plugin description. Paper prefers paper-plugin.yml
// when a jar has both files, so we do too.
func readJar(path string) (jarInfo, error) {
	jar, err := zip.OpenReader(path)
	if err != nil {
		return jarInfo{}, fmt.Errorf("not a valid jar: %w", err)
	}
	defer jar.Close()

	for _, file := range []string{"paper-plugin.yml", "plugin.yml"} {
		f, err := jar.Open(file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return jarInfo{}, err
		}
		data, err := io.ReadAll(io.LimitReader(f, 1<<20))
		f.Close()
		if err != nil {
			return jarInfo{}, err
		}

		var yml struct {
			Name     string   `yaml:"name"`
			Provides []string `yaml:"provides"`
		}
		if err := yaml.Unmarshal(data, &yml); err != nil {
			return jarInfo{}, fmt.Errorf("%s: %w", file, err)
		}
		if yml.Name == "" {
			return jarInfo{}, fmt.Errorf("%s has no plugin name", file)
		}
		info := jarInfo{Name: strings.ReplaceAll(yml.Name, " ", "_"), Provides: yml.Provides}

		// Dependencies only drive warnings, so ignore ones we can't read.
		if file == "plugin.yml" {
			var deps struct {
				Depend []string `yaml:"depend"`
			}
			_ = yaml.Unmarshal(data, &deps)
			info.Requires = deps.Depend
		} else {
			var deps struct {
				Dependencies struct {
					Server map[string]struct {
						Required *bool `yaml:"required"` // defaults to true
					} `yaml:"server"`
				} `yaml:"dependencies"`
			}
			_ = yaml.Unmarshal(data, &deps)
			for name, dep := range deps.Dependencies.Server {
				if dep.Required == nil || *dep.Required {
					info.Requires = append(info.Requires, name)
				}
			}
		}
		return info, nil
	}
	return jarInfo{}, errors.New("not a Paper or Spigot plugin: it has no plugin.yml")
}
