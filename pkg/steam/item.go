package steam

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/kldzj/pzmod/pkg/domain"
)

// Workshop file types returned by the Steam API.
const (
	FileTypeMod        = 0
	FileTypeCollection = 2
)

// WorkshopItemChild is a member of a collection or a declared dependency.
type WorkshopItemChild struct {
	PublishedFileID string `json:"publishedfileid"`
	FileType        int    `json:"file_type"`
}

// WorkshopTag is a Steam Workshop tag (e.g. "Build 41", "Map").
type WorkshopTag struct {
	Tag string `json:"tag"`
}

// WorkshopItem is a published Workshop file (mod, map, or collection).
type WorkshopItem struct {
	Result          uint8               `json:"result"`
	FileType        uint8               `json:"file_type"`
	FileSize        ItemSize            `json:"file_size"`
	PublishedFileID string              `json:"publishedfileid"`
	Creator         string              `json:"creator,omitempty"`
	Description     string              `json:"file_description,omitempty"`
	ShortDesc       string              `json:"short_description,omitempty"`
	Title           string              `json:"title,omitempty"`
	Banned          bool                `json:"banned,omitempty"`
	PreviewURL      string              `json:"preview_url,omitempty"`
	TimeUpdated     int64               `json:"time_updated,omitempty"`
	Subscriptions   int64               `json:"subscriptions,omitempty"`
	Views           int64               `json:"views,omitempty"`
	Tags            []WorkshopTag       `json:"tags,omitempty"`
	Children        []WorkshopItemChild `json:"children,omitempty"`

	// LocalMods describe the item's mod folders in a downloaded Workshop
	// content folder, read from their mod.info files by pkg/service (the Steam
	// API never sends them). The game loads mods by these IDs, so Parse
	// prefers them over the description. LocalChecked reports that an
	// existing content folder was consulted at all, and LocalFound that the
	// item's folder exists there, even if nothing in it loads on the
	// profile's build.
	LocalMods    []LocalMod `json:"-"`
	LocalChecked bool       `json:"-"`
	LocalFound   bool       `json:"-"`
}

// LocalMod is one mods/<name> folder of a downloaded item.
type LocalMod struct {
	// ID is the mod ID the profile's build loads from the folder, or "" when
	// it loads nothing from it (for example a Build 41-only mod on Build 42).
	ID string
	// AltID is set only when the build is unknown and the other build's file
	// in the folder declares a different ID; either may be the real one.
	AltID string
	// Declared lists every ID the folder's mod.info files declare, whichever
	// build reads them, which is what a Workshop page may call the mod.
	Declared []string
	// B41ID and B42ID are what each build loads from the folder ("" when
	// nothing); B42Version is the version folder B42ID comes from ("" for
	// common/), and Older the IDs found only in version folders older than
	// it, which a Build 42 server that hasn't updated may still load.
	B41ID, B42ID string
	B42Version   string
	Older        []string
	// Requires are the mod IDs the file this build loads require= (logical
	// IDs), used to load an item's own library before the mods that need it.
	Requires []string
}

// ParsedItem holds the mod IDs and map folders an item provides. Mods are
// logical mod IDs: when a page writes one in Mods= form ("\X" or a pinned
// "100100\X") only the ID is kept, since pzmod renders the entry itself
// (domain.ModToken).
type ParsedItem struct {
	// Mods are the mod IDs the item provides: from its mod.info files when
	// they were read (FromModInfo), otherwise from the description's footer.
	Mods []string
	// Maps are the map folders the description declares.
	Maps []string
	// FromModInfo reports that Mods came from mod.info files on disk.
	FromModInfo bool
	// Optional are the IDs in Mods whose mod folder the description does not
	// mention even though it mentions others (test or alternative versions an
	// item ships alongside its main mod). They are not enabled by default.
	Optional []string
	// Alternates are the IDs in Mods that only one of the two game builds
	// loads, when the build is unknown and the item's mod.info files for the
	// two builds disagree. They count as provided but are not enabled by
	// default: the ID the page names (else Build 42's) is.
	Alternates []string
	// Page are the mod IDs the description's footer names, whatever the
	// mod.info files say (the same as Mods when none were read).
	Page []string
}

// DefaultMods returns the mod IDs to enable when adding the item: Mods
// without Optional and Alternates.
func (p *ParsedItem) DefaultMods() []string {
	if len(p.Optional) == 0 && len(p.Alternates) == 0 {
		return p.Mods
	}
	opt := make(map[string]bool, len(p.Optional)+len(p.Alternates))
	for _, id := range p.Optional {
		opt[id] = true
	}
	for _, id := range p.Alternates {
		opt[id] = true
	}
	var out []string
	for _, id := range p.Mods {
		if !opt[id] {
			out = append(out, id)
		}
	}
	return out
}

// Parse scrapes the item description for the mod IDs and map folders the game
// uses. Some descriptions advertise *other* mods by reproducing their PZ footer
// (a "Workshop ID:" line paired with a "Mod ID:" / "Map Folder:" line), which
// would otherwise leak those foreign IDs into this item. To guard against that,
// each Mod ID / Map Folder is attributed to the nearest "Workshop ID:" line in
// either direction (authors write the pair in both orders, sometimes separated
// by a blank line; ties favour the item's own ID) and is dropped only when that
// nearest Workshop ID belongs to a *different* item. Attribution only kicks in
// once the item's own Workshop ID is seen; descriptions that never state it, or
// omit Workshop IDs entirely, keep every entry as before. Footer lines are
// matched the way authors actually write them: keys in any case, with or
// without a space ("Mod ID", "ModID", "mod id"), optionally spaced before the
// colon, and wrapped in BBCode ("[*][b]Mod ID:[/b] X", "[h1]mod id: X[/h1]").
func (w *WorkshopItem) Parse() *ParsedItem {
	lines := strings.Split(w.Description, "\n")

	// First pass: locate every Workshop ID line and note whether our own appears.
	type widLine struct {
		idx int
		own bool
	}
	var wids []widLine
	ownSeen := false
	for i, line := range lines {
		// Footer lines only: a Workshop ID may have a line of its own or sit
		// after a Mod ID ("Mod ID: X | Workshop ID: 123"), but one in prose
		// ("requires ... (Workshop ID: 123)") anchors nothing. A placeholder
		// such as YOUR_WORKSHOP_ID_HERE (a footer template) is not ours.
		for _, f := range footerFields(line) {
			id := footerWorkshopID(f.value)
			if m := workshopURLID.FindStringSubmatch(line); id == "" && m != nil {
				id = m[1] // "Workshop ID: [url=...?id=123]here[/url]"
			}
			// No number (YOUR_WORKSHOP_ID_HERE, TBA) anchors nothing.
			if f.key == keyWorkshopID && id != "" {
				own := id == w.PublishedFileID
				wids = append(wids, widLine{idx: i, own: own})
				ownSeen = ownSeen || own
			}
		}
	}

	// keep reports whether the footer entry on line idx should be attributed to
	// this item. With no own Workshop ID to anchor against, keep everything.
	keep := func(idx int) bool {
		if !ownSeen {
			return true
		}
		bestDist, nearestOwn := -1, true
		for _, wl := range wids {
			d := wl.idx - idx
			if d < 0 {
				d = -d
			}
			if bestDist == -1 || d < bestDist || (d == bestDist && wl.own) {
				bestDist, nearestOwn = d, wl.own
			}
		}
		return nearestOwn
	}

	var mods, maps []string
	for i, line := range lines {
		fields := footerFields(line)
		if len(fields) == 0 || !keep(i) {
			continue
		}
		for _, f := range fields { // "Mod ID: X | Workshop ID: 123" holds two
			switch f.key {
			case keyModID:
				// One value may list several IDs, separated the way Mods= is
				// (or with bars). No real mod ID contains ":" or "|", so a
				// part that does is leftover footer text, never an ID.
				for _, part := range strings.FieldsFunc(f.value, func(r rune) bool { return r == ';' || r == ',' || r == '|' }) {
					if id := domain.ModID(part); id != "" && !strings.ContainsAny(id, ":|") && !placeholder.MatchString(id) {
						mods = append(mods, id)
					}
				}
			case keyMapFolder:
				if f.value != "" && !strings.Contains(f.value, ":") && !placeholder.MatchString(f.value) {
					maps = append(maps, f.value)
				}
			}
		}
	}
	parsed := &ParsedItem{Mods: domain.Dedupe(mods), Maps: domain.Dedupe(maps)}
	parsed.Page = parsed.Mods
	if hasLocalIDs(w.LocalMods) {
		parsed.applyLocal(w.LocalMods)
	}
	return parsed
}

func hasLocalIDs(local []LocalMod) bool {
	for _, m := range local {
		if m.ID != "" || m.AltID != "" {
			return true
		}
	}
	return false
}

// applyLocal replaces the page's mod IDs with the ones on disk. The page is
// matched per mod folder: a folder counts as named when the page uses any ID
// its mod.info files declare (another build's included), in any case and with
// or without a "workshop/" prefix. When the page names some folders, the
// others are optional extras. When the build is unknown and a folder's two
// builds disagree, the ID the page names (else Build 42's) is the default and
// the other an alternate.
func (p *ParsedItem) applyLocal(local []LocalMod) {
	named := make(map[string]bool, len(p.Mods))
	for _, id := range p.Mods {
		named[mentionKey(id)] = true
	}
	mentioned := func(m LocalMod) bool {
		for _, id := range append(append([]string{}, m.Declared...), m.ID, m.AltID) {
			if id != "" && named[mentionKey(id)] {
				return true
			}
		}
		return false
	}
	mentionsAny := false
	for _, m := range local {
		mentionsAny = mentionsAny || ((m.ID != "" || m.AltID != "") && mentioned(m))
	}

	// Mods= is load order: keep the page's order (authors list the base mod
	// first), then folders the page doesn't name, in folder order.
	pageRank := make(map[string]int, len(p.Mods))
	for i, id := range p.Mods {
		if _, seen := pageRank[mentionKey(id)]; !seen {
			pageRank[mentionKey(id)] = i
		}
	}
	rank := func(m LocalMod) int {
		best := len(p.Mods)
		for _, id := range append(append([]string{}, m.Declared...), m.ID, m.AltID) {
			if r, ok := pageRank[mentionKey(id)]; ok && id != "" && r < best {
				best = r
			}
		}
		return best
	}
	ordered := append([]LocalMod(nil), local...)
	sort.SliceStable(ordered, func(i, j int) bool { return rank(ordered[i]) < rank(ordered[j]) })
	ordered = requiresFirst(ordered)

	var mods, optional []string
	type alternate struct {
		id     string
		folder int
	}
	var alternates []alternate
	chosenBy := map[string][]int{} // ID -> folders that load it as their default
	for i, m := range ordered {
		chosen, alt := m.ID, m.AltID
		if chosen == "" {
			chosen, alt = alt, ""
		}
		if chosen == "" {
			continue
		}
		if alt != "" && named[mentionKey(alt)] && !named[mentionKey(chosen)] {
			chosen, alt = alt, chosen
		}
		mods = append(mods, chosen)
		chosenBy[chosen] = append(chosenBy[chosen], i)
		if mentionsAny && !mentioned(m) {
			optional = append(optional, chosen)
		}
		if alt != "" {
			mods = append(mods, alt)
			alternates = append(alternates, alternate{alt, i})
		}
	}
	// An ID that one folder offers as the other build's may be another
	// folder's own default; then it stays a default.
	var alts []string
	for _, a := range alternates {
		elsewhere := false
		for _, i := range chosenBy[a.id] {
			elsewhere = elsewhere || i != a.folder
		}
		if !elsewhere {
			alts = append(alts, a.id)
		}
	}
	p.Mods, p.FromModInfo = domain.Dedupe(mods), true
	p.Optional, p.Alternates = nilIfEmpty(domain.Dedupe(optional)), nilIfEmpty(domain.Dedupe(alts))
}

func nilIfEmpty(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	return ids
}

// MatchKey is how pzmod compares mod IDs that may be spelled differently in
// different places: case-insensitively, ignoring BBCode and a leading numeric
// Workshop prefix ("1299328280/ToadTraits" some Build 42 mod.info files use).
// The game itself matches IDs exactly; this is only for spotting the same mod.
func MatchKey(id string) string {
	id = StripBBCode(id)
	if i := strings.IndexByte(id, '/'); i > 0 && strings.Trim(id[:i], "0123456789") == "" {
		id = id[i+1:]
	}
	return strings.ToLower(strings.TrimSpace(id))
}

func mentionKey(id string) string { return MatchKey(id) }

// OnlyOtherBuild reports a downloaded item whose mod folders hold mod.info
// files, but none the build they were read for loads, so a server on that
// build loads none of its mods.
func (w *WorkshopItem) OnlyOtherBuild() bool {
	if !w.LocalFound {
		return false
	}
	declared := false
	for _, m := range w.LocalMods {
		if m.ID != "" || m.AltID != "" {
			return false
		}
		declared = declared || len(m.Declared) > 0
	}
	return declared
}

// KnownModIDs returns every mod ID the item is known by: those Parse
// returns, those its page names, and every id= in its downloaded mod.info
// files (either build, any version folder). An entry for any of them belongs
// to the item, so removing the item removes it.
func (w *WorkshopItem) KnownModIDs() []string {
	p := w.Parse()
	ids := append(append([]string{}, p.Mods...), p.Page...)
	for _, lm := range w.LocalMods {
		ids = append(ids, lm.Declared...)
	}
	return domain.Dedupe(ids)
}

// placeholder matches the values of a footer template a page shows its
// readers (YOUR_MOD_ID_HERE, <mod id>, XXXXXXXX). No real mod ID has this
// shape (checked against 979 installed ones).
var placeholder = regexp.MustCompile(`(?i)^your[_ ].*[_ ]here$|^<[^>]*>$|^x{3,}$`)

// workshopURLID finds the item ID in a Workshop link (...filedetails/?id=123).
var workshopURLID = regexp.MustCompile(`[?&]id=(\d+)`)

// footerWorkshopID reads a footer's Workshop ID value: its leading digits
// ("111 (B42)", "111."), else the ID in a Workshop link.
func footerWorkshopID(v string) string {
	end := 0
	for end < len(v) && v[end] >= '0' && v[end] <= '9' {
		end++
	}
	if end > 0 {
		return v[:end]
	}
	if m := workshopURLID.FindStringSubmatch(v); m != nil {
		return m[1]
	}
	return ""
}

// requiresFirst reorders an item's mod folders so each loads after the
// folders of the same item it require=s, keeping the given order otherwise
// (and for cycles).
func requiresFirst(folders []LocalMod) []LocalMod {
	index := map[string]int{} // match key of any ID a folder answers to -> folder
	for i, m := range folders {
		for _, id := range append(append([]string{}, m.Declared...), m.ID, m.AltID) {
			if id != "" {
				if _, seen := index[mentionKey(id)]; !seen {
					index[mentionKey(id)] = i
				}
			}
		}
	}
	placed := make([]bool, len(folders))
	out := make([]LocalMod, 0, len(folders))
	var place func(i int, path map[int]bool)
	place = func(i int, path map[int]bool) {
		if placed[i] || path[i] {
			return
		}
		path[i] = true
		for _, r := range folders[i].Requires {
			if j, ok := index[mentionKey(r)]; ok && j != i {
				place(j, path)
			}
		}
		if !placed[i] {
			placed[i] = true
			out = append(out, folders[i])
		}
	}
	for i := range folders {
		place(i, map[int]bool{})
	}
	return out
}

// Footer keys, as footerFields reports them.
const (
	keyModID      = "modid"
	keyWorkshopID = "workshopid"
	keyMapFolder  = "mapfolder"
)

// bbcodeTag matches the BBCode tags Steam descriptions use. Only these are
// stripped, never arbitrary brackets, so an ID such as "[B42]Foo" survives.
var bbcodeTag = regexp.MustCompile(`(?i)\[/?(?:b|i|u|s|strike|h[1-6]|\*|list|olist|url(?:=[^\]]*)?|quote(?:=[^\]]*)?|code|noparse|spoiler|hr|p|img|table|tr|td|th)\]`)

// footerKey finds a footer key ("Mod ID:", "ModIDs :", "Map Folder:",
// "Workshop ID:") in a tag-stripped line, followed by its value.
var footerKey = regexp.MustCompile(`(?i)(mod\s*ids?|workshop\s*ids?|map\s*folders?)\s*:\s*`)

// StripBBCode removes the BBCode tags Steam descriptions use (see bbcodeTag)
// and collapses whitespace, leaving brackets that are not tags alone.
func StripBBCode(s string) string {
	return strings.Join(strings.Fields(bbcodeTag.ReplaceAllString(s, " ")), " ")
}

type footerKV struct{ key, value string }

// footerFields returns the "key: value" pairs of a PZ footer line, after
// removing BBCode and collapsing whitespace. The line must start with a key,
// give or take bullets and other symbols ("- ", "• ", an emoji), so a key
// in the middle of prose is not a footer; several keys may follow on one line
// ("Mod ID: X | Workshop ID: 123"), each value running to the next key.
func footerFields(line string) []footerKV {
	line = StripBBCode(line)
	locs := footerKey.FindAllStringSubmatchIndex(line, -1)
	if len(locs) == 0 || strings.IndexFunc(line[:locs[0][0]], func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) >= 0 {
		return nil
	}
	var out []footerKV
	for i, loc := range locs {
		end := len(line)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		value := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(line[loc[1]:end]), "|,;"))
		if value == "" {
			continue
		}
		key := strings.TrimSuffix(strings.ToLower(strings.Join(strings.Fields(line[loc[2]:loc[3]]), "")), "s")
		out = append(out, footerKV{key, value})
	}
	return out
}

// IsCollection reports whether the item is a Workshop collection.
func (w *WorkshopItem) IsCollection() bool { return w.FileType == FileTypeCollection }

// GetChildIDs returns the published file IDs of the item's children.
func (w *WorkshopItem) GetChildIDs() []string {
	ids := make([]string, len(w.Children))
	for i, child := range w.Children {
		ids[i] = child.PublishedFileID
	}
	return ids
}

// WorkshopURL returns the public Steam Workshop page URL for the item.
func (w *WorkshopItem) WorkshopURL() string {
	return fmt.Sprintf("https://steamcommunity.com/sharedfiles/filedetails/?id=%s", w.PublishedFileID)
}

// FindItemByID returns the item with the given ID, or nil.
func FindItemByID(items []WorkshopItem, id string) *WorkshopItem {
	for i := range items {
		if items[i].PublishedFileID == id {
			return &items[i]
		}
	}
	return nil
}
