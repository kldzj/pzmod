// Package service orchestrates the domain logic over injected adapters (Steam
// API, on-disk store, optional mod.info provider). Services are stateless and
// return plain result/plan structs: they never print and never prompt, so the
// same calls power both the CLI and the TUI.
package service

import (
	"context"
	"os"
	"time"

	"github.com/kldzj/pzmod/pkg/build"
	"github.com/kldzj/pzmod/pkg/modinfo"
	"github.com/kldzj/pzmod/pkg/steam"
	"github.com/kldzj/pzmod/pkg/store"
)

// Services is the dependency-injected aggregate the presentation layers use.
type Services struct {
	Steam steam.API
	Store *store.Store

	// ModInfoOverride, when set, is used instead of building a provider from a
	// profile's WorkshopContentPath (tests inject a fake here).
	ModInfoOverride modinfo.Provider

	// ContentPath is the Workshop content folder of the server being edited
	// (.../steamapps/workshop/content/108600), and Build its game build. When
	// ContentPath is set, every item these services fetch carries the mod IDs
	// its mod.info files declare (steam.WorkshopItem.LocalMods), read the
	// way Build's loader picks them. The game loads mods by those IDs, so they
	// beat the Workshop page's footer. Empty means pages only.
	ContentPath string
	Build       build.Build

	// Now is the clock used for backup notes/timestamps.
	Now func() time.Time
}

// New constructs a Services aggregate.
func New(steamAPI steam.API, st *store.Store) *Services {
	return &Services{Steam: steamAPI, Store: st, Now: time.Now}
}

// providerFor returns the mod.info provider for a profile (or the test
// override). ContentPath, when set, wins over the profile's own path, so a
// one-off --workshop-path applies everywhere.
func (s *Services) providerFor(p store.Profile) modinfo.Provider {
	if s.ModInfoOverride != nil {
		return s.ModInfoOverride
	}
	path := s.ContentPath
	if path == "" {
		path = p.WorkshopContentPath
	}
	return modinfo.NewProviderFor(path, loaderFor(build.Parse(p.Build)))
}

// loaderFor maps a game build to the mod.info selection rule it uses.
func loaderFor(b build.Build) modinfo.Loader {
	switch b {
	case build.B42:
		return modinfo.B42Loader
	case build.B41:
		return modinfo.B41Loader
	default:
		return modinfo.AnyLoader
	}
}

// fetch gets Workshop items and attaches what their mod.info files declare
// under ContentPath (see fetchFrom).
func (s *Services) fetch(ctx context.Context, ids []string, b build.Build) ([]steam.WorkshopItem, []string, error) {
	return s.fetchFrom(ctx, ids, s.ContentPath, b)
}

// fetchFrom gets Workshop items and, when root is an existing folder (or a
// test override is set), attaches the mod IDs their mod.info files declare
// there, read the way b's loader picks them, plus whether each item is
// downloaded there at all. Items are copied, so whatever the Steam client
// caches is never changed. A root that doesn't exist (mistyped, unmounted) is
// treated as unset, so findings don't claim every item is "not downloaded".
func (s *Services) fetchFrom(ctx context.Context, ids []string, root string, b build.Build) ([]steam.WorkshopItem, []string, error) {
	items, missing, err := s.Steam.GetDetails(ctx, ids)
	if err != nil {
		return items, missing, err
	}
	var src modinfo.ItemSource
	switch {
	case s.ModInfoOverride != nil:
		src, _ = s.ModInfoOverride.(modinfo.ItemSource)
	case root != "" && isDir(root):
		src, _ = modinfo.NewProviderFor(root, loaderFor(b)).(modinfo.ItemSource)
	}
	if src == nil {
		return items, missing, nil
	}
	out := make([]steam.WorkshopItem, len(items))
	for i, it := range items {
		it.LocalChecked, it.LocalFound = true, src.HasItem(it.PublishedFileID)
		it.LocalMods = localMods(src.FoldersOfItem(it.PublishedFileID), b)
		out[i] = it
	}
	return out, missing, nil
}

// localMods turns an item's mod folders into what b's server loads from each:
// Build 42's file, Build 41's file, or for an unknown build Build 42's file
// with Build 41's ID as an alternative when the two disagree.
func localMods(folders []modinfo.ModFolder, b build.Build) []steam.LocalMod {
	var out []steam.LocalMod
	for _, f := range folders {
		m := steam.LocalMod{Declared: f.Declared, B42Version: f.B42Version}
		if f.B41 != nil {
			m.B41ID = f.B41.ID
		}
		if f.B42 != nil {
			m.B42ID = f.B42.ID
		}
		if mi := f.For(loaderFor(b)); mi != nil {
			m.ID, m.Requires = mi.ID, mi.Require
		}
		// Older version folders only matter to a build that reads them.
		if b == build.B42 || (b == build.Unknown && f.B42 != nil && m.ID == f.B42.ID) {
			m.Older = f.Older
		}
		if b == build.Unknown && f.B42 != nil && f.B41 != nil && f.B41.ID != f.B42.ID {
			m.AltID = f.B41.ID
		}
		out = append(out, m)
	}
	return out
}

func isDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

// Search runs a Workshop search.
func (s *Services) Search(ctx context.Context, q steam.Query) (steam.Page, error) {
	return s.Steam.QueryFiles(ctx, q)
}

// Details fetches Workshop items by ID (for browse/detail views), with the mod
// IDs from their mod.info files when a content folder is set (see fetch).
func (s *Services) Details(ctx context.Context, ids []string) ([]steam.WorkshopItem, []string, error) {
	return s.fetch(ctx, ids, s.Build)
}

// SnapshotProfile backs up a profile's config file and prunes to its retention.
func (s *Services) SnapshotProfile(p store.Profile, note, kind string) (store.BackupEntry, error) {
	entry, err := s.Store.Snapshot(p.ID, p.IniPath, note, kind)
	if err != nil {
		return store.BackupEntry{}, err
	}
	keep := p.BackupRetention
	if keep <= 0 {
		keep = store.DefaultBackupRetention
	}
	if err := s.Store.Prune(p.ID, keep); err != nil {
		return entry, err
	}
	return entry, nil
}
