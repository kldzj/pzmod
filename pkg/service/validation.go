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

	items, missing, err := s.Steam.GetDetails(ctx, sm.WorkshopItems)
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

	for _, item := range items {
		if item.Banned {
			report.AddFinding(domain.SeverityError, domain.CodeBanned, item.PublishedFileID,
				title(item)+" is banned on the Workshop")
		}
		parsed := item.Parse()
		if !item.IsCollection() && len(parsed.Mods) == 0 {
			report.AddFinding(domain.SeverityInfo, domain.CodeNoModID, item.PublishedFileID,
				title(item)+" declares no Mod ID (you may need to set it manually)")
		}
		for _, m := range parsed.Mods {
			declaredMods[m] = true
			declaredBy[m] = append(declaredBy[m], item.PublishedFileID)
			if !sm.HasMod(m) {
				report.AddFinding(domain.SeverityWarning, domain.CodeUnusedModID, m,
					"mod ID "+m+" (from "+title(item)+") is not enabled in Mods=")
			}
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
		if r := domain.ParseModRef(raw); r.ID != "" && !r.Pinned() && !declaredMods[r.ID] {
			report.AddFinding(domain.SeverityWarning, domain.CodeUnknownModID, raw,
				"mod ID "+r.ID+" is enabled but not provided by any workshop item")
		}
	}

	// Clash detection: a mod ID declared by two or more installed items.
	var clashIDs []string
	for id, providers := range declaredBy {
		if len(providers) >= 2 {
			clashIDs = append(clashIDs, id)
		}
	}
	sort.Strings(clashIDs)
	for _, id := range clashIDs {
		report.AddFinding(domain.SeverityWarning, domain.CodeModIDClash, id,
			fmt.Sprintf("mod ID %s is declared by %d items (%s); the server loads only one of them",
				id, len(declaredBy[id]), strings.Join(declaredBy[id], ", ")))
	}

	// Missing dependencies: an item's required children that aren't installed.
	if err := s.appendMissingDeps(ctx, items, installedItems, &report); err != nil {
		return report, err
	}

	// Build compatibility warnings.
	for _, f := range build.CompatWarnings(b, items) {
		report.Add(f)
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
