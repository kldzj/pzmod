package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/kldzj/pzmod/pkg/domain"
)

// quickAdd fetches a Workshop item and adds it (plus its declared mods/maps) to
// the open config in memory. Collections route to the dependency resolver
// instead of being installed directly. The result is delivered as a toast (or a
// screen transition for collections/multi-mod items), so it works from any screen.
//
// When replaceTop is true, screen navigations use ReplaceMsg (atomic replace of
// the caller) rather than PushMsg, eliminating the Pop()+PushMsg race where a
// fast fetch causes the sheet to be pushed and immediately popped back off.
func quickAdd(s *Session, id string, replaceTop bool) tea.Cmd {
	show := func(scr Screen) tea.Msg {
		if replaceTop {
			return ReplaceMsg{Screen: scr}
		}
		return PushMsg{Screen: scr}
	}
	return s.Do(func(ctx context.Context) tea.Msg {
		items, _, err := s.Svc.Details(ctx, []string{id})
		if err != nil {
			return ErrMsg{Err: err}
		}
		if len(items) == 0 {
			return ErrMsg{Err: fmt.Errorf("item %s not found", id)}
		}
		it := items[0]
		if it.IsCollection() {
			return show(NewDeps([]string{id}))
		}
		parsed := it.Parse()
		before := s.Cfg.ServerMods()
		if len(parsed.Maps) > 0 || len(parsed.Mods) > 1 {
			return show(NewAddSheet(it, before))
		}
		// Single mod, no maps: add directly.
		sm := before.AddItem(it.PublishedFileID)
		explicit := s.ExplicitTokens()
		for _, m := range parsed.DefaultMods() {
			sm = sm.AddMod(domain.ModToken(m, explicit))
		}
		toast := addedToast(itemTitle(&it), before, sm)
		if sameLists(before, sm) { // stay where we are: nothing was added
			return ToastMsg{Text: itemTitle(&it) + " is already installed"}
		}
		s.Cfg.ApplyServerMods(sm)
		return modsChangedMsg{toast: toast}
	})
}

// fixedToast is the toast when an apply only repaired pinned entries.
func fixedToast(before, after domain.ServerMods) string {
	n := len(before.PinnedMods()) - len(after.PinnedMods())
	if n <= 0 {
		return "nothing to add"
	}
	return "fixed " + plural(n, "pinned entry", "pinned entries") + " (unsaved)"
}

// sameLists reports whether an add changed nothing.
func sameLists(a, b domain.ServerMods) bool {
	return slices.Equal(a.Mods, b.Mods) && slices.Equal(a.WorkshopItems, b.WorkshopItems) && slices.Equal(a.Maps, b.Maps)
}

// addedToast is the toast for an add, worded from what actually changed. AddMod
// also rewrites a mod whose only entries are pinned (they never load), so the
// toast says when that happened instead of leaving it to the save diff.
func addedToast(what string, before, after domain.ServerMods) string {
	var mods, maps int
	for _, t := range after.Mods {
		if !before.HasMod(domain.ParseModRef(t).ID) {
			mods++
		}
	}
	for _, mp := range after.Maps {
		if !before.HasMap(mp) {
			maps++
		}
	}
	fixed := len(before.PinnedMods()) - len(after.PinnedMods())
	var msg string
	switch {
	case len(after.WorkshopItems) > len(before.WorkshopItems) && mods == 0 && maps == 0 && fixed == 0:
		msg = "added " + what + ", no new mods or maps"
	case len(after.WorkshopItems) > len(before.WorkshopItems):
		msg = "added " + what
	case mods > 0 || maps > 0:
		var parts []string
		if mods > 0 {
			parts = append(parts, plural(mods, "mod", "mods"))
		}
		if maps > 0 {
			parts = append(parts, plural(maps, "map", "maps"))
		}
		msg = "added " + strings.Join(parts, " and ") + " from " + what
	case fixed > 0:
		return fixedToast(before, after)
	default:
		return "nothing to add"
	}
	if fixed > 0 {
		msg += ", fixed " + plural(fixed, "pinned entry", "pinned entries")
	}
	return msg + " (unsaved)"
}
