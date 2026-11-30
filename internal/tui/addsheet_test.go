package tui

import (
	"slices"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/exp/teatest"
	"github.com/kldzj/pzmod/pkg/domain"
	"github.com/kldzj/pzmod/pkg/steam"
	"github.com/kldzj/pzmod/pkg/steam/steamtest"
)

func TestAddSheetAppliesSelected(t *testing.T) {
	tm, m := openProfileModel(t, false)
	waitForText(t, tm, "Server info")

	sheet := newAddSheetWith("100", "Pack", []addRow{
		{label: "ModA", value: "ModA", isMap: false, on: true},
		{label: "ModB", value: "ModB", isMap: false, on: true},
		{label: "MapX", value: "MapX", isMap: true, on: true},
	})
	tm.Send(PushMsg{Screen: sheet})
	waitForText(t, tm, "Pack")

	tm.Send(tea.KeyMsg{Type: tea.KeyDown})
	tm.Send(tea.KeyMsg{Type: tea.KeyDown})
	tm.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(" ")}) // toggle MapX off
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	waitForText(t, tm, "added")

	sm := m.s.Cfg.ServerMods()
	if !sm.HasItem("100") || !sm.HasMod("ModA") || !sm.HasMod("ModB") {
		t.Fatalf("expected item+mods added: %+v", sm)
	}
	if sm.HasMap("MapX") {
		t.Fatal("MapX was toggled off and must not be added")
	}
}

func packItem() steam.WorkshopItem {
	return steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100", Title: "Pack",
		Description: "Mod ID: ModA\nMod ID: ModB\nMap Folder: MapX\n"}
}

// TestAddSheetInstalledItemShowsCurrentState: on an installed item the sheet
// used to start from the defaults and ignore unticks while saying "added".
// Rows now show what's on, on rows can't be unticked here, and the toast says
// what changed.
func TestAddSheetInstalledItemShowsCurrentState(t *testing.T) {
	tm, m := openProfileModelWith(t, steamtest.New(), "Mods=ModA\nWorkshopItems=100\nMap=\n")
	waitForText(t, tm, "Server info")
	tm.Send(PushMsg{Screen: NewAddSheet(packItem(), m.s.Cfg.ServerMods())})
	waitForText(t, tm, "already on")

	tm.Send(keyRune(' ')) // ModA is on: it stays on
	waitForText(t, tm, "ModA is already on")
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter}) // ModB and MapX start unticked: nothing to add
	waitForText(t, tm, "Pack is already installed")
	if m.s.Dirty() {
		t.Fatal("a no-op apply must not change the config")
	}

	tm.Send(PushMsg{Screen: NewAddSheet(packItem(), m.s.Cfg.ServerMods())})
	waitForText(t, tm, "already on")
	tm.Send(tea.KeyMsg{Type: tea.KeyDown})
	tm.Send(keyRune(' ')) // tick ModB
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	waitForText(t, tm, "added 1 mod from Pack")
	sm := m.s.Cfg.ServerMods()
	if !sm.HasMod("ModA") || !sm.HasMod("ModB") || sm.HasMap("MapX") {
		t.Errorf("got %+v; want ModA and ModB on, MapX still off", sm)
	}
}

// TestQuickAddInstalledSingleModSaysSo: adding a single-mod item that is
// already installed and on used to toast "added" as well.
func TestQuickAddInstalledSingleModSaysSo(t *testing.T) {
	fake := steamtest.New(steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100",
		Title: "Hydrocraft", Description: "Mod ID: HydroMod\n"})
	tm, m := openProfileModelWith(t, fake, "Mods=HydroMod\nWorkshopItems=100\n")
	waitForText(t, tm, "Server info")
	tm.Send(PushMsg{Screen: NewDetail("100")})
	waitForText(t, tm, "Mod ID: HydroMod")
	tm.Send(keyRune('a'))
	waitForText(t, tm, "Hydrocraft is already installed")
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC}) // nothing changed: quits without the guard
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
	if m.s.Dirty() {
		t.Error("config changed")
	}
	if _, ok := m.active().(*detail); !ok {
		t.Errorf("active screen = %T; a no-op add should stay on the detail screen", m.active())
	}
}

// TestAddSheetRows locks each row state the sheet derives from the config.
func TestAddSheetRows(t *testing.T) {
	item := steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100", Title: "Pack",
		Description: "Mod ID: ModA\nMod ID: ModB\nMap Folder: MapX\n"}
	type row struct{ on, already, pinned bool }
	cases := []struct {
		name string
		sm   domain.ServerMods
		want map[string]row
	}{
		{"not installed: item defaults", domain.ServerMods{},
			map[string]row{"ModA": {on: true}, "ModB": {on: true}, "MapX": {on: true}}},
		{"not installed, a mod another item enables", domain.ServerMods{Mods: []string{`\ModA`}, WorkshopItems: []string{"200"}},
			map[string]row{"ModA": {on: true, already: true}, "ModB": {on: true}, "MapX": {on: true}}},
		{"installed: current state", domain.ServerMods{Mods: []string{`\ModB`}, WorkshopItems: []string{"100"}, Maps: []string{"MapX"}},
			map[string]row{"ModA": {}, "ModB": {on: true, already: true}, "MapX": {on: true, already: true}}},
		{"installed, pinned entry", domain.ServerMods{Mods: []string{`100\ModA`}, WorkshopItems: []string{"100"}},
			map[string]row{"ModA": {on: true, pinned: true}, "ModB": {}, "MapX": {}}},	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := NewAddSheet(item, c.sm).(*addSheet)
			for _, r := range a.rows {
				if got := (row{r.on, r.already, r.pinned}); got != c.want[r.value] {
					t.Errorf("%s = %+v; want %+v", r.value, got, c.want[r.value])
				}
			}
		})
	}

	// A pinned entry for the other build's ID isn't forced on: repairing it
	// would write an ID this build doesn't load.
	alt := steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "300", Title: "Alt",
		Description: "Prose.\n", LocalChecked: true, LocalMods: []steam.LocalMod{{ID: "New", AltID: "Old", Declared: []string{"Old", "New"}}}}
	if p := alt.Parse(); !slices.Equal(p.Alternates, []string{"Old"}) {
		t.Fatalf("fixture: Alternates = %v; want [Old]", p.Alternates)
	}
	sheet := NewAddSheet(alt, domain.ServerMods{Mods: []string{`300\Old`}}).(*addSheet)
	var seen bool
	for _, r := range sheet.rows {
		if r.value == "Old" {
			seen = true
			if r.pinned || r.on {
				t.Errorf("alternate row = %+v; want it neither pinned-locked nor on", r)
			}
		}
	}
	if !seen {
		t.Errorf("rows = %+v; want the other build's ID listed", sheet.rows)
	}
}

// TestAddedToast locks the wording for each kind of change.
func TestAddedToast(t *testing.T) {
	base := domain.ServerMods{Mods: []string{"A"}, WorkshopItems: []string{"1"}}
	cases := []struct {
		name  string
		after domain.ServerMods
		want  string
	}{
		{"new item", domain.ServerMods{Mods: []string{"A", "B"}, WorkshopItems: []string{"1", "2"}}, "added X (unsaved)"},
		{"new item, nothing else", domain.ServerMods{Mods: []string{"A"}, WorkshopItems: []string{"1", "2"}}, "added X, no new mods or maps (unsaved)"},
		{"mods and a map on an installed item", domain.ServerMods{Mods: []string{"A", "B", "C"}, WorkshopItems: []string{"1"}, Maps: []string{"M"}}, "added 2 mods and 1 map from X (unsaved)"},
		{"one mod", domain.ServerMods{Mods: []string{"A", `\B`}, WorkshopItems: []string{"1"}}, "added 1 mod from X (unsaved)"},
		{"nothing", base, "nothing to add"},
	}
	for _, c := range cases {
		if got := addedToast("X", base, c.after); got != c.want {
			t.Errorf("%s: %q; want %q", c.name, got, c.want)
		}
	}
	pinned := domain.ServerMods{Mods: []string{`1\A`}, WorkshopItems: []string{"1"}}
	if got := addedToast("X", pinned, base); got != "fixed 1 pinned entry (unsaved)" {
		t.Errorf("repair only: %q", got)
	}
}

// TestAddSheetB42Tokens: on a Build 42 profile the sheet sees "\ID" entries as
// on, and adds new ones in that form.
func TestAddSheetB42Tokens(t *testing.T) {
	tm, m := openB42Model(t, steamtest.New(), "Mods=\\ModA\nWorkshopItems=100\nMap=\n", NewDashboard())
	waitForText(t, tm, "Server info")
	tm.Send(PushMsg{Screen: NewAddSheet(packItem(), m.s.Cfg.ServerMods())})
	waitForText(t, tm, "already on")
	tm.Send(tea.KeyMsg{Type: tea.KeyDown})
	tm.Send(keyRune(' '))
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	waitForText(t, tm, "added 1 mod from Pack")
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	waitForText(t, tm, "Quit anyway")
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
	if got := m.s.Cfg.Mods(); !slices.Equal(got, []string{`\ModA`, `\ModB`}) {
		t.Errorf("Mods = %v", got)
	}
}
