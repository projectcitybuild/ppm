// Command ppm is a package manager for Paper and Spigot plugins.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"text/tabwriter"

	"ppm/internal/project"
	"ppm/internal/source"

	"github.com/spf13/cobra"
)

const version = "0.1.0"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := rootCommand().ExecuteContext(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func rootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:           "ppm",
		Short:         "A package manager for Paper and Spigot plugins",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Print(banner())
			return cmd.Usage()
		},
	}
	root.SetOut(os.Stdout)
	root.SetVersionTemplate(banner())
	root.AddCommand(initCommand(), searchCommand(), addCommand(), installCommand(), updateCommand(), removeCommand())
	return root
}

func openProject() (*project.Project, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, fmt.Errorf("finding the cache folder: %w", err)
	}
	return &project.Project{Sources: source.All(), CacheDir: filepath.Join(cache, "ppm"), Out: os.Stdout}, nil
}

func initCommand() *cobra.Command {
	var minecraft, platform string
	cmd := &cobra.Command{
		Use:     "init",
		Short:   "Create plugins.toml in the current directory",
		Example: "  ppm init --minecraft 1.21.4",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			text, err := project.NewManifest(minecraft, platform)
			if err != nil {
				return err
			}
			// O_EXCL makes this fail rather than overwrite an existing file.
			f, err := os.OpenFile(project.ManifestFile, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
			if err != nil {
				return err
			}
			_, err = f.WriteString(text)
			if err := errors.Join(err, f.Close()); err != nil {
				return err
			}
			fmt.Println("created", project.ManifestFile)
			return nil
		},
	}
	cmd.Flags().StringVar(&minecraft, "minecraft", "", "the server's Minecraft version")
	cmd.Flags().StringVar(&platform, "platform", "paper", "paper, purpur, or spigot")
	_ = cmd.MarkFlagRequired("minecraft")
	return cmd
}

func searchCommand() *cobra.Command {
	var only string
	cmd := &cobra.Command{
		Use:   "search <text>",
		Short: "Search every source for a plugin",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			names := source.Names
			if only != "" {
				if !slices.Contains(names, only) {
					return fmt.Errorf("unknown source %q: use %s", only, strings.Join(names, ", "))
				}
				names = []string{only}
			}
			sources := source.All()
			table := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(table, "PLUGIN\tNAME\tDOWNLOADS\tDESCRIPTION")
			var failures []error
			found := false
			for _, name := range names {
				results, err := sources[name].Search(cmd.Context(), strings.Join(args, " "))
				if err != nil {
					failures = append(failures, fmt.Errorf("%s: %w", name, err))
				}
				for _, r := range results {
					found = true
					popularity := fmt.Sprint(r.Downloads)
					if name == "github" {
						popularity = fmt.Sprintf("%d stars", r.Stars)
					}
					fmt.Fprintf(table, "%s:%s\t%s\t%s\t%s\n", name, r.ID, shorten(r.Name, 40), popularity, shorten(r.Description, 60))
				}
			}
			if found {
				table.Flush()
			} else if len(failures) == 0 {
				fmt.Println("no plugins found")
			}
			return errors.Join(failures...)
		},
	}
	cmd.Flags().StringVar(&only, "source", "", "search only modrinth, hangar, spigot, or github")
	return cmd
}

func addCommand() *cobra.Command {
	var name, asset string
	var prerelease bool
	cmd := &cobra.Command{
		Use:     "add <source>:<id>[@version]",
		Short:   "Add a plugin and install it",
		Example: "  ppm add modrinth:luckperms\n  ppm add hangar:ViaVersion@5.2.1\n  ppm add spigot:28140\n  ppm add github:EssentialsX/Essentials --asset 'EssentialsX-*.jar'",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			plugin, err := parseSpec(args[0])
			if err != nil {
				return err
			}
			plugin.Prerelease = prerelease
			plugin.Asset = asset
			if asset != "" && plugin.Source != "github" {
				return errors.New("--asset only works with github plugins")
			}
			p, err := openProject()
			if err != nil {
				return err
			}
			return p.Add(cmd.Context(), name, plugin)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "name to use for the jar (default: the plugin's own name)")
	cmd.Flags().BoolVar(&prerelease, "prerelease", false, "allow betas and snapshots")
	cmd.Flags().StringVar(&asset, "asset", "", "which jar to use when a GitHub release has several, such as 'Name-*.jar'")
	return cmd
}

func installCommand() *cobra.Command {
	var frozen bool
	cmd := &cobra.Command{
		Use:   "install",
		Short: "Install the exact versions in plugins.lock",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := openProject()
			if err != nil {
				return err
			}
			return p.Install(cmd.Context(), frozen)
		},
	}
	cmd.Flags().BoolVar(&frozen, "frozen", false, "fail if plugins.toml and plugins.lock disagree")
	return cmd
}

func updateCommand() *cobra.Command {
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "update [plugin...]",
		Short: "Update the named plugins, or all of them",
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := openProject()
			if err != nil {
				return err
			}
			return p.Update(cmd.Context(), args, dryRun)
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what would be updated without changing anything")
	return cmd
}

func removeCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "remove <plugin>",
		Short: "Remove a plugin's jar, keeping its config folder",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := openProject()
			if err != nil {
				return err
			}
			return p.Remove(cmd.Context(), args[0])
		},
	}
}

func parseSpec(spec string) (project.Plugin, error) {
	src, rest, _ := strings.Cut(spec, ":")
	id, version, pinned := strings.Cut(rest, "@")
	if !slices.Contains(source.Names, src) || id == "" || pinned && version == "" {
		return project.Plugin{}, fmt.Errorf("%q is not in the form source:id, such as modrinth:luckperms (try `ppm search`)", spec)
	}
	return project.Plugin{Source: src, ID: id, Version: version}, nil
}

func shorten(s string, limit int) string {
	if r := []rune(s); len(r) > limit {
		return string(r[:limit-1]) + "…"
	}
	return s
}
