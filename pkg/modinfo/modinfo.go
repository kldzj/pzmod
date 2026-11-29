// Package modinfo reads mod.info files from a downloaded Workshop content
// folder (<root>/<workshopID>/mods/<modName>/...). The game loads mods by the
// id= in those files, so they are the ground truth for which mod IDs an item
// provides and what each mod requires. It is absent-safe: when the folder
// doesn't exist, a Provider simply returns nothing, so the tool works whether
// or not it runs on the same machine as the server.
package modinfo

import (
	"bufio"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/kldzj/pzmod/pkg/domain"
)

// ModInfo is the subset of a mod.info file pzmod uses.
type ModInfo struct {
	ID      string   // the "id=" field (or "name=" when id is absent), used in Mods=
	Name    string   // human-friendly name
	Require []string // logical mod IDs this mod requires (must load first)
	ItemID  string   // the Workshop item the file was found under
}

// Provider resolves mod.info data for installed mods.
type Provider interface {
	// Lookup returns mod.info for the given mod IDs found under the content
	// root, keyed by mod ID. Missing mods are simply absent from the map.
	Lookup(modIDs []string) map[string]ModInfo
}

// ItemSource is implemented by providers that can list one Workshop item's
// mods directly, which reads only that item's folder.
type ItemSource interface {
	// ModsOfItem returns the mods the game would load from the item, in a
	// stable order, or nothing when the item is not downloaded there.
	ModsOfItem(itemID string) []ModInfo
	// HasItem reports whether the item is downloaded there at all, which
	// tells "not downloaded" apart from "downloaded, but nothing this build
	// would load".
	HasItem(itemID string) bool
	// FoldersOfItem describes each of the item's mod folders: the file each
	// build reads, and every ID any of its mod.info files declares.
	FoldersOfItem(itemID string) []ModFolder
}

// ModFolder is one mods/<name> folder of a downloaded item.
type ModFolder struct {
	Name       string   // the folder name under mods/
	B41        *ModInfo // mods/<name>/mod.info, the file Build 41 reads
	B42        *ModInfo // the file Build 42 reads (newest version folder, else common/)
	B42Version string   // the version folder B42 comes from ("42.16"), "" when it is common/
	Declared   []string // every id= in the folder's mod.info files, whichever build reads them
	// Older lists IDs declared only in version folders older than
	// B42Version: what a Build 42 server that hasn't caught up may still load.
	Older []string
}

// For returns the file loader reads from the folder: Build 41's or Build
// 42's, and for AnyLoader Build 42's when there is one, else Build 41's.
func (f ModFolder) For(loader Loader) *ModInfo {
	switch loader {
	case B41Loader:
		return f.B41
	case B42Loader:
		return f.B42
	default:
		if f.B42 != nil {
			return f.B42
		}
		return f.B41
	}
}

// Loader selects which mod.info a mod folder contributes, following the game.
type Loader int

const (
	// AnyLoader is for a profile whose build is not known: each mod folder
	// contributes its Build 42 choice, or its Build 41 file when it has no
	// Build 42 one. (The two can declare different IDs; only one is real on
	// a given server, and Build 42 is the current line.)
	AnyLoader Loader = iota
	// B41Loader reads mods/<name>/mod.info.
	B41Loader
	// B42Loader reads mods/<name>/<newest version folder>/mod.info, falling
	// back to mods/<name>/common/mod.info, as Build 42.20 does
	// (ZomboidFileSystem.getModVersionDirName, ChooseGameInfo.readModInfoAux).
	// The root mod.info is never read. Version folders are "42", "42.13" and
	// so on; the game also skips folders newer than itself, which pzmod cannot
	// know, so the newest folder is taken.
	B42Loader
)

// DiskProvider reads mod.info files under a Workshop content root.
type DiskProvider struct {
	Root   string
	Loader Loader
}

// NewProvider returns a Provider for root that takes both builds' choices
// (AnyLoader). An empty root yields a no-op provider so callers need not branch.
func NewProvider(root string) Provider { return NewProviderFor(root, AnyLoader) }

// NewProviderFor returns a Provider for root that picks mod.info files the way
// loader's build does. An empty root yields a no-op provider.
func NewProviderFor(root string, loader Loader) Provider {
	if strings.TrimSpace(root) == "" {
		return nopProvider{}
	}
	return &DiskProvider{Root: root, Loader: loader}
}

type nopProvider struct{}

func (nopProvider) Lookup([]string) map[string]ModInfo { return map[string]ModInfo{} }
func (nopProvider) ModsOfItem(string) []ModInfo        { return nil }
func (nopProvider) HasItem(string) bool                { return false }
func (nopProvider) FoldersOfItem(string) []ModFolder   { return nil }

// Lookup scans every item under the content root and returns the mod.info of
// those whose id is among the requested mod IDs.
func (p *DiskProvider) Lookup(modIDs []string) map[string]ModInfo {
	want := make(map[string]bool, len(modIDs))
	for _, id := range modIDs {
		want[id] = true
	}
	out := make(map[string]ModInfo)
	entries, err := os.ReadDir(p.Root)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if strings.Trim(e.Name(), "0123456789") != "" || !isDir(filepath.Join(p.Root, e.Name())) {
			continue // Workshop item folders are named by their numeric ID
		}
		for _, mi := range p.ModsOfItem(e.Name()) {
			if _, dup := out[mi.ID]; want[mi.ID] && !dup {
				out[mi.ID] = mi
			}
		}
	}
	return out
}

// ModsOfItem lists the mods the game would load from one Workshop item: the
// file p.Loader picks from each mod folder (see FoldersOfItem). IDs are
// deduplicated, first one wins.
func (p *DiskProvider) ModsOfItem(itemID string) []ModInfo {
	var out []ModInfo
	seen := map[string]bool{}
	for _, f := range p.FoldersOfItem(itemID) {
		if mi := f.For(p.Loader); mi != nil && !seen[mi.ID] {
			seen[mi.ID] = true
			out = append(out, *mi)
		}
	}
	return out
}

// FoldersOfItem describes the item's mod folders, those in its mods/ folder,
// in name order. (The game reads only <item>/mods for installed items; the
// Contents/mods layout belongs to uploads being prepared.)
func (p *DiskProvider) FoldersOfItem(itemID string) []ModFolder {
	if !p.HasItem(itemID) {
		return nil
	}
	modsDir := filepath.Join(p.Root, itemID, "mods")
	entries, err := os.ReadDir(modsDir)
	if err != nil {
		return nil
	}
	var out []ModFolder
	for _, e := range entries { // os.ReadDir returns entries sorted by name
		dir := filepath.Join(modsDir, e.Name())
		if !isDir(dir) {
			continue
		}
		files := readFolder(dir, itemID)
		f := ModFolder{Name: e.Name(), B41: files[""]}
		if version, ok := b42Pick(dir, files); ok {
			f.B42, f.B42Version = files[version], version
			if version == "common" {
				f.B42Version = ""
			}
		}
		f.Declared = declared(files)
		f.Older = older(files, f)
		if f.B41 != nil || f.B42 != nil || len(f.Declared) > 0 {
			out = append(out, f)
		}
	}
	return out
}

// readFolder parses a mod folder's mod.info files once: its own (key "") and
// those one level down (version folders, common/), keyed by subfolder.
func readFolder(dir, itemID string) map[string]*ModInfo {
	files := map[string]*ModInfo{}
	add := func(key, path string) {
		if !isFile(path) {
			return
		}
		if mi, ok := parseFile(path); ok {
			mi.ItemID = itemID
			files[key] = &mi
		}
	}
	add("", filepath.Join(dir, "mod.info"))
	if subs, err := os.ReadDir(dir); err == nil {
		for _, sub := range subs {
			add(sub.Name(), filepath.Join(dir, sub.Name(), "mod.info"))
		}
	}
	return files
}

// b42Pick returns the key of the file Build 42 reads, per
// ZomboidFileSystem.getModVersionDirName and ChooseGameInfo.readModInfoAux:
// the newest version-named subfolder (checked for a mod.info only after it is
// chosen), else "common".
func b42Pick(dir string, files map[string]*ModInfo) (string, bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false
	}
	best, bestV := "", [2]int{-1, -1}
	for _, e := range entries {
		if v, ok := versionFolder(e.Name()); ok && isDir(filepath.Join(dir, e.Name())) && newer(v, bestV) {
			best, bestV = e.Name(), v
		}
	}
	if best != "" && files[best] != nil {
		return best, true
	}
	if files["common"] != nil {
		return "common", true
	}
	return "", false
}

// declared returns every ID a mod folder's mod.info files declare, the
// folder's own first, then its subfolders' in name order.
func declared(files map[string]*ModInfo) []string {
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	sort.Strings(keys) // "" sorts first
	var ids []string
	for _, k := range keys {
		ids = append(ids, files[k].ID)
	}
	return domain.Dedupe(ids)
}

// older returns the IDs declared only in version folders older than the one
// Build 42 reads (none when it reads common/ or nothing).
func older(files map[string]*ModInfo, f ModFolder) []string {
	pickedV, ok := versionFolder(f.B42Version)
	if !ok {
		return nil
	}
	known := map[string]bool{}
	for _, mi := range []*ModInfo{f.B41, f.B42, files["common"]} {
		if mi != nil {
			known[mi.ID] = true
		}
	}
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []string
	for _, k := range keys {
		if v, ok := versionFolder(k); ok && newer(pickedV, v) && !known[files[k].ID] {
			known[files[k].ID] = true
			out = append(out, files[k].ID)
		}
	}
	return out
}

// HasItem reports whether the item's folder exists under the root.
func (p *DiskProvider) HasItem(itemID string) bool {
	if itemID == "" || strings.ContainsAny(itemID, `/\`) || itemID == "." || itemID == ".." {
		return false
	}
	return isDir(filepath.Join(p.Root, itemID))
}

func newer(a, b [2]int) bool { return a[0] > b[0] || (a[0] == b[0] && a[1] > b[1]) }

// versionFolder parses a Build 42 version folder name ("42", "42.13", even
// "42.13.1") into major and minor. Folders below 42 and other names are not
// version folders.
func versionFolder(name string) ([2]int, bool) {
	parts := strings.Split(name, ".")
	major, err := strconv.Atoi(parts[0])
	if err != nil || major < 42 {
		return [2]int{}, false
	}
	minor := 0
	if len(parts) > 1 {
		if minor, err = strconv.Atoi(parts[1]); err != nil {
			return [2]int{}, false
		}
	}
	return [2]int{major, minor}, true
}

// isFile and isDir follow symlinks, since content folders on another disk or
// in a container are often linked in.
func isFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular()
}

func isDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

func parseFile(path string) (ModInfo, bool) {
	f, err := os.Open(path)
	if err != nil {
		return ModInfo{}, false
	}
	defer f.Close()

	var mi ModInfo
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		key, val, ok := splitKV(scanner.Text())
		if !ok {
			continue
		}
		switch strings.ToLower(key) {
		case "id":
			mi.ID = val
		case "name":
			mi.Name = val
			if mi.ID == "" {
				mi.ID = val // PZ uses the name field as the load ID when id is absent
			}
		case "require":
			// Build 42 writes requirements in Mods= form ("\Foo"), separated
			// by "," (sometimes ";"); keep the logical IDs.
			for _, r := range strings.FieldsFunc(val, func(c rune) bool { return c == ',' || c == ';' }) {
				if id := domain.ModID(r); id != "" {
					mi.Require = append(mi.Require, id)
				}
			}
		}
	}
	if mi.ID == "" {
		return ModInfo{}, false
	}
	return mi, true
}

func splitKV(line string) (key, val string, ok bool) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", "", false
	}
	i := strings.IndexByte(line, '=')
	if i < 0 {
		return "", "", false
	}
	return strings.TrimSpace(line[:i]), strings.TrimSpace(line[i+1:]), true
}

// CandidateRoots returns the Workshop content folders for Project Zomboid
// (app 108600) that exist in the usual Steam and SteamCMD locations on this
// machine, deduplicated by their real path. pzmod never uses them on its
// own: a server may live elsewhere, so callers only suggest them.
func CandidateRoots() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	rel := filepath.Join("steamapps", "workshop", "content", "108600")
	server := filepath.Join("steamapps", "common", "Project Zomboid Dedicated Server")
	var bases []string
	// Steam client libraries, and the dedicated server installed through them
	// (it downloads mods into its own install folder).
	for _, lib := range []string{
		filepath.Join(home, ".steam", "steam"),
		filepath.Join(home, ".local", "share", "Steam"),
		filepath.Join(home, ".var", "app", "com.valvesoftware.Steam", ".local", "share", "Steam"),
		filepath.Join(home, "Library", "Application Support", "Steam"),
		`C:\Program Files (x86)\Steam`,
		`C:\Program Files\Steam`,
	} {
		bases = append(bases, filepath.Join(lib, server), lib)
	}
	// SteamCMD installs (force_install_dir) in the places guides use.
	bases = append(bases,
		filepath.Join(home, "pzserver"),
		filepath.Join(home, "Steam"),
		filepath.Join(home, "steamcmd"),
		"/opt/pzserver",
		"/srv/pzserver",
	)
	var out []string
	seen := map[string]bool{}
	for _, b := range bases {
		dir := filepath.Join(b, rel)
		real, err := filepath.EvalSymlinks(dir)
		if err != nil || seen[real] {
			continue
		}
		if fi, err := os.Stat(real); err == nil && fi.IsDir() {
			seen[real] = true
			out = append(out, dir)
		}
	}
	return out
}

// CountItems reports how many of the given Workshop item IDs have a folder
// under root.
func CountItems(root string, itemIDs []string) int {
	p := &DiskProvider{Root: root}
	n := 0
	for _, id := range itemIDs {
		if p.HasItem(id) {
			n++
		}
	}
	return n
}
