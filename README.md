<div align="center">

# pzmod

**Project Zomboid dedicated-server mod manager** · _this is how you modded._

![pzmod: open a server, search the Workshop, order mods, validate, and save with a backup](docs/assets/hero.gif)

[![Release](https://img.shields.io/github/v/release/kldzj/pzmod?sort=semver)](https://github.com/kldzj/pzmod/releases)
[![Tests](https://github.com/kldzj/pzmod/actions/workflows/test.yml/badge.svg)](https://github.com/kldzj/pzmod/actions/workflows/test.yml)
[![License](https://img.shields.io/github/license/kldzj/pzmod)](LICENSE)
[![Sponsor](https://img.shields.io/github/sponsors/kldzj?logo=githubsponsors&label=sponsor)](https://github.com/sponsors/kldzj)

</div>

**pzmod** is a keyboard-driven terminal app (plus a scriptable CLI) for managing
the mods on a Project Zomboid dedicated server. It browses the Steam Workshop,
resolves dependencies, orders your mods, validates everything before you boot the
server, and keeps timestamped backups, all while preserving your
`servertest.ini` byte-for-byte.

## Features

- **Terminal app**: browse and manage everything from a fast, keyboard-driven UI
- **Workshop search & browse**: find mods and add them without copying IDs
- **Dependency auto-resolution**: pull in required items (and their deps) for you
- **Load-order management**: reorder mods and get a framework-first suggestion
- **Type-to-filter**: press `/` on any long list to filter instantly
- **Dry-run validation**: catch missing deps, unknown mod IDs, delisted items, and bad map order before launch
- **Backups & rollback**: every save snapshots the config; restore in one step
- **Multiple server profiles**: manage several configs from one place
- **Build 41 / Build 42 awareness**: per-profile build, compatibility hints, and `Mods=` entries written the way each build loads them
- **Byte-exact config edits**: comments, ordering, and line endings are preserved, and saving keeps changes made to the file outside pzmod (the server rewrites it on every start)

## Demo

Each clip is captioned with what it does. Filter a long list, get a load-order
suggestion, validate before you boot, and snapshot every save:

|  |  |
| --- | --- |
| ![filter installed mods with /](docs/assets/filter.gif) | ![suggest a load order](docs/assets/loadorder.gif) |
| ![validate before you boot](docs/assets/validate.gif) | ![automatic backups](docs/assets/backups.gif) |

## Install

### Linux & macOS

```bash
curl -fsSL https://pzmod.dev/install.sh | bash
```

Installs the latest release to `/usr/local/bin` (Intel and Apple Silicon), with the
download checksum-verified. Pass a custom path with `| bash -s -- ~/.local/bin/pzmod`.

Prefer to read the script first?

```bash
curl -fsSL https://pzmod.dev/install.sh -o install.sh
less install.sh
bash install.sh        # optional: bash install.sh ~/.local/bin/pzmod
```

### Windows (PowerShell)

```powershell
irm https://pzmod.dev/install.ps1 | iex
```

Installs to `%LOCALAPPDATA%\pzmod` and adds it to your user PATH.

### Docker

A minimal multi-arch image (amd64/arm64) is published to the GitHub Container Registry:

```bash
docker run --rm -it \
  -e PZMOD_STEAM_KEY=<key> \
  -v "$PWD:/data" \
  ghcr.io/kldzj/pzmod --file /data/servertest.ini validate
```

Pass your Steam key with `PZMOD_STEAM_KEY` and mount your config in. Add
`-v pzmod:/config` to persist profiles and backups across runs.

### Manual

Download a binary from the [releases page](https://github.com/kldzj/pzmod/releases).

## Usage

```bash
# Launch the interactive terminal app (profile picker)
pzmod

# Open a specific config directly
pzmod --file path/to/servertest.ini

# Scriptable subcommands (use --file or --profile, or the default profile)
pzmod profile add --name "My Server" --file path/to/servertest.ini --build b41
pzmod profile edit --workshop-path ~/pzserver/steamapps/workshop/content/108600
pzmod set name "My Server"
pzmod get list
pzmod search hydrocraft
pzmod mods add 2392709985 --resolve-deps
pzmod mods show 2392709985 # print resolved details without adding
pzmod mods add 2392709985 --dry-run # preview what would be added, write nothing
pzmod mods remove 2392709985 # remove an item with the mods and maps only it ships
pzmod mods unpin            # rewrite workshop\id entries, which Build 42.20 cannot load
pzmod validate              # exits non-zero on errors (CI-friendly)
pzmod doctor # one-shot health check (key, config, build, validation)
pzmod backup list

# Add --json to any command for machine-readable output
pzmod mods list --json | jq '.mods'
```

Run `pzmod --help` for the full command list.

With `--json`, any command prints its result as JSON on stdout; errors print
as `{"error":"..."}` to stderr and the exit code is preserved, so scripts can
read stdout and gate on the exit code.

## Shell completions

pzmod ships completions for bash, zsh, fish, and PowerShell. Print the script for
your shell and source it (see `pzmod completion <shell> --help` for install paths):

```bash
# bash (current shell)
source <(pzmod completion bash)

# zsh (add to a dir on $fpath, then restart the shell)
pzmod completion zsh > "${fpath[1]}/_pzmod"
```

Completions are context-aware: `--profile` completes your profile names,
`mods remove`/`mods show` complete installed IDs, and `get`/`set` complete the
known config keys.

## Requirements

- A Steam Web API key ([get one here](https://steamcommunity.com/dev/apikey))
- A Project Zomboid server install (or at least a `servertest.ini`)

## Support

pzmod is free and open source. If it saves you time running your server,
please consider [**sponsoring its development on GitHub**](https://github.com/sponsors/kldzj).
It directly funds new features and maintenance. ♥

## Mod IDs from mod.info

The game loads each mod by the `id=` in its `mod.info` file; the "Mod ID:" line
on a Workshop page is only a convention, and some pages leave it out or bury it
in formatting. Point pzmod at the server's Workshop content folder (where the
server downloads mods, usually `.../steamapps/workshop/content/108600`) and it
reads the IDs from `mod.info` instead, the way your build's loader does. Missing
or garbled page footers then stop causing false warnings, and Build 42
`require=` lines improve the load-order suggestion.

```bash
pzmod profile edit --workshop-path ~/pzserver/steamapps/workshop/content/108600
pzmod validate --file servertest.ini --workshop-path /srv/pz/steamapps/workshop/content/108600
```

IDs on disk that the page doesn't name (test or alternative versions an item
ships alongside its main mod) are listed as optional and stay off when you add
the item. A folder that doesn't exist yet can be saved, since a new server
creates it on its first mod download; `pzmod validate` reports it until then.

In the terminal app, press `w` on the Validate screen. `pzmod doctor` reports
whether the folder is set and suggests one it finds on this machine.

## Build 42 mod entries

Since Build 42.20 the server removes every backslash from `Mods=` before it
loads anything. An entry pinned to a Workshop ID, like `2392709985\tsarslib`,
is read as `2392709985tsarslib` and never loads. pzmod 3.0 and 3.1 wrote that
form on Build 42 profiles. pzmod now writes `\tsarslib` for Build 42 (the form
servers expected before 42.20, and still load), plain `tsarslib` for Build 41 or
when no build is set, and `pzmod validate` reports any pinned entry as an error.

To fix an existing config, run `pzmod mods unpin` (it takes a backup first and
keeps your load order), or press `F` on the Validate screen of the terminal app.

## Upgrading from v2

Config now lives in `~/.config/pzmod` (`%AppData%\pzmod` on Windows). Your
existing `~/.pzmod` API key is migrated automatically on first run. The old
`--file` flag and the `get`/`set`/`copy`/`api-key`/`update` commands still work
as before.
