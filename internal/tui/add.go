package tui

import (
	"context"
	"fmt"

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
		if len(parsed.Maps) > 0 || len(parsed.Mods) > 1 {
			return show(NewAddSheet(it))
		}
		// Single mod, no maps: add directly.
		before := s.Cfg.ServerMods()
		sm := before.AddItem(it.PublishedFileID)
		explicit := s.ExplicitTokens()
		for _, m := range parsed.DefaultMods() {
			sm = sm.AddMod(domain.ModToken(m, explicit))
		}
		s.Cfg.ApplyServerMods(sm)
		return modsChangedMsg{toast: addedToast(itemTitle(&it), before, sm)}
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

// addedToast is the toast for an add. AddMod also rewrites a mod whose only
// entries are pinned (they never load), so the toast says when that happened
// instead of leaving it to the save diff.
func addedToast(what string, before, after domain.ServerMods) string {
	msg := "added " + what
	if n := len(before.PinnedMods()) - len(after.PinnedMods()); n > 0 {
		msg += ", fixed " + plural(n, "pinned entry", "pinned entries")
	}
	return msg + " (unsaved)"
}
