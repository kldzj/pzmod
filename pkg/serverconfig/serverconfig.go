// Package serverconfig is the Project Zomboid-aware wrapper over a byte-exact
// ini.Document. It exposes typed accessors for the mod lists and common server
// info while leaving all formatting fidelity to the underlying document.
package serverconfig

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/kldzj/pzmod/pkg/domain"
	"github.com/kldzj/pzmod/pkg/ini"
)

// Config wraps an ini.Document with PZ semantics and a backing file path.
type Config struct {
	doc  *ini.Document
	base *ini.Document // the file as loaded or last saved (nil: unknown); doc's edits are relative to it
	path string
}

// Load reads and parses the servertest.ini at path. The config remembers what
// it read, so Save can keep changes made to the file in the meantime.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c := FromBytes(path, data)
	c.base = ini.Parse(data)
	return c, nil
}

// FromBytes parses raw bytes, associating the given path (which need not
// exist). It doesn't know what is on disk at path, so its first Save writes
// it as is; later saves merge like a loaded config's.
func FromBytes(path string, data []byte) *Config {
	return &Config{doc: ini.Parse(data), path: path}
}

// Path returns the backing file path.
func (c *Config) Path() string { return c.path }

// Document exposes the underlying document (e.g. to render a diff).
func (c *Config) Document() *ini.Document { return c.doc }

// Get returns a raw key value and whether it was present.
func (c *Config) Get(key string) (string, bool) { return c.doc.Get(key) }

// GetOr returns a raw key value or def.
func (c *Config) GetOr(key, def string) string { return c.doc.GetOr(key, def) }

// Set writes a raw key value.
func (c *Config) Set(key, value string) { c.doc.Set(key, value) }

// Bytes renders the config to bytes.
func (c *Config) Bytes() []byte { return c.doc.Bytes() }

// String renders the config to a string.
func (c *Config) String() string { return c.doc.String() }

// HasUnsavedChanges reports in-memory edits not yet persisted.
func (c *Config) HasUnsavedChanges() bool { return c.doc.HasUnsavedChanges() }

// ErrChangedOnDisk is matched (errors.Is) by the error Save returns when the
// file changed on disk in a way it can't merge with this config's edits.
var ErrChangedOnDisk = errors.New("changed on disk")

// ChangedOnDiskError is returned by Save when the file changed on disk since
// the config was loaded or last saved, and saving would overwrite some of
// those changes: keys changed in both places to different values, and keys
// gone from the file. Nothing was written.
type ChangedOnDiskError struct {
	Path string
	Keys []string // every such key, in this config's key order
	// Missing are the Keys gone from the file. The game server drops settings
	// it doesn't know when it rewrites the file, and a file cut short (a write
	// that failed partway) loses them too.
	Missing []string
}

func (e *ChangedOnDiskError) Error() string {
	msg := filepath.Base(e.Path) + " changed on disk after it was read"
	var changed []string
	for _, k := range e.Keys {
		if !slices.Contains(e.Missing, k) {
			changed = append(changed, k)
		}
	}
	if len(e.Missing) > 0 {
		verb := "are"
		if len(e.Missing) == 1 {
			verb = "is"
		}
		msg += ", and " + keyList(e.Missing) + " that it had " + verb +
			" no longer in it (the game server drops settings it doesn't know, and a file cut short loses them too)"
	}
	if len(changed) > 0 {
		msg += ", and saving would overwrite changes made there to " + keyList(changed)
	}
	return msg + ", so nothing was written"
}

// keyList names keys for a message, at most five of them.
func keyList(keys []string) string {
	if len(keys) <= 5 {
		return strings.Join(keys, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(keys[:5], ", "), len(keys)-5)
}

// Is makes errors.Is(err, ErrChangedOnDisk) match.
func (e *ChangedOnDiskError) Is(target error) bool { return target == ErrChangedOnDisk }

// Save writes the config to its path and makes the written file the new clean
// baseline.
//
// If the file changed on disk since the config was loaded or last saved (the
// game server rewrites servertest.ini on every start; an editor or another
// pzmod command may have saved it), the two are merged per key: the file keeps
// its own changes and gets this config's edits. A key whose on-disk change the
// save would overwrite (changed in both places to different values, or gone
// from the file, as in a file cut short) is a conflict: Save writes nothing and
// returns a *ChangedOnDiskError naming the keys. SaveOverriding resolves them.
// After a merged save the config holds the merged document, so a Document
// taken from it earlier is out of date.
func (c *Config) Save() error { return c.save(nil) }

// SaveOverriding is Save, with conflicts on the given keys resolved to this
// config's value. Conflicts on other keys still refuse the save.
func (c *Config) SaveOverriding(keys ...string) error { return c.save(keys) }

// CheckDisk reads the file and returns the *ChangedOnDiskError that Save (or
// SaveOverriding(override...)) would return now, or nil, without writing. Use
// it to refuse before work that should only happen when the save will go
// through, such as taking a backup.
func (c *Config) CheckDisk(override ...string) error {
	disk, err := os.ReadFile(c.path)
	if err != nil || c.base == nil {
		return nil // Save writes it as is
	}
	_, err = c.mergeChecked(disk, override)
	return err
}

func (c *Config) save(override []string) error {
	disk, err := os.ReadFile(c.path)
	switch {
	case errors.Is(err, fs.ErrNotExist) || c.base == nil:
		return c.write(c.doc) // gone, or never read: write it as is
	case err != nil:
		return err
	case bytes.Equal(disk, c.base.Bytes()):
		return c.write(c.doc) // unchanged on disk: this config's exact bytes
	}
	merged, err := c.mergeChecked(disk, override)
	if err != nil {
		return err
	}
	return c.write(merged.doc)
}

// mergeChecked is MergeOnto, failing with a *ChangedOnDiskError when a
// conflict isn't in override.
func (c *Config) mergeChecked(disk []byte, override []string) (*Config, error) {
	merged, conflicts := c.MergeOnto(disk)
	onDisk := ini.Parse(disk)
	e := &ChangedOnDiskError{Path: c.path}
	for _, k := range conflicts {
		if slices.Contains(override, k) {
			continue
		}
		e.Keys = append(e.Keys, k)
		if !onDisk.Has(k) {
			e.Missing = append(e.Missing, k)
		}
	}
	if len(e.Keys) > 0 {
		return nil, e
	}
	return merged, nil
}

func (c *Config) write(doc *ini.Document) error {
	data := doc.Bytes()
	if err := os.WriteFile(c.path, data, 0644); err != nil {
		return err
	}
	doc.MarkSaved()
	c.doc, c.base = doc, ini.Parse(data)
	return nil
}

// MergeOnto returns what Save would write if the file's bytes on disk were
// disk: disk with this config's edits applied (to the keys this config changed,
// so the rest of disk stays byte for byte), and the conflicts: keys whose
// on-disk change the save would overwrite, either changed there too to a
// different value or gone from disk. In the result the conflicts take this
// config's value. When disk is what the config was loaded from (or the config
// never read the file), the result is this config. The config is not changed.
func (c *Config) MergeOnto(disk []byte) (merged *Config, conflicts []string) {
	merged = &Config{doc: ini.Parse(disk), base: ini.Parse(disk), path: c.path}
	if c.base == nil || bytes.Equal(disk, c.base.Bytes()) {
		merged.doc = ini.Parse(c.doc.Bytes())
		return merged, nil
	}
	changed := c.changedKeys()
	for _, k := range changed {
		mine, _ := c.doc.Get(k)
		was, hadWas := c.base.Get(k)
		now, hasNow := merged.doc.Get(k)
		if hasNow && now == mine {
			continue // already what this config wants
		}
		if hasNow != hadWas || now != was {
			conflicts = append(conflicts, k)
		}
		merged.doc.Set(k, mine)
	}
	// Keys gone from disk that this config didn't touch: dropping them is
	// what the file now says, but a file cut short says the same, so ask.
	for _, k := range entryKeys(c.base) {
		if merged.doc.Has(k) || slices.Contains(changed, k) {
			continue
		}
		v, _ := c.doc.Get(k)
		conflicts = append(conflicts, k)
		merged.doc.Set(k, v)
	}
	return merged, conflicts
}

// entryKeys lists a document's keys in order, once each.
func entryKeys(d *ini.Document) []string {
	var keys []string
	seen := map[string]bool{}
	for _, l := range d.Lines() {
		if k := l.Key(); l.Kind == ini.KindEntry && !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	return keys
}

// changedKeys lists, in document order, the keys whose value differs from the
// baseline (including keys this config added).
func (c *Config) changedKeys() []string {
	var keys []string
	for _, k := range entryKeys(c.doc) {
		now, _ := c.doc.Get(k)
		if was, ok := c.base.Get(k); !ok || was != now {
			keys = append(keys, k)
		}
	}
	return keys
}

// SaveTo writes the config to path (0644). Writing to the backing path is a
// Save; any other path gets a copy and leaves the config's state alone.
func (c *Config) SaveTo(path string) error {
	if path == c.path {
		return c.Save()
	}
	return os.WriteFile(path, c.doc.Bytes(), 0644)
}

// --- Mod lists ---------------------------------------------------------------

// Mods returns the load-order list. Values are ';'-separated and may contain
// stray ','-separated groups; both are split, trimmed, and deduped.
func (c *Config) Mods() []string {
	return splitFixed(c.doc.GetOr(KeyMods, ""))
}

// WorkshopItems returns the download set, parsed like Mods.
func (c *Config) WorkshopItems() []string {
	return splitFixed(c.doc.GetOr(KeyWorkshop, ""))
}

// Maps returns the Map= folders. Only ';' separates them: commas are part of
// map names (e.g. "Muldraugh, KY").
func (c *Config) Maps() []string {
	return splitMaps(c.doc.GetOr(KeyMap, ""))
}

// SetMods replaces the load order (deduped by mod ref, ';'-joined).
func (c *Config) SetMods(mods []string) {
	c.doc.Set(KeyMods, strings.Join(domain.DedupeMods(mods), listSep))
}

// SetWorkshopItems replaces the download set.
func (c *Config) SetWorkshopItems(ids []string) {
	c.doc.Set(KeyWorkshop, strings.Join(domain.Dedupe(ids), listSep))
}

// SetMaps replaces the Map= value.
func (c *Config) SetMaps(maps []string) {
	c.doc.Set(KeyMap, strings.Join(domain.Dedupe(maps), listSep))
}

// ServerMods extracts the three lists as a domain value.
func (c *Config) ServerMods() domain.ServerMods {
	return domain.ServerMods{
		Mods:          c.Mods(),
		WorkshopItems: c.WorkshopItems(),
		Maps:          c.Maps(),
	}
}

// ApplyServerMods writes the three lists back to the document.
//
// Only lists that actually change are written, so an edit to one list leaves
// the others byte-for-byte as they were (separators, spacing, comments) and
// never adds a key the file did not have.
func (c *Config) ApplyServerMods(m domain.ServerMods) {
	if !slices.Equal(domain.Dedupe(m.Mods), c.Mods()) { // compared the way Mods() reads them
		c.SetMods(m.Mods)
	}
	if !slices.Equal(domain.Dedupe(m.WorkshopItems), c.WorkshopItems()) {
		c.SetWorkshopItems(m.WorkshopItems)
	}
	if !slices.Equal(domain.Dedupe(m.Maps), c.Maps()) {
		c.SetMaps(m.Maps)
	}
}

// --- Server info -------------------------------------------------------------

// Name returns the public server name.
func (c *Config) Name() string { return c.doc.GetOr(KeyName, "") }

// SetName sets the public server name.
func (c *Config) SetName(v string) { c.doc.Set(KeyName, v) }

// Description returns the public description (raw, with PZ's <LINE> tokens).
func (c *Config) Description() string { return c.doc.GetOr(KeyDescription, "") }

// SetDescription sets the public description (raw).
func (c *Config) SetDescription(v string) { c.doc.Set(KeyDescription, v) }

// Public reports whether the server is listed publicly.
func (c *Config) Public() bool { return c.doc.GetOr(KeyPublic, "false") == "true" }

// SetPublic sets the public-listing flag.
func (c *Config) SetPublic(v bool) {
	if v {
		c.doc.Set(KeyPublic, "true")
	} else {
		c.doc.Set(KeyPublic, "false")
	}
}

// Password returns the server password.
func (c *Config) Password() string { return c.doc.GetOr(KeyPassword, "") }

// SetPassword sets the server password.
func (c *Config) SetPassword(v string) { c.doc.Set(KeyPassword, v) }

// MaxPlayers returns the configured slot count (raw string).
func (c *Config) MaxPlayers() string { return c.doc.GetOr(KeyMaxPlayers, "") }

// SetMaxPlayers sets the slot count.
func (c *Config) SetMaxPlayers(v string) { c.doc.Set(KeyMaxPlayers, v) }

// --- helpers -----------------------------------------------------------------

// splitFixed splits on ';' and ',', trims, drops empties, and dedupes.
func splitFixed(value string) []string {
	var out []string
	for _, group := range strings.Split(value, ";") {
		for _, id := range strings.Split(group, ",") {
			if id = strings.TrimSpace(id); id != "" {
				out = append(out, id)
			}
		}
	}
	return domain.Dedupe(out)
}

// splitMaps splits on ';' only (commas belong to map names).
func splitMaps(value string) []string {
	var out []string
	for _, name := range strings.Split(value, ";") {
		if name = strings.TrimSpace(name); name != "" {
			out = append(out, name)
		}
	}
	return domain.Dedupe(out)
}

// --- Summary -----------------------------------------------------------------

// Summary describes how one config differs from another.
type Summary struct {
	Mods          domain.Delta
	WorkshopItems domain.Delta
	Maps          domain.Delta
	ChangedFields []string // human labels of changed scalar keys
}

// Empty reports whether nothing changed.
func (s Summary) Empty() bool {
	return s.Mods.Empty() && s.WorkshopItems.Empty() && s.Maps.Empty() && len(s.ChangedFields) == 0
}

// Summarize compares the managed lists and scalar fields of old vs new.
func Summarize(old, new *Config) Summary {
	s := Summary{
		Mods:          domain.ModsDelta(old.Mods(), new.Mods()),
		WorkshopItems: domain.ListDelta(old.WorkshopItems(), new.WorkshopItems()),
		Maps:          domain.ListDelta(old.Maps(), new.Maps()),
	}
	type field struct {
		label string
		get   func(*Config) string
	}
	fields := []field{
		{"Server name", func(c *Config) string { return c.Name() }},
		{"Description", func(c *Config) string { return c.Description() }},
		{"Password", func(c *Config) string { return c.Password() }},
		{"Max players", func(c *Config) string { return c.MaxPlayers() }},
		{"Public listing", func(c *Config) string { return c.GetOr(KeyPublic, "") }},
	}
	for _, f := range fields {
		if f.get(old) != f.get(new) {
			s.ChangedFields = append(s.ChangedFields, f.label)
		}
	}
	return s
}
