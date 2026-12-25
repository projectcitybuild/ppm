# ppm

Paper Plugin Manager (A.K.A. PCB Plugin Manager).

A lightweight package manager for Paper and Spigot plugins. Installs from Modrinth, Hangar, SpigotMC and GitHub Releases.

![Terminal showing the ppm logo and its list of commands](ppm.png)

## Build

```sh
go build -o ppm .                                      # this machine
GOOS=linux GOARCH=amd64 go build -o dist/ppm-linux .   # a typical Linux server
```

## Use

Run it in the server's folder (the one that contains `plugins/`).

Run `ppm init --minecraft <paper or spigot version>` to create the `plugins.toml` definition file.

```sh
ppm search luckperms               # search every source
ppm add modrinth:luckperms         # add the newest compatible release
ppm add hangar:ViaVersion@5.2.1    # pin an exact version
ppm add github:EssentialsX/Essentials --asset 'EssentialsX-*.jar'
ppm install                        # install what plugins.lock says
ppm install --frozen               # same, but fail if plugins.toml disagrees
ppm update                         # update everything that isn't pinned
ppm update LuckPerms               # update one plugin
ppm update --dry-run               # only show what would change
ppm remove LuckPerms               # delete the jar, keep its config folder
```

If using version control, commit `plugins.toml` and `plugins.lock`. 

Restart the server after any changes to plugins, and do not update plugins while the server is running.

## plugins.toml

```toml
[server]
minecraft = "1.21.4"
platform = "paper"        # paper, purpur or spigot
plugins_dir = "plugins"   # optional

[plugins]
LuckPerms = { source = "modrinth", id = "luckperms" }
ViaVersion = { source = "hangar", id = "ViaVersion", version = "5.2.1" }
SomeBeta = { source = "modrinth", id = "some-beta", prerelease = true }
Essentials = { source = "github", id = "EssentialsX/Essentials", asset = "EssentialsX-*.jar" }
```

The key is the jar's name, so `LuckPerms` is installed as `LuckPerms.jar`. `ppm add` uses the name in the
plugin's own `plugin.yml`; pass `--name` to choose another.

After changing `server.minecraft`, run `ppm update`. `ppm install` keeps the versions already locked.

## Good to know

- **Your own jars are safe.** ppm only replaces or deletes jars it installed, which it records in
  `plugins/.ppm-state.json`. It warns if one of your jars duplicates a plugin it manages.
- **Every jar is checked** against the SHA-256 in `plugins.lock`, and on first download against the hash
  the source publishes, if any. Spigot publishes none, nor do older GitHub releases.
- **Spigot is best effort.** It has no download API, so ppm uses the third-party mirror Spiget. Premium and
  externally hosted plugins can't be downloaded, and only the latest version is available. Once a newer one
  is out, a locked Spigot version can only be installed on machines that still have it cached.
- **GitHub** IDs are `owner/repo`, and versions are release tags. If a release has several jars, set `asset` to a
  pattern that matches one of them; ppm lists the choices rather than guessing. GitHub doesn't say which
  Minecraft versions a jar supports, so check that yourself. Private repositories aren't supported.
- **GitHub allows 60 API requests an hour** per IP address. Set `GITHUB_TOKEN` to raise that to 5,000; the token
  is only sent to `api.github.com`. `ppm install` with a complete lock file makes no API requests.
- **Exact versions skip the Minecraft check**, because you chose them. Hangar, Spigot and GitHub plugins
  aren't checked against `platform` either.
- **Dependencies are not installed.** ppm warns when a required plugin is missing.
- **Rate limits:** requests go one at a time for simplicity, at most 4 a second for Modrinth, 2 for Hangar, and 1 for Spiget and GitHub's API.
  ppm waits when a service asks it to, and stops if the wait is over two minutes.
