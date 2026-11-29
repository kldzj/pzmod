package service

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/kldzj/pzmod/pkg/build"
	"github.com/kldzj/pzmod/pkg/domain"
	"github.com/kldzj/pzmod/pkg/steam"
)

// Validate checks a ServerMods against the Steam Workshop and returns a report.
// It is pure with respect to disk: it never writes, so dry-run validation simply
// calls it on a projected ServerMods.
func (s *Services) Validate(ctx context.Context, sm domain.ServerMods, b build.Build) (domain.Report, error) {
	var report domain.Report

	items, missing, err := s.fetch(ctx, sm.WorkshopItems, b)
	if err != nil {
		return report, err
	}

	for _, id := range missing {
		report.AddFinding(domain.SeverityError, domain.CodeDelisted, id,
			"workshop item "+id+" could not be fetched (delisted, private, or removed)")
	}

	declaredMods := map[string]bool{}
	declaredMaps := map[string]bool{}
	declaredBy := map[string][]string{} // modID -> item IDs that declare it
	installedItems := toSet(sm.WorkshopItems)
	var noModID []string                     // titles of installed items that declare no mod ID at all
	itemTitle := map[string]string{}         // item ID -> display title
	fromDisk := map[string]bool{}            // mod ID -> declared by a mod.info (not just a page)
	unloadable := map[string]bool{}          // item IDs that only have another build's mod.info
	loadsOn := map[string]map[int][]string{} // mod ID -> build (41, 42) -> items that load it there
	otherForm := map[string]otherFormOf{}    // ID in a mod.info this build doesn't read -> what it loads instead
	otherBuild := map[string]otherBuildOf{}  // ID in a folder only the other build loads
	pageOnly := map[string]string{}          // ID a downloaded item's page names but its mod.info files don't -> item
	settled := map[string]bool{}             // declared IDs a finding below already covers

	folderGone := s.ContentPath != "" && !isDir(s.ContentPath)
	if folderGone {
		// The path is the Subject; presentation layers show it abbreviated.
		report.AddFinding(domain.SeverityWarning, domain.CodeContentFolder, s.ContentPath,
			"the Workshop content folder set for this server isn't there yet (a new server creates it on its first mod download) or has been unmounted, moved or deleted; until it's there, mod IDs come from Workshop pages")
	}

	var unused []domain.Finding // "not enabled", held back until the entries are checked
	for _, item := range items {
		if item.Banned {
			report.AddFinding(domain.SeverityError, domain.CodeBanned, item.PublishedFileID,
				title(item)+" is banned on the Workshop")
		}
		parsed := item.Parse()
		itemTitle[item.PublishedFileID] = title(item)
		loads := true
		switch {
		case item.IsCollection():
		case item.OnlyOtherBuild():
			// The download has mod.info files, just none this build reads.
			unloadable[item.PublishedFileID], loads = true, false
			report.AddFinding(domain.SeverityWarning, domain.CodeBuildCompat, item.PublishedFileID, unloadableMessage(item, b))
		case len(parsed.Mods) == 0:
			noModID = append(noModID, title(item))
			report.AddFinding(domain.SeverityInfo, domain.CodeNoModID, item.PublishedFileID, noModIDMessage(item, folderGone))
		}
		for _, m := range parsed.Mods {
			fromDisk[m] = fromDisk[m] || parsed.FromModInfo
		}
		if parsed.FromModInfo {
			declared := map[string]bool{}
			for _, lm := range item.LocalMods {
				for _, d := range lm.Declared {
					declared[d] = true
				}
			}
			for _, m := range parsed.Page {
				if _, seen := pageOnly[m]; !declared[m] && !seen {
					pageOnly[m] = item.PublishedFileID
				}
			}
		}
		// IDs a mod folder declares in a file this build doesn't read (another
		// build's, an older version folder's): enabling one of those is a
		// rewrite to the ID the folder does load, not a removal.
		for _, lm := range item.LocalMods {
			to := lm.ID
			if to == "" {
				to = lm.AltID
			}
			if to == "" && (lm.B41ID != "" || lm.B42ID != "") { // only the other build loads the folder
				other := "Build 42"
				if lm.B42ID == "" {
					other = "Build 41"
				}
				for _, d := range lm.Declared {
					if _, seen := otherBuild[d]; !seen {
						otherBuild[d] = otherBuildOf{item: item.PublishedFileID, build: other}
					}
				}
			}
			for _, d := range lm.Declared {
				if _, seen := otherForm[d]; to != "" && d != lm.ID && d != lm.AltID && !seen {
					otherForm[d] = otherFormOf{item: item.PublishedFileID, to: to, older: hasString(lm.Older, d), version: lm.B42Version}
				}
			}
		}
		// Optional extras and the other build's alternates are normally left
		// off, so they are not worth a warning.
		quiet := toSet(append(append([]string{}, parsed.Optional...), parsed.Alternates...))
		for _, m := range parsed.Mods {
			declaredMods[m] = true
			declaredBy[m] = append(declaredBy[m], item.PublishedFileID)
			if !loads {
				continue // the server loads nothing from it: no clash, nothing to enable
			}
			for _, bb := range buildsLoading(item, m, b) {
				if loadsOn[m] == nil {
					loadsOn[m] = map[int][]string{}
				}
				loadsOn[m][bb] = append(loadsOn[m][bb], item.PublishedFileID)
			}
			if quiet[m] || anyEnabled(sm, alternativesOf(item, m)) {
				continue
			}
			unused = append(unused, domain.Finding{Severity: domain.SeverityWarning, Code: domain.CodeUnusedModID, Subject: m,
				Message: "mod ID " + m + " (from " + title(item) + ") is not enabled in Mods="})
		}
		for _, mp := range parsed.Maps {
			declaredMaps[mp] = true
			if !sm.HasMap(mp) {
				report.AddFinding(domain.SeverityInfo, domain.CodeUnusedMap, mp,
					"map "+mp+" (from "+title(item)+") is not enabled in Map=")
			}
		}
	}

	// Workshop-pinned entries (one error each), then mods enabled but not
	// provided by any installed item, matched on logical ID. Each entry gets
	// one finding, so the fixes (rewrite vs remove) never compete.
	addPinnedFindings(&report, sm, b, func(id, workshop string) bool {
		return declaredMods[id] || installedItems[workshop]
	})
	for _, raw := range sm.Mods {
		r := domain.ParseModRef(raw)
		if r.ID == "" || r.Pinned() || declaredMods[r.ID] {
			continue
		}
		f := domain.Finding{Severity: domain.SeverityWarning, Code: domain.CodeUnknownModID, Subject: raw,
			Message: "mod ID " + r.ID + " is enabled but not provided by any workshop item"}
		near, by := nearMatch(r.ID, declaredBy)
		o, isOther := otherForm[r.ID]
		ob, isOtherBuild := otherBuild[r.ID]
		entry := strings.TrimSpace(raw)
		switch {
		case isOther:
			// The item ships this ID too, in a mod.info this build doesn't
			// read; the server loads the folder under another ID.
			f.Replacement = domain.ModToken(o.to, b.ExplicitTokens())
			settled[o.to] = true
			if sm.EnabledBesides(o.to, raw) { // its twin is enabled: the fix drops it
				f.Message = "Mods= entry " + entry + " can go: " + itemTitle[o.item] + " loads it as " + o.to +
					", which is already enabled (" + r.ID + " is in one of its mod.info files the server doesn't read)"
				if o.older {
					f.Message = "Mods= entry " + entry + " can go on an up-to-date server: " + itemTitle[o.item] + " loads it as " + o.to +
						" from its " + o.version + " folder, which is already enabled (" + r.ID + " is only in older ones)"
				}
			} else if o.older {
				f.Message = "Mods= entry " + entry + " should be " + f.Replacement + " on an up-to-date server: " + itemTitle[o.item] +
					" loads it as " + o.to + " from its " + o.version + " folder (" + r.ID + " is only in older ones)"
			} else {
				f.Message = "Mods= entry " + entry + " should be " + f.Replacement + ": " + itemTitle[o.item] +
					" loads it as " + o.to + " (" + r.ID + " is in one of its mod.info files the server doesn't read)"
			}
		case isOtherBuild:
			// The item does ship it, just only for the other build.
			f.Message = "mod ID " + r.ID + " is enabled, but " + itemTitle[ob.item] + " only ships it for " + ob.build +
				", so this server won't load it"
		case near != "" && fromDisk[near]:
			// The game matches IDs exactly, and its mod.info spells this one
			// differently, so say what to write instead (and offer it).
			f.Replacement = domain.ModToken(near, b.ExplicitTokens())
			settled[near] = true
			f.Message = "Mods= entry " + entry + " should be " + f.Replacement + ": " + itemTitle[by] +
				" declares it as " + near + " in its mod.info, and the game matches IDs exactly"
			if sm.EnabledBesides(near, raw) {
				f.Message = "Mods= entry " + entry + " can go: " + itemTitle[by] + " declares it as " + near +
					" in its mod.info, which is already enabled"
			}
		case near != "":
			// Only the page spells it differently, and the page is a
			// convention: the entry may well be right (a Build 41 ID on a page
			// that lists Build 42's). Note it, and let mod.info settle it.
			settled[near] = true
			msg := "mod ID " + r.ID + " is enabled, and " + itemTitle[by] + " spells it " + near + " on its Workshop page"
			if s.ContentPath != "" && !folderGone {
				msg += "; its mod.info isn't in the Workshop content folder to check which one the server loads"
			} else {
				msg += "; set the server's Workshop content folder so pzmod can check which one the server loads"
			}
			report.AddFinding(domain.SeverityInfo, domain.CodeIDSpelling, raw, msg)
			continue
		case pageOnly[r.ID] != "":
			// The page names it but the download doesn't: either the page is
			// wrong or the download predates the mod (the server fetches
			// updates when it restarts).
			f.Message = "mod ID " + r.ID + " is enabled, and " + itemTitle[pageOnly[r.ID]] + "'s Workshop page lists it, but none of its downloaded mod.info files declare it" +
				"; if the download is out of date, the server fetches the update when it restarts"
		default:
			f.Message += mayComeFrom(noModID)
		}
		report.Add(f)
	}
	// One finding per problem: a mod the findings above already cover (a
	// rewrite will enable it, or its spelling is in question) gets no "not
	// enabled" finding of its own.
	for _, f := range unused {
		if !settled[f.Subject] {
			report.Add(f)
		}
	}

	// Clash detection: two or more installed items load the same mod ID on a
	// build they share (an item's other-build alternative never clashes).
	var clashIDs []string
	clashItems := map[string][]string{}
	for id, byBuild := range loadsOn {
		for _, items := range byBuild {
			if items = domain.Dedupe(items); len(items) >= 2 && len(items) > len(clashItems[id]) {
				clashItems[id] = items
			}
		}
		if len(clashItems[id]) >= 2 {
			clashIDs = append(clashIDs, id)
		}
	}
	sort.Strings(clashIDs)
	for _, id := range clashIDs {
		report.AddFinding(domain.SeverityWarning, domain.CodeModIDClash, id,
			fmt.Sprintf("mod ID %s is declared by %d items (%s); the server loads only one of them",
				id, len(clashItems[id]), strings.Join(clashItems[id], ", ")))
	}

	// Missing dependencies: an item's required children that aren't installed.
	if err := s.appendMissingDeps(ctx, items, installedItems, &report); err != nil {
		return report, err
	}

	// Build compatibility warnings.
	for _, f := range build.CompatWarnings(b, items) {
		if !unloadable[f.Subject] { // the mod.info finding already says it, more precisely
			report.Add(f)
		}
	}

	return report, nil
}

func (s *Services) appendMissingDeps(ctx context.Context, items []steam.WorkshopItem, installed map[string]bool, report *domain.Report) error {
	var childIDs []string
	seen := map[string]bool{}
	for _, item := range items {
		for _, c := range item.GetChildIDs() {
			if !seen[c] {
				seen[c] = true
				childIDs = append(childIDs, c)
			}
		}
	}
	if len(childIDs) == 0 {
		return nil
	}

	children, _, err := s.Steam.GetDetails(ctx, childIDs)
	if err != nil {
		return err
	}
	childByID := map[string]steam.WorkshopItem{}
	for _, c := range children {
		childByID[c.PublishedFileID] = c
	}

	for _, item := range items {
		for _, c := range item.GetChildIDs() {
			if installed[c] {
				continue
			}
			depName := c
			if ci, ok := childByID[c]; ok {
				depName = title(ci)
			}
			report.AddFinding(domain.SeverityError, domain.CodeMissingDependency, c,
				"missing dependency "+depName+" ("+c+") required by "+title(item))
		}
	}
	return nil
}

func title(item steam.WorkshopItem) string {
	if item.Title != "" {
		return item.Title
	}
	return item.PublishedFileID
}

// LocalChecks runs the checks that need nothing but the config itself, no
// Steam Workshop data: today, the workshop-pinned Mods= entries. Validate
// includes them; use LocalChecks directly when the Workshop cannot be reached,
// so a config can still be repaired offline.
func LocalChecks(sm domain.ServerMods, b build.Build) domain.Report {
	var report domain.Report
	addPinnedFindings(&report, sm, b, nil)
	return report
}

// addPinnedFindings adds one error per workshop-pinned Mods= entry. The game
// removes every backslash, so "100100\X" is read as "100100X" and never loads.
// provided reports whether an installed item provides the mod (by declaring it,
// or because the pin names an installed item); nil means unknown, as offline.
func addPinnedFindings(report *domain.Report, sm domain.ServerMods, b build.Build, provided func(id, workshop string) bool) {
	loads := map[string]string{} // mod ID -> first entry for it that loads
	for _, raw := range sm.Mods {
		if r := domain.ParseModRef(raw); r.ID != "" && !r.Pinned() {
			if _, ok := loads[r.ID]; !ok {
				loads[r.ID] = strings.TrimSpace(raw)
			}
		}
	}
	for _, raw := range sm.Mods {
		r := domain.ParseModRef(raw)
		if !r.Pinned() {
			continue
		}
		unprovided := provided != nil && !provided(r.ID, r.Workshop)
		report.AddFinding(domain.SeverityError, domain.CodePinnedModRef, raw,
			pinnedMessage(strings.TrimSpace(raw), r.ID, domain.ModToken(r.ID, b.ExplicitTokens()), loads[r.ID], unprovided, b))
	}
}

// pinnedMessage explains why a workshop-pinned Mods= entry does not load, in
// the terms the game uses, and says what to do: write want instead, or remove
// it when twin (another entry for the same mod that loads) already enables it.
// unprovided means no installed item provides the mod at all.
func pinnedMessage(raw, id, want, twin string, unprovided bool, b build.Build) string {
	msg := fmt.Sprintf("Mods= entry %s does not load on Build 42.20 or later (the server reads it as %s)",
		raw, strings.ReplaceAll(raw, `\`, ""))
	if b == build.B41 {
		msg = fmt.Sprintf("Mods= entry %s names a Workshop ID; Build 41 uses the plain mod ID", raw)
	}
	switch {
	case twin != "":
		return msg + fmt.Sprintf("; %s is already enabled by %s, so remove it", id, twin)
	case unprovided:
		return msg + fmt.Sprintf("; write it as %s, though no installed Workshop item provides %s either", want, id)
	default:
		return msg + "; write it as " + want
	}
}

// noModIDMessage explains an item that declares no mod ID, and what would let
// pzmod find it: the game reads the ID from the mod's mod.info, which pzmod
// can read too once it knows the server's Workshop content folder.
func noModIDMessage(item steam.WorkshopItem, folderGone bool) string {
	switch {
	case folderGone:
		return title(item) + " declares no Mod ID on its Workshop page, and the Workshop content folder isn't available to read its mod.info"
	case !item.LocalChecked:
		return title(item) + " declares no Mod ID on its Workshop page; set the server's Workshop content folder so pzmod can read the mod's mod.info"
	case !item.LocalFound:
		return title(item) + " declares no Mod ID on its Workshop page and isn't downloaded in the Workshop content folder yet"
	default:
		return title(item) + " declares no Mod ID on its Workshop page, and its download has no mod.info the server would load"
	}
}

// unloadableMessage explains a downloaded item whose files hold no mod.info
// that b's loader reads: Build 42 needs one in a version folder (42, 42.13,
// ...) or common/, Build 41 one directly in the mod folder. The game skips
// such a mod, so it never loads.
func unloadableMessage(item steam.WorkshopItem, b build.Build) string {
	switch b {
	case build.B42:
		return title(item) + " only has a Build 41 mod.info (none in a 42 or common folder), so a Build 42 server won't load it"
	case build.B41:
		return title(item) + " only has a Build 42 mod.info, so a Build 41 server won't load it"
	default:
		return title(item) + " is downloaded but has no mod.info the game would load"
	}
}

// nearMatch finds a declared mod ID that differs from id only in case or a
// "workshop/" prefix (some Build 42 mod.info files declare "1299328280/X"),
// and one item that declares it.
func nearMatch(id string, declaredBy map[string][]string) (string, string) {
	key := nearKey(id)
	var found []string
	for d := range declaredBy {
		if d != id && nearKey(d) == key {
			found = append(found, d)
		}
	}
	if len(found) == 0 {
		return "", ""
	}
	sort.Strings(found)
	return found[0], declaredBy[found[0]][0]
}

// nearKey is steam.MatchKey: case, BBCode (old pzmod versions could write
// "[b]X[/b]" into Mods=) and a numeric Workshop prefix are ignored.
func nearKey(id string) string { return steam.MatchKey(id) }

// otherFormOf records, for an ID a mod folder declares in a file this build
// doesn't read, the item and the ID the folder loads instead.
// otherBuildOf records, for an ID only another build loads, the item and that
// build's name.
type otherBuildOf struct{ item, build string }

type otherFormOf struct {
	item, to string
	older    bool   // the ID is only in version folders older than the one read
	version  string // that version folder ("42.16")
}

// buildsLoading returns the builds (41, 42) on which item loads mod ID id: per
// its mod.info files when known, else (page only) the profile's build, or
// both when that is unknown.
func buildsLoading(item steam.WorkshopItem, id string, b build.Build) []int {
	var out []int
	for _, lm := range item.LocalMods {
		if lm.B41ID == id && b != build.B42 {
			out = append(out, 41)
		}
		if lm.B42ID == id && b != build.B41 {
			out = append(out, 42)
		}
	}
	if len(out) > 0 {
		return out
	}
	switch b {
	case build.B41:
		return []int{41}
	case build.B42:
		return []int{42}
	default:
		return []int{41, 42}
	}
}

// alternativesOf returns the IDs that stand for the same mod folder as id: the
// folder's two builds' IDs when the build is unknown, else just id.
func alternativesOf(item steam.WorkshopItem, id string) []string {
	for _, lm := range item.LocalMods {
		if lm.AltID != "" && (lm.ID == id || lm.AltID == id) {
			return []string{lm.ID, lm.AltID}
		}
	}
	return []string{id}
}

func anyEnabled(sm domain.ServerMods, ids []string) bool {
	for _, id := range ids {
		if sm.HasMod(id) {
			return true
		}
	}
	return false
}

func hasString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// mayComeFrom is the hint appended to "not provided" when installed items
// declare no mod ID, since the mod may well be one of theirs.
func mayComeFrom(titles []string) string {
	switch len(titles) {
	case 0:
		return ""
	case 1:
		return "; it may come from " + titles[0] + ", which declares no Mod ID"
	default:
		return fmt.Sprintf("; it may come from one of the %d installed items that declare no Mod ID", len(titles))
	}
}
