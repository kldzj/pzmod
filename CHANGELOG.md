# Changelog

All notable changes to pzmod are documented here. The format is based on
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project follows
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [3.2.1] - 2026-11-30

### Security

- Error messages no longer include the Steam API key. When a Steam request
  failed, the error quoted the request URL with the key, in terminal and
  `--json` output. If you've shared a pzmod network error, regenerate your key
  at https://steamcommunity.com/dev/apikey (#48).

### Fixed

- **Switching profile:** esc on the dashboard asks before discarding unsaved
  changes; reopening the same profile used to drop them. ctrl+c in a dialog
  opens the quit guard instead of quitting (#49).
- **Changes made outside pzmod:** saving merges with the file on disk, so
  changes the game server, an editor or another pzmod command made after pzmod
  read it are kept. If a save would overwrite one of them, nothing is written
  and pzmod names the keys. pzmod commands that write the same config wait for
  each other (#50).
- **`pzmod mods remove <workshop id>`** also removes the mods and maps only that
  item ships, as the terminal app does (#51).
- **Add sheet:** on an installed item it shows what's already on, and toasts say
  what changed (#52).

### Added

- `pzmod mods remove --item-only` removes just the `WorkshopItems` entry.
- **JSON:** `mods remove` gains `removedMods`, `removedItems` and `removedMaps`.
- Go API (`pkg/`): `serverconfig.ErrChangedOnDisk`, `ChangedOnDiskError`,
  `Config.CheckDisk`, `Config.MergeOnto`, `Config.SaveOverriding` and
  `service.RemovalDecl`.

### Changed

- `pzmod mods remove <workshop id>` looks up the item's mods on the Steam
  Workshop; without a key or a connection it writes nothing. `--item-only`
  removes just the entry offline.
- Go API: `Config.Save` on a loaded config returns `ErrChangedOnDisk` instead of
  overwriting changes made on disk.

## [3.2.0] - 2026-11-29

### Fixed

- **Build 42 mods that never loaded:** pzmod 3.0 and 3.1 wrote Build 42 `Mods=`
  entries pinned to their Workshop ID (`2392709985\tsarslib`). Since Build 42.20
  the server removes every backslash before loading, reads that as
  `2392709985tsarslib` and skips the mod. New entries are written as `\tsarslib`
  on Build 42 and plain `tsarslib` on Build 41 or when no build is set (#43).
- **Mod IDs pzmod couldn't find:** with the server's Workshop content folder
  set, mod IDs come from each mod's `mod.info`, read the way the game's loader
  reads it. Without it, the page scraper handles BBCode, any letter case and
  several keys on one line, and ignores pasted footer templates (#41, #42).
- **Validation that removed working mods:** checks are build-aware, an entry
  written in another form gets a rewrite instead of a removal, and removals and
  rewrites in the terminal app confirm with `y` only (#45).
- **Load order:** an item's own mods are added after the mods they `require=`,
  and suggestions use `require=` and leave entries that never load alone.
- **Removing an item** also removes entries written in its other forms.
- **Edits** only rewrite the `Mods=`/`WorkshopItems=`/`Map=` lines that changed.

### Added

- `pzmod mods unpin` rewrites pinned entries in place, keeping the load order
  (`--dry-run`, `--json`, backup first).
- `pzmod profile edit`, and `--workshop-path` on `validate`, `doctor`,
  `mods add`, `mods show` and the terminal app.
- `pzmod doctor` checks for pinned entries offline and reports the Workshop
  content folder, suggesting one it finds on the machine.
- `pzmod mods add` names the mod IDs and maps it wrote.
- **Terminal app:** `F` on the Validate screen fixes every pinned entry, `w`
  sets the Workshop content folder, and the Detail screen and Add sheet show
  optional and other-build IDs.
- **JSON:** `mods list` gains `pinned`; `mods add` gains `repaired`, `addMods`
  and `addMaps`; `mods show` gains `modIdsFrom`, `optionalModIds` and
  `alternateModIds`; `validate` gains `replacement`.
- `pzmod --help` and the dashboard link to the GitHub repository (#44).

### Changed

- `pzmod validate` and `pzmod doctor` fail on pinned `Mods=` entries. After
  upgrading, run `pzmod mods unpin` once (or press `F` on the Validate screen).
- IDs on disk that a Workshop page doesn't name stay off when adding an item.
- `mods show --json` `modIds` lists only the IDs added by default.
- Removed the outdated "multiplayer still disables mods" Build 42 notice.
- Go API (`pkg/`): additive, with behaviour changes listed in #43 and #45.

## [3.1.1] - 2026-07-07

### Fixed

- Mod IDs that a description copies from another mod's footer are no longer
  attributed to the item (#38).

## [3.1.0] - 2026-07-07

### Added

- Global `--json` flag: every command can print machine-readable JSON (#36).
- Headless and CI commands: `mods show`, `--dry-run` on `set`, `mods add` and
  `mods remove`, `doctor`, and shell completions (#37).

### Changed

- The core packages are importable under `pkg/` (#35).

## [3.0.1] - 2026-07-01

### Fixed

- Terminal app navigation and refresh fixes for profiles and server info (#33).
- 32-bit builds work again (#34).
- `install.sh` exits cleanly (#31).
- Dependency updates (#32).

## [3.0.0]

pzmod v3 is a ground-up rewrite. It replaces the old prompt-driven flow with a
full terminal app, adds a scriptable CLI over the same service layer, and introduces
byte-exact `servertest.ini` handling.

### Added

- **Terminal app:** a keyboard-driven Bubble Tea UI with a dashboard, installed-mods
  view, search, load-order editor, validation, backups, server info, and settings.
- **Workshop search & browse:** find mods by name and read their details in-app,
  without copying IDs from the browser.
- **Dependency auto-resolution:** required items (and their dependencies) are pulled
  in automatically; collections are expanded for their members.
- **Load-order management:** reorder mods by hand, or apply a framework-first
  suggestion that loads shared libraries ahead of the mods that need them.
- **Type-to-filter:** press `/` on any long list (installed mods, search results,
  load order) to narrow it live.
- **Dry-run validation:** flags missing dependencies, unknown mod IDs, delisted or
  banned items, duplicate IDs, ModID clashes, bad map order, and Build 42
  compatibility, with one-key fixes where possible. `pzmod validate` exits non-zero
  on errors for CI use.
- **Backups & rollback:** every save takes a timestamped, byte-exact snapshot first;
  restore any previous version in one step.
- **Multiple server profiles:** manage several servers, each with its own config
  path, build, and backups.
- **Build 41 and Build 42 awareness:** first-class support for both, including the
  Build 42 `\ModID` and `WorkshopID\ModID` reference formats (matched and validated
  by logical mod ID), plus per-profile compatibility hints.
- **Scriptable CLI:** `profile`, `validate`, `search`, `backup`, `mods`
  (`--resolve-deps`), `get`, `set`, `copy`, `api-key`, and `update`.

### Changed

- Configuration now lives under your OS config directory
  (`~/.config/pzmod`, or `%AppData%\pzmod` on Windows) instead of `~/.pzmod`.
- Inline comments in `servertest.ini` are now preserved in place, and blank-line
  structure and line endings are kept exactly; only values you change are rewritten.
- Scriptable commands accept `--file`, `--profile`, or fall back to the default
  profile (the previous `--file` behaviour still works).
- Mods and WorkshopItems are treated as independent lists (the load order and the
  download set), rather than assuming a strict 1:1 mapping.

### Migration from v2

- Your existing `~/.pzmod` Steam API key is migrated automatically on first run;
  the old file is left untouched.
- The `get`, `set`, `copy`, `api-key`, and `update` commands continue to work as
  before, so existing scripts keep running.

[3.2.1]: https://github.com/kldzj/pzmod/releases/tag/v3.2.1
[3.2.0]: https://github.com/kldzj/pzmod/releases/tag/v3.2.0
[3.1.1]: https://github.com/kldzj/pzmod/releases/tag/v3.1.1
[3.1.0]: https://github.com/kldzj/pzmod/releases/tag/v3.1.0
[3.0.1]: https://github.com/kldzj/pzmod/releases/tag/v3.0.1
[3.0.0]: https://github.com/kldzj/pzmod/releases/tag/v3.0.0
