package cli

import (
	"github.com/kldzj/pzmod/pkg/service"
	"github.com/kldzj/pzmod/pkg/steam"
	"github.com/kldzj/pzmod/pkg/store"
)

// This file holds the JSON output shapes for --json mode. Keys are camelCase and
// each command emits its own natural object (no universal envelope). Errors are
// reported separately by main.go as {"error": "..."} on stderr.

// modsListJSON is the shape of `mods list --json`.
type modsListJSON struct {
	Mods          []string `json:"mods"`
	WorkshopItems []string `json:"workshopItems"`
	Maps          []string `json:"maps"`
	Pinned        []string `json:"pinned"` // Mods= entries pinned to a Workshop ID, which never load
}

// getJSON is the shape of `get <key> --json`.
type getJSON struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// findingJSON is one validation finding in JSON form.
type findingJSON struct {
	Severity    string `json:"severity"`
	Code        string `json:"code"`
	Subject     string `json:"subject,omitempty"`
	Message     string `json:"message"`
	Replacement string `json:"replacement,omitempty"` // the Mods= entry that should replace subject
}

// validateJSON is the shape of `validate --json`.
type validateJSON struct {
	Findings []findingJSON `json:"findings"`
	Summary  struct {
		Errors   int `json:"errors"`
		Warnings int `json:"warnings"`
		Info     int `json:"info"`
	} `json:"summary"`
	OK bool `json:"ok"`
}

// searchItemJSON is one Workshop search hit. It uses our own field names rather
// than steam.WorkshopItem's Steam-API json tags.
type searchItemJSON struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	FileSize int64  `json:"fileSize"`
}

// searchJSON is the shape of `search --json`.
type searchJSON struct {
	Total int              `json:"total"`
	Items []searchItemJSON `json:"items"`
}

// profileJSON embeds store.Profile (already json-tagged) and marks the default.
type profileJSON struct {
	store.Profile
	Default bool `json:"default"`
}

// profileListJSON is the shape of `profile list --json`.
type profileListJSON struct {
	Profiles  []profileJSON `json:"profiles"`
	DefaultID string        `json:"defaultId,omitempty"`
}

// backupListJSON is the shape of `backup list --json`.
type backupListJSON struct {
	Backups []store.BackupEntry `json:"backups"`
}

// multiModJSON mirrors domain.MultiModItem for output.
type multiModJSON struct {
	ItemID string   `json:"itemId"`
	ModIDs []string `json:"modIds"`
}

// resolveJSON is the shape of `mods add --resolve-deps --json`.
type resolveJSON struct {
	Resolved         bool           `json:"resolved"`
	DryRun           bool           `json:"dryRun"`
	AddWorkshopItems []string       `json:"addWorkshopItems"`
	AddMods          []string       `json:"addMods"`
	AddMaps          []string       `json:"addMaps"`
	Missing          []string       `json:"missing"`
	MultiMod         []multiModJSON `json:"multiMod"`
	Cycles           [][]string     `json:"cycles"`
	Repaired         []string       `json:"repaired"` // pinned entries the add rewrote in place
}

// newResolveJSON builds a resolveJSON from a resolution plan.
func newResolveJSON(plan service.ResolvePlan) resolveJSON {
	mm := make([]multiModJSON, 0, len(plan.MultiMod))
	for _, m := range plan.MultiMod {
		mm = append(mm, multiModJSON{ItemID: m.ItemID, ModIDs: orEmpty(m.ModIDs)})
	}
	cycles := plan.Cycles
	if cycles == nil {
		cycles = [][]string{}
	}
	return resolveJSON{
		Resolved:         true,
		AddWorkshopItems: orEmpty(plan.AddWorkshopItems),
		AddMods:          orEmpty(plan.AddMods),
		AddMaps:          orEmpty(plan.AddMaps),
		Missing:          orEmpty(plan.Missing),
		MultiMod:         mm,
		Cycles:           cycles,
	}
}

// shallowAddJSON is the shape of `mods add --json` without --resolve-deps.
type shallowAddJSON struct {
	Added    []string `json:"added"`
	AddMods  []string `json:"addMods"` // mod IDs written to Mods= (rewrites are under repaired)
	AddMaps  []string `json:"addMaps"`
	Missing  []string `json:"missing"`
	DryRun   bool     `json:"dryRun"`
	Repaired []string `json:"repaired"` // pinned entries the add rewrote in place
}

// modShowJSON is one item in `mods show --json`. Field names are our own, not
// the Steam API's, matching the searchItemJSON precedent.
type modShowJSON struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Type         string   `json:"type"` // "mod" | "collection"
	FileSize     int64    `json:"fileSize"`
	ModIDs       []string `json:"modIds"`          // the IDs added by default
	ModIDsFrom   string   `json:"modIdsFrom"`      // "mod.info" or "page"
	OptionalIDs  []string `json:"optionalModIds"`  // in mod.info but not on the page; not added by default
	AlternateIDs []string `json:"alternateModIds"` // no build set: the other build's IDs; not added by default
	MapFolders   []string `json:"mapFolders"`
	ChildIDs     []string `json:"childIds"`
	Description  string   `json:"description"`
}

// modShowResultJSON is the shape of `mods show --json`.
type modShowResultJSON struct {
	Items   []modShowJSON `json:"items"`
	Missing []string      `json:"missing"`
}

// newModShowJSON builds a modShowJSON from a fetched Workshop item.
func newModShowJSON(it *steam.WorkshopItem) modShowJSON {
	parsed := it.Parse()
	typ := "mod"
	if it.IsCollection() {
		typ = "collection"
	}
	return modShowJSON{
		ID:           it.PublishedFileID,
		Title:        it.Title,
		Type:         typ,
		FileSize:     int64(it.FileSize),
		ModIDs:       orEmpty(parsed.DefaultMods()),
		ModIDsFrom:   modIDsFrom(parsed),
		OptionalIDs:  orEmpty(parsed.Optional),
		AlternateIDs: orEmpty(parsed.Alternates),
		MapFolders:   orEmpty(parsed.Maps),
		ChildIDs:     orEmpty(it.GetChildIDs()),
		Description:  it.Description,
	}
}

// setPreviewJSON is the shape of `set --dry-run --json`.
type setPreviewJSON struct {
	Key    string `json:"key"`
	Old    string `json:"old"`
	New    string `json:"new"`
	DryRun bool   `json:"dryRun"`
}

// removePreviewJSON is the shape of `mods remove --dry-run --json`.
type removePreviewJSON struct {
	RemovedMods  []string `json:"removedMods"`
	RemovedItems []string `json:"removedItems"`
	RemovedMaps  []string `json:"removedMaps"`
	DryRun       bool     `json:"dryRun"`
}

// removeJSON is the shape of `mods remove --json`: the arguments, and what
// was removed for them (an item's own mods and maps included).
type removeJSON struct {
	Removed      []string `json:"removed"`
	RemovedMods  []string `json:"removedMods"`
	RemovedItems []string `json:"removedItems"`
	RemovedMaps  []string `json:"removedMaps"`
}

// tokenChangeJSON is one Mods= entry rewritten by `mods unpin`.
type tokenChangeJSON struct {
	From string `json:"from"`
	To   string `json:"to"` // empty when dropped because the mod ID was already enabled
}

// unpinJSON is the shape of `mods unpin --json`.
type unpinJSON struct {
	Changes []tokenChangeJSON `json:"changes"`
	DryRun  bool              `json:"dryRun"`
}

// doctorCheckJSON is one health check in `doctor --json`.
type doctorCheckJSON struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok | warn | error | skip
	Detail string `json:"detail,omitempty"`
}

// doctorJSON is the shape of `doctor --json`.
type doctorJSON struct {
	Checks []doctorCheckJSON `json:"checks"`
	OK     bool              `json:"ok"`
}

// modIDsFrom names where an item's mod IDs came from.
func modIDsFrom(p *steam.ParsedItem) string {
	if p.FromModInfo {
		return "mod.info"
	}
	return "page"
}
