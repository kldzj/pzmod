package domain

import "strings"

// ModRef is a parsed Mods= entry.
//
// The game server removes every backslash from the Mods= value before it
// splits on ';' (verified in Build 42.20). So "X" and "\X" both load as X,
// while a workshop-pinned "100100\X" is read as "100100X" and never loads.
// Build 42.13 to 42.19 wanted the "\X" form, which is why pzmod writes it for
// Build 42; Build 41 uses the plain ID.
type ModRef struct {
	Workshop string // Workshop ID a pinned entry names; non-empty means it will not load
	ID       string // the logical mod ID (what the mod's mod.info declares as id=)
	Raw      string // the exact original token (preserved for byte-exact writes)
}

// ParseModRef splits a Mods= token into its logical mod ID, which is the text
// after the LAST backslash, and the Workshop ID it is pinned to, if any: the
// first non-empty backslash-separated segment before the ID. No backslash
// means a plain mod ID. Both are trimmed; Raw keeps the token verbatim.
//
//	X                  {"", X}
//	\X, \\X            {"", X}
//	100100\X           {100100, X}
//	\100100\X          {100100, X}  (v3.1.x wrote this for pages declaring "\X"
//	100100\100100\X    {100100, X}   or "100100\X")
func ParseModRef(token string) ModRef {
	t := strings.TrimSpace(token)
	i := strings.LastIndexByte(t, '\\')
	if i < 0 {
		return ModRef{ID: t, Raw: token}
	}
	r := ModRef{ID: strings.TrimSpace(t[i+1:]), Raw: token}
	for _, seg := range strings.Split(t[:i], `\`) {
		if seg = strings.TrimSpace(seg); seg != "" {
			r.Workshop = seg
			break
		}
	}
	return r
}

// Pinned reports whether the entry names a Workshop ID, which the game reads
// as part of the mod ID, so the mod never loads. An entry with no mod ID is
// garbage rather than a pin.
func (r ModRef) Pinned() bool { return r.Workshop != "" && r.ID != "" }

// ModID returns just the logical mod ID of a Mods= token.
func ModID(token string) string { return ParseModRef(token).ID }

// ModToken renders the Mods= entry for a mod: "\id" when explicit (Build 42),
// plain "id" otherwise (Build 41). It is the single writer of new entries and
// never writes a workshop pin. Any token form is accepted and reduced to its
// logical ID first, so a value scraped from a Workshop page ("100100\id") still
// renders as "\id", and ModToken(ModToken(x)) == ModToken(x). domain stays
// build-free: callers decide explicit (see build.Build.ExplicitTokens).
func ModToken(id string, explicit bool) string {
	id = ModID(id)
	if id == "" {
		return ""
	}
	if explicit {
		return `\` + id
	}
	return id
}

// FormatModRef renders a Mods= entry. The workshop argument is ignored: a
// pinned entry never loads (see ModRef).
//
// Deprecated: use ModToken.
func FormatModRef(workshop, id string, explicit bool) string {
	return ModToken(id, explicit)
}

// refKey is the dedup identity of a token: (workshop, id). "\X" and "X" share
// {"", "X"}; "W1\X" and "W2\X" are distinct.
func refKey(token string) string {
	r := ParseModRef(token)
	return r.Workshop + "\x00" + r.ID
}

// DedupeMods removes duplicate Mods= tokens keyed on (workshop, id), preserving
// first-seen order and the raw token, dropping tokens with an empty mod ID.
func DedupeMods(tokens []string) []string {
	seen := make(map[string]struct{}, len(tokens))
	out := make([]string, 0, len(tokens))
	for _, t := range tokens {
		if ParseModRef(t).ID == "" {
			continue
		}
		k := refKey(t)
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, t)
	}
	return out
}
