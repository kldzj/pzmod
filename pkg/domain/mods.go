// Package domain holds pure value types and transforms for Project Zomboid mod
// management. It performs no I/O and imports no other internal package, which
// keeps it trivially unit-testable and free of side effects.
package domain

// ServerMods is the mod-relevant slice of a server config: the three lists that
// pzmod manages. They are independent lists, NOT a 1:1 mapping:
//
//   - Mods is the load order (left-to-right; later entries override earlier).
//   - WorkshopItems is the download set (numeric Steam Workshop IDs); a single
//     item can declare multiple mod IDs.
//   - Maps is the Map= value (folder names; commas are part of names, not
//     separators).
type ServerMods struct {
	Mods          []string
	WorkshopItems []string
	Maps          []string
}

// Clone returns a deep copy so callers can mutate without aliasing.
func (s ServerMods) Clone() ServerMods {
	return ServerMods{
		Mods:          cloneSlice(s.Mods),
		WorkshopItems: cloneSlice(s.WorkshopItems),
		Maps:          cloneSlice(s.Maps),
	}
}

// HasMod reports whether the load order lists modID, matching on the logical
// mod ID so "modID", "\modID" and "workshop\modID" all count. A pinned entry
// counts even though it does not load; PinnedMods lists those.
func (s ServerMods) HasMod(modID string) bool {
	for _, t := range s.Mods {
		if ParseModRef(t).ID == modID {
			return true
		}
	}
	return false
}

// PinnedMods returns the workshop-pinned entries of Mods= in load order,
// exactly as written. The game reads "100100\X" as "100100X", so none of them
// load (see ModRef).
func (s ServerMods) PinnedMods() []string {
	var out []string
	for _, t := range s.Mods {
		if ParseModRef(t).Pinned() {
			out = append(out, t)
		}
	}
	return out
}

// HasItem reports whether a Workshop ID is present.
func (s ServerMods) HasItem(id string) bool { return contains(s.WorkshopItems, id) }

// HasMap reports whether a map folder is present.
func (s ServerMods) HasMap(name string) bool { return contains(s.Maps, name) }

// AddMod enables a mod. token is a fully-formed Mods= entry (build it with
// ModToken). AddMod leaves exactly the entries of that mod that load: it never
// writes a pin (a pinned token is written as its plain mod ID, the form for a
// build it cannot know; see ModToken), and it drops the mod's pinned entries,
// which never load. If an entry that loads is already there, nothing else
// changes. Otherwise the first pinned entry is rewritten to token in place,
// keeping its load-order slot, or token is appended when there is none.
func (s ServerMods) AddMod(token string) ServerMods {
	out := s.Clone()
	ref := ParseModRef(token)
	if ref.ID == "" {
		return out
	}
	if ref.Pinned() {
		token = ref.ID
	}
	first, loads := -1, false
	for i, t := range out.Mods {
		r := ParseModRef(t)
		if r.ID != ref.ID {
			continue
		}
		if !r.Pinned() {
			loads = true
		} else if first < 0 {
			first = i
		}
	}
	if first < 0 {
		if !loads {
			out.Mods = append(out.Mods, token)
		}
		return out
	}
	kept := out.Mods[:0:0]
	for i, t := range out.Mods {
		r := ParseModRef(t)
		switch {
		case i == first && !loads:
			kept = append(kept, token)
		case r.ID == ref.ID && r.Pinned(): // a dead pin of the same mod
		default:
			kept = append(kept, t)
		}
	}
	out.Mods = kept
	return out
}

// replaceMod swaps the Mods= entry old (matched exactly, first occurrence) for
// token, keeping its load-order position. When another entry that loads
// already enables token's mod ID, old is dropped instead, so the ID stays
// listed once and the entry the server was already loading keeps its slot.
// No-op when old is absent or token has no mod ID.
func (s ServerMods) replaceMod(old, token string) ServerMods {
	out := s.Clone()
	id := ParseModRef(token).ID
	idx := -1
	for i, t := range out.Mods {
		if t == old {
			idx = i
			break
		}
	}
	if id == "" || idx < 0 {
		return out
	}
	for i, t := range out.Mods {
		if r := ParseModRef(t); i != idx && r.ID == id && !r.Pinned() {
			out.Mods = append(out.Mods[:idx], out.Mods[idx+1:]...)
			return out
		}
	}
	out.Mods[idx] = token
	return out
}

// EnabledBesides reports whether an entry of Mods= other than except
// (matched exactly) loads modID, that is names it without a workshop pin.
// RewriteMod(except, …) to that ID then drops except instead.
func (s ServerMods) EnabledBesides(modID, except string) bool {
	for _, t := range s.Mods {
		if r := ParseModRef(t); t != except && r.ID == modID && !r.Pinned() {
			return true
		}
	}
	return false
}

// RewriteMod replaces the Mods= entry old (matched exactly, first occurrence)
// with token, keeping its load-order position; when an entry that loads
// already enables token's mod ID, old is dropped instead. No-op when old is
// absent or token has no mod ID. Use it to apply a Finding's Replacement.
func (s ServerMods) RewriteMod(old, token string) ServerMods {
	return s.replaceMod(old, token)
}

// TokenChange records one Mods= entry rewritten by UnpinMod or UnpinMods. To
// is empty when the entry was dropped because another entry that loads already
// enables the same mod ID.
type TokenChange struct {
	From string
	To   string
}

// UnpinMod rewrites the workshop-pinned Mods= entry token (matched exactly, as
// it appears in the list) to ModToken(id, explicit), keeping its load-order
// position, or drops it when another entry that loads already enables the same
// mod ID. ok is false, and s is returned unchanged, when token is absent or not
// pinned.
func (s ServerMods) UnpinMod(token string, explicit bool) (out ServerMods, change TokenChange, ok bool) {
	r := ParseModRef(token)
	if !r.Pinned() || !contains(s.Mods, token) {
		return s.Clone(), TokenChange{}, false
	}
	to := ModToken(r.ID, explicit)
	out = s.replaceMod(token, to)
	if len(out.Mods) < len(s.Mods) {
		to = ""
	}
	return out, TokenChange{From: token, To: to}, true
}

// UnpinMods applies UnpinMod to every pinned entry, in load order, and reports
// each change. Entries that already load are left exactly as they are.
func (s ServerMods) UnpinMods(explicit bool) (ServerMods, []TokenChange) {
	out := s.Clone()
	var changes []TokenChange
	for _, t := range s.PinnedMods() {
		var c TokenChange
		var ok bool
		if out, c, ok = out.UnpinMod(t, explicit); ok {
			changes = append(changes, c)
		}
	}
	return out, changes
}

// AddItem appends a Workshop ID if absent.
func (s ServerMods) AddItem(id string) ServerMods {
	out := s.Clone()
	if id != "" && !contains(out.WorkshopItems, id) {
		out.WorkshopItems = append(out.WorkshopItems, id)
	}
	return out
}

// AddMap appends a map folder if absent. Custom maps are inserted before the
// first vanilla base map (so base maps stay last and custom tiles win); base
// maps are appended at the end.
func (s ServerMods) AddMap(name string) ServerMods {
	out := s.Clone()
	if name == "" || contains(out.Maps, name) {
		return out
	}
	if IsBaseMap(name) {
		out.Maps = append(out.Maps, name)
		return out
	}
	idx := len(out.Maps)
	for i, m := range out.Maps {
		if IsBaseMap(m) {
			idx = i
			break
		}
	}
	// Safe insert: the inner append copies the tail into a fresh slice before the
	// outer append can overwrite it.
	out.Maps = append(out.Maps[:idx], append([]string{name}, out.Maps[idx:]...)...)
	return out
}

// RemoveMod disables a mod by logical ID, dropping every Mods= token whose ID
// matches (arg may be a bare ID or a full token).
func (s ServerMods) RemoveMod(arg string) ServerMods {
	id := ParseModRef(arg).ID
	out := s.Clone()
	kept := out.Mods[:0:0]
	for _, t := range out.Mods {
		if ParseModRef(t).ID != id {
			kept = append(kept, t)
		}
	}
	out.Mods = kept
	return out
}

// RemoveItem drops a Workshop ID.
func (s ServerMods) RemoveItem(id string) ServerMods {
	out := s.Clone()
	out.WorkshopItems = remove(out.WorkshopItems, id)
	return out
}

// RemoveMap drops a map folder.
func (s ServerMods) RemoveMap(name string) ServerMods {
	out := s.Clone()
	out.Maps = remove(out.Maps, name)
	return out
}

// WithMods returns a copy whose load order is replaced (deduped by mod ref).
func (s ServerMods) WithMods(mods []string) ServerMods {
	out := s.Clone()
	out.Mods = DedupeMods(mods)
	return out
}

func cloneSlice(s []string) []string {
	if s == nil {
		return nil
	}
	return append([]string(nil), s...)
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func remove(s []string, v string) []string {
	out := s[:0:0]
	for _, x := range s {
		if x != v {
			out = append(out, x)
		}
	}
	return out
}

// Dedupe returns s with duplicates removed, preserving first-seen order and
// dropping empty strings.
func Dedupe(s []string) []string {
	seen := make(map[string]struct{}, len(s))
	out := make([]string, 0, len(s))
	for _, x := range s {
		if x == "" {
			continue
		}
		if _, ok := seen[x]; ok {
			continue
		}
		seen[x] = struct{}{}
		out = append(out, x)
	}
	return out
}
