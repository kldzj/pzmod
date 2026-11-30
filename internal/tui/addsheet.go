package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/kldzj/pzmod/pkg/domain"
	"github.com/kldzj/pzmod/pkg/steam"
)

type addRow struct {
	label   string
	value   string
	isMap   bool
	on      bool
	already bool // on the server already (and loading): it stays on, the sheet only adds
	pinned  bool // on, but only as a pinned entry that never loads: applying repairs it
}

// addSheet lets the user choose which declared mods/maps an item contributes.
type addSheet struct {
	id        string
	title     string
	rows      []addRow
	cursor    int
	installed bool
}

// NewAddSheet builds the sheet from a content item's declared mods/maps and
// the server's current lists. For an item that isn't installed, rows start
// from the item's defaults; for an installed one they show what's on now.
// Mods and maps already on stay on: the sheet only adds.
func NewAddSheet(item steam.WorkshopItem, sm domain.ServerMods) Screen {
	parsed := item.Parse()
	optional, alternate := map[string]bool{}, map[string]bool{}
	for _, m := range parsed.Optional {
		optional[m] = true
	}
	for _, m := range parsed.Alternates {
		alternate[m] = true
	}
	installed := sm.HasItem(item.PublishedFileID)
	var rows []addRow
	for _, m := range parsed.Mods {
		label := m
		switch {
		case alternate[m]:
			label += " (other game build's ID)"
		case optional[m]:
			label += " (optional, not on the Workshop page)"
		}
		on := !optional[m] && !alternate[m]
		if installed {
			on = sm.HasMod(m)
		}
		already := sm.EnabledBesides(m, "") // an entry that loads
		// Only pinned entries, which never load: adding rewrites them. Not for
		// the other build's ID, which this build wouldn't load either way.
		pinned := sm.HasMod(m) && !already && !alternate[m]
		rows = append(rows, addRow{label: label, value: m, on: on || already || pinned, already: already, pinned: pinned})
	}
	for _, mp := range parsed.Maps {
		already := sm.HasMap(mp)
		rows = append(rows, addRow{label: mp, value: mp, isMap: true, on: !installed || already, already: already})
	}
	a := newAddSheetWith(item.PublishedFileID, itemTitle(&item), rows)
	a.installed = installed
	return a
}

func newAddSheetWith(id, title string, rows []addRow) *addSheet {
	return &addSheet{id: id, title: title, rows: rows}
}

func (a *addSheet) Title() string { return "Add to server" }

func (a *addSheet) Init(s *Session) tea.Cmd { return nil }

func (a *addSheet) Update(s *Session, msg tea.Msg) (Screen, tea.Cmd) {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return a, nil
	}
	switch key.String() {
	case "esc":
		return a, Pop()
	case "up", "k":
		if a.cursor > 0 {
			a.cursor--
		}
	case "down", "j":
		if a.cursor < len(a.rows)-1 {
			a.cursor++
		}
	case " ":
		if a.cursor < len(a.rows) {
			r := &a.rows[a.cursor]
			switch {
			case r.already:
				return a, Toast(r.value + " is already on")
			case r.pinned:
				return a, Toast(r.value + "'s pinned entry never loads; adding rewrites it")
			}
			r.on = !r.on
		}
	case "enter", "a":
		return a, a.apply(s)
	}
	return a, nil
}

func (a *addSheet) apply(s *Session) tea.Cmd {
	before := s.Cfg.ServerMods()
	sm := before.AddItem(a.id)
	explicit := s.ExplicitTokens()
	for _, r := range a.rows {
		if !r.on {
			continue
		}
		if r.isMap {
			sm = sm.AddMap(r.value)
		} else {
			sm = sm.AddMod(domain.ModToken(r.value, explicit))
		}
	}
	if sameLists(before, sm) { // only possible for an installed item
		return tea.Batch(Pop(), Toast(a.title+" is already installed"))
	}
	toast := addedToast(a.title, before, sm)
	s.Cfg.ApplyServerMods(sm)
	return tea.Batch(Pop(), func() tea.Msg { return modsChangedMsg{toast: toast} })
}

func (a *addSheet) View(s *Session) string {
	th := s.Theme
	var b strings.Builder
	if a.installed {
		b.WriteString(th.Subtitle.Render("\""+a.title+"\" is installed") + "\n")
		b.WriteString(th.Muted.Render("Tick what to add. What's on stays on.") + "\n\n")
	} else {
		b.WriteString(th.Subtitle.Render("Add \""+a.title+"\"?") + "\n\n")
	}
	mapsSeen := false
	for i, r := range a.rows {
		if r.isMap && !mapsSeen {
			b.WriteString("\n" + th.Muted.Render("Maps") + "\n")
			mapsSeen = true
		} else if i == 0 {
			b.WriteString(th.Muted.Render("Mods") + "\n")
		}
		box := "[ ] "
		switch {
		case r.already:
			box = th.Muted.Render("[x] ")
		case r.on:
			box = th.OK.Render("[x] ")
		}
		right := ""
		switch {
		case r.already:
			right = "already on"
		case r.pinned:
			right = "pinned, won't load: adding fixes it"
		case r.isMap:
			right = "adds to rotation"
		}
		b.WriteString(renderRow(th, s.ContentWidth(), cursorPrefix(th, i == a.cursor)+box, r.label, right, i == a.cursor) + "\n")
	}
	b.WriteString("\n" + th.Muted.Render("space: toggle   enter: add   esc: cancel"))
	return pad(b.String())
}
