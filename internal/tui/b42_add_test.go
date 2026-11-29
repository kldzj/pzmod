package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/exp/teatest"
	"github.com/kldzj/pzmod/pkg/steam"
	"github.com/kldzj/pzmod/pkg/steam/steamtest"
	"github.com/kldzj/pzmod/pkg/store"
)

// openB42Model opens a profile whose build is b42, starting at initial.
func openB42Model(t *testing.T, fake *steamtest.Fake, iniBody string, initial Screen) (*teatest.TestModel, *model) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	st, err := store.New(store.WithRoot(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	ini := filepath.Join(t.TempDir(), "server.ini")
	if err := os.WriteFile(ini, []byte(iniBody), 0644); err != nil {
		t.Fatal(err)
	}
	p, _ := st.AddProfile(store.Profile{Name: "B42", IniPath: ini, Build: "b42"})
	_ = st.SetGlobalKey("0123456789abcdef0123456789abcdef")
	m := New(nil, st, context.Background(), initial)
	m.s.NewSteam = func(string) steam.API { return fake }
	if err := m.s.OpenProfile(p); err != nil {
		t.Fatal(err)
	}
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(100, 30))
	tm.Send(tea.WindowSizeMsg{Width: 100, Height: 30})
	return tm, m
}

// TestB42AddWritesBackslashToken locks the "\id" form for Build 42 adds. The
// pinned "100100\CoolMod" must never be written: Build 42.20 strips every
// backslash from Mods= before matching, so it reads "100100CoolMod" and the mod
// silently fails to load.
func TestB42AddWritesBackslashToken(t *testing.T) {
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100100",
			Title: "Cool Mod", Description: "Mod ID: CoolMod\n"},
	)
	tm, m := openB42Model(t, fake, "Mods=\nWorkshopItems=\nMap=\n", NewInstalled())
	waitForText(t, tm, "nothing installed yet")

	tm.Send(keyRune('a')) // add-by-ID
	waitForText(t, tm, "Workshop ID")
	for _, r := range "100100" {
		tm.Send(keyRune(r))
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter}) // single mod, no maps -> instant add
	waitForText(t, tm, "Cool Mod")

	if got := m.s.Cfg.ServerMods().Mods; len(got) != 1 || got[0] != `\CoolMod` {
		t.Errorf("B42 add must write the backslash token; Mods = %v; want [\\CoolMod]", got)
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	waitForText(t, tm, "unsaved changes")
	tm.Send(keyRune('y'))
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

// TestValidateFixPinnedModRef drives the validate screen on a B42 profile whose
// Mods= holds a pinned entry left by an older pzmod. enter must rewrite it in
// place (load order kept) to the "\id" form, then re-validate.
func TestValidateFixPinnedModRef(t *testing.T) {
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100100",
			Title: "Cool Mod", Description: "Mod ID: CoolMod\n"},
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "200200",
			Title: "Last Mod", Description: "Mod ID: ZZLast\n"},
	)
	tm, m := openB42Model(t, fake,
		"Mods=100100\\CoolMod;\\ZZLast\nWorkshopItems=100100;200200\nMap=\n", NewValidate())

	// The row shows the rewrite; the callout says why and offers the fix-all key.
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return bytes.Contains(b, []byte(`pinned 100100\CoolMod → \CoolMod`)) &&
			bytes.Contains(b, []byte("1 Mods= entry is pinned"))
	}, teatest.WithDuration(3*time.Second), teatest.WithCheckInterval(20*time.Millisecond))
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter}) // the only error, so it is selected
	waitForText(t, tm, "no problems")

	if got, want := m.s.Cfg.ServerMods().Mods, []string{`\CoolMod`, `\ZZLast`}; !reflect.DeepEqual(got, want) {
		t.Errorf("Mods = %v; want %v (rewritten in place)", got, want)
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	waitForText(t, tm, "unsaved changes")
	tm.Send(keyRune('y'))
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

// TestValidateFixAllPinned covers the usual upgrade case: every entry a v3.1.x
// pzmod wrote is pinned. F rewrites them all at once (dropping a pin whose mod
// is already enabled), and the save summary reports rewrites rather than the
// same mods added and removed.
func TestValidateFixAllPinned(t *testing.T) {
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100100",
			Title: "Cool Mod", Description: "Mod ID: CoolMod\n"},
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "200200",
			Title: "Last Mod", Description: "Mod ID: ZZLast\n"},
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "300300",
			Title: "Third Mod", Description: "Mod ID: Third\n"},
	)
	tm, m := openB42Model(t, fake,
		"Mods=100100\\CoolMod;200200\\ZZLast;\\ZZLast;300300\\Third\nWorkshopItems=100100;200200;300300\nMap=\n", NewValidate())

	waitForText(t, tm, "3 Mods= entries are pinned")
	tm.Send(keyRune('F'))
	waitForText(t, tm, "no problems")

	if got, want := m.s.Cfg.ServerMods().Mods, []string{`\CoolMod`, `\ZZLast`, `\Third`}; !reflect.DeepEqual(got, want) {
		t.Errorf("Mods = %v; want %v", got, want)
	}

	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlS})
	waitForText(t, tm, "3 rewritten")
	tm.Send(tea.KeyMsg{Type: tea.KeyEsc})
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	waitForText(t, tm, "unsaved changes")
	tm.Send(keyRune('y'))
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

// TestB42AddRepairsPinnedEntry locks that re-adding an item whose only entry is
// pinned rewrites that entry in place and says so, rather than leaving a mod
// that never loads behind a silent "added".
func TestB42AddRepairsPinnedEntry(t *testing.T) {
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100100",
			Title: "Cool Mod", Description: "Mod ID: CoolMod\n"},
	)
	tm, m := openB42Model(t, fake, "Mods=First;100100\\CoolMod;Last\nWorkshopItems=100100\nMap=\n", NewInstalled())
	waitForText(t, tm, "Cool Mod")

	tm.Send(keyRune('a')) // add-by-ID
	waitForText(t, tm, "Workshop ID")
	for _, r := range "100100" {
		tm.Send(keyRune(r))
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	waitForText(t, tm, "fixed 1 pinned entry")

	if got, want := m.s.Cfg.ServerMods().Mods, []string{"First", `\CoolMod`, "Last"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Mods = %v; want %v (pin rewritten in place)", got, want)
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	waitForText(t, tm, "unsaved changes")
	tm.Send(keyRune('y'))
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

// TestDashboardFlagsPinnedEntries locks the dashboard's local check: pinned
// entries are flagged from the config alone, with the key that fixes them.
func TestDashboardFlagsPinnedEntries(t *testing.T) {
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100100",
			Title: "Cool Mod", Description: "Mod ID: CoolMod\n"},
	)
	tm, _ := openB42Model(t, fake, "Mods=100100\\CoolMod\nWorkshopItems=100100\nMap=\n", NewDashboard())
	waitForText(t, tm, "pinned to a Workshop ID and won't load on Build 42.20+ · v: fix")
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

// TestValidatePinnedAt80Columns locks the copy most users see: at 80 columns
// the callout drops the build qualifier rather than the explanation, and a pin
// whose mod already loads from another entry says the fix removes it.
func TestValidatePinnedAt80Columns(t *testing.T) {
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100100",
			Title: "Cool Mod", Description: "Mod ID: CoolMod\n"},
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "200200",
			Title: "Last Mod", Description: "Mod ID: ZZLast\n"},
	)
	tm, _ := openB42Model(t, fake,
		"Mods=100100\\CoolMod;\\CoolMod;200200\\ZZLast\nWorkshopItems=100100;200200\nMap=\n", NewValidate())
	tm.Send(tea.WindowSizeMsg{Width: 80, Height: 24})
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return bytes.Contains(b, []byte("2 Mods= entries are pinned to a Workshop ID and won't load · F: fix all")) &&
			bytes.Contains(b, []byte(`pinned 100100\CoolMod → remove (duplicate)`)) &&
			bytes.Contains(b, []byte(`pinned 200200\ZZLast → \ZZLast`))
	}, teatest.WithDuration(3*time.Second), teatest.WithCheckInterval(20*time.Millisecond))

	// The filter matches the word the rows show.
	tm.Send(keyRune('/'))
	for _, r := range "pinned" {
		tm.Send(keyRune(r))
	}
	waitForText(t, tm, "2 errors")
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

// TestValidateFixAllWithoutPins locks that F is harmless when nothing is pinned.
func TestValidateFixAllWithoutPins(t *testing.T) {
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100100",
			Title: "Cool Mod", Description: "Mod ID: CoolMod\nMod ID: Extra\n"},
	)
	tm, m := openB42Model(t, fake, "Mods=\\CoolMod\nWorkshopItems=100100\nMap=\n", NewValidate())
	waitForText(t, tm, "not enabled") // Extra is declared but not enabled: a warning, not a pin
	tm.Send(keyRune('F'))
	waitForText(t, tm, "no pinned entries to fix")
	if m.s.Dirty() {
		t.Error("F with nothing pinned must not change the config")
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

// TestValidateOfflineStillFixesPins locks the offline path the dashboard's
// "v: fix" promises: when the Workshop cannot be reached, the Validate screen
// stays open with the pinned entries (found from the config alone) and F still
// fixes them, instead of closing on the error.
func TestValidateOfflineStillFixesPins(t *testing.T) {
	fake := steamtest.New()
	fake.DetailsErr = errors.New("network is unreachable")
	tm, m := openB42Model(t, fake, "Mods=100100\\CoolMod;\\Other\nWorkshopItems=100100\nMap=\n", NewValidate())
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return bytes.Contains(b, []byte("only checks that need no Workshop data ran")) &&
			bytes.Contains(b, []byte(`pinned 100100\CoolMod → \CoolMod`))
	}, teatest.WithDuration(3*time.Second), teatest.WithCheckInterval(20*time.Millisecond))
	tm.Send(keyRune('F'))
	// The screen stays open (still offline) and the success toast is not
	// replaced by the same error again.
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return bytes.Contains(b, []byte("no problems found by the local checks")) &&
			bytes.Contains(b, []byte("rewrote 1 pinned entry"))
	}, teatest.WithDuration(3*time.Second), teatest.WithCheckInterval(20*time.Millisecond))
	if got, want := m.s.Cfg.ServerMods().Mods, []string{`\CoolMod`, `\Other`}; !reflect.DeepEqual(got, want) {
		t.Errorf("Mods = %v; want %v", got, want)
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	waitForText(t, tm, "unsaved changes")
	tm.Send(keyRune('y'))
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

// TestValidateNotesUninstalledItem locks the row cue for a pin whose item is
// not installed, so the TUI says what the CLI message says.
func TestValidateNotesUninstalledItem(t *testing.T) {
	tm, _ := openB42Model(t, steamtest.New(), "Mods=999\\Ghost\nWorkshopItems=\nMap=\n", NewValidate())
	waitForText(t, tm, `pinned 999\Ghost → \Ghost (item 999 not installed)`)
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

// TestDepsRepairsPinnedEntries locks the dependency resolver's side of "adding
// again repairs pins": a requested item that is already installed, but whose
// entry is pinned, has no row to add, yet applying rewrites the pin; and a new
// item's installed, pinned dependency is rewritten alongside it.
func TestDepsRepairsPinnedEntries(t *testing.T) {
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100",
			Title: "Core Library", Description: "Mod ID: CoreLib\n"},
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "200",
			Title: "Weapons Pack", Description: "Mod ID: Weapons\n",
			Children: []steam.WorkshopItemChild{{PublishedFileID: "100"}}},
	)

	t.Run("installed item only", func(t *testing.T) {
		tm, m := openB42Model(t, fake, "Mods=100\\CoreLib\nWorkshopItems=100\nMap=\n", NewDeps([]string{"100"}))
		waitForText(t, tm, "1 pinned Mods= entry will be fixed")
		tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
		waitForText(t, tm, "fixed 1 pinned entry")
		if got, want := m.s.Cfg.ServerMods().Mods, []string{`\CoreLib`}; !reflect.DeepEqual(got, want) {
			t.Errorf("Mods = %v; want %v", got, want)
		}
		tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
		waitForText(t, tm, "unsaved changes")
		tm.Send(keyRune('y'))
		tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
	})

	t.Run("dead pin next to an entry that loads", func(t *testing.T) {
		tm, m := openB42Model(t, fake, "Mods=100\\CoreLib;\\CoreLib\nWorkshopItems=100\nMap=\n", NewDeps([]string{"100"}))
		waitForText(t, tm, "1 pinned Mods= entry will be fixed")
		tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
		waitForText(t, tm, "fixed 1 pinned entry")
		if got, want := m.s.Cfg.ServerMods().Mods, []string{`\CoreLib`}; !reflect.DeepEqual(got, want) {
			t.Errorf("Mods = %v; want %v", got, want)
		}
		tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
		waitForText(t, tm, "unsaved changes")
		tm.Send(keyRune('y'))
		tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
	})

	t.Run("new item with a pinned dependency", func(t *testing.T) {
		tm, m := openB42Model(t, fake, "Mods=100\\CoreLib\nWorkshopItems=100\nMap=\n", NewDeps([]string{"200"}))
		waitForText(t, tm, "also fixes 1 pinned Mods= entry")
		tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
		waitForText(t, tm, "added 1 item(s), fixed 1 pinned entry")
		if got, want := m.s.Cfg.ServerMods().Mods, []string{`\CoreLib`, `\Weapons`}; !reflect.DeepEqual(got, want) {
			t.Errorf("Mods = %v; want %v", got, want)
		}
		tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
		waitForText(t, tm, "unsaved changes")
		tm.Send(keyRune('y'))
		tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
	})
}

// TestLongToastFitsNarrowTerminal locks that a toast naming a long pinned
// entry is truncated to the terminal width instead of widening the frame.
func TestLongToastFitsNarrowTerminal(t *testing.T) {
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "2392709901",
			Title: "Long", Description: "Mod ID: tsarslib_really_long_name\n"},
	)
	tm, m := openB42Model(t, fake,
		"Mods=2392709901\\tsarslib_really_long_name\nWorkshopItems=2392709901\nMap=\n", NewValidate())
	tm.Send(tea.WindowSizeMsg{Width: 60, Height: 20})
	waitForText(t, tm, "F: fix all")
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	waitForText(t, tm, "rewrote")
	for i, line := range strings.Split(m.View(), "\n") {
		if w := lipgloss.Width(line); w > 60 {
			t.Errorf("line %d is %d columns wide at a 60-column terminal: %q", i, w, stripANSI(line))
		}
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	waitForText(t, tm, "unsaved changes")
	tm.Send(keyRune('y'))
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

// TestValidateUnknownModAsksFirst locks that the "not provided" fix asks before
// removing: the mod may be a local one or come from an item whose page lists
// no Mod ID, and removing a working mod is the worst outcome.
func TestValidateUnknownModAsksFirst(t *testing.T) {
	fake := steamtest.New(steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100",
		Title: "Cool Mod", Description: "Mod ID: CoolMod\n"})
	tm, m := openB42Model(t, fake, "Mods=\\CoolMod;\\Ghost\nWorkshopItems=100\nMap=\n", NewValidate())
	waitForText(t, tm, "Ghost is enabled but not provided")
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	waitForText(t, tm, "Remove Ghost from Mods=?")
	if got := m.s.Cfg.ServerMods().Mods; !reflect.DeepEqual(got, []string{`\CoolMod`, `\Ghost`}) {
		t.Fatalf("Mods changed before confirming: %v", got)
	}
	tm.Send(keyRune('y'))
	waitForText(t, tm, "removed Ghost")
	if got := m.s.Cfg.ServerMods().Mods; !reflect.DeepEqual(got, []string{`\CoolMod`}) {
		t.Errorf("Mods = %v; want [\\CoolMod]", got)
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	waitForText(t, tm, "unsaved changes")
	tm.Send(keyRune('y'))
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

// TestValidateSetsWorkshopFolder is #41 in the terminal app: the callout points
// at w, the folder is saved to the profile, and validation re-runs reading the
// mod ID from mod.info, so the false warnings go away.
func TestValidateSetsWorkshopFolder(t *testing.T) {
	fake := steamtest.New(steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "3453580134",
		Title: "Right Click To Wear", Description: "Right click on any wearable item to equip it.\n"})
	content := t.TempDir()
	dir := filepath.Join(content, "3453580134", "mods", "DelranClickToWear", "42")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mod.info"), []byte("name=Right Click To Wear\nid=DELRAN_CLICK_TO_WEAR\n"), 0644); err != nil {
		t.Fatal(err)
	}
	tm, m := openB42Model(t, fake, "Mods=\\DELRAN_CLICK_TO_WEAR\nWorkshopItems=3453580134\nMap=\n", NewValidate())
	waitForText(t, tm, "w: read mod.info from the Workshop content folder")
	tm.Send(keyRune('w'))
	waitForText(t, tm, "The folder the server downloads mods into")
	for _, r := range content {
		tm.Send(keyRune(r))
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return bytes.Contains(b, []byte("no problems found"))
	}, teatest.WithDuration(3*time.Second), teatest.WithCheckInterval(20*time.Millisecond))
	if got, _ := m.s.Store.Profile(m.s.Profile.ID); got.WorkshopContentPath != content {
		t.Errorf("stored Workshop path = %q; want %q", got.WorkshopContentPath, content)
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

// TestValidateFooterSurvivesCallouts locks the layout: with a long list and
// both callouts showing at 80x24, the counts and key hints stay on screen.
func TestValidateFooterSurvivesCallouts(t *testing.T) {
	fake := steamtest.New(steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100",
		Title: "Footerless", Description: "Prose.\n"})
	mods := []string{`100\P1`, `100\P2`}
	for i := 0; i < 40; i++ {
		mods = append(mods, fmt.Sprintf(`\Unknown%02d`, i))
	}
	tm, m := openB42Model(t, fake, "Mods="+strings.Join(mods, ";")+"\nWorkshopItems=100\nMap=\n", NewValidate())
	tm.Send(tea.WindowSizeMsg{Width: 80, Height: 24})
	waitForText(t, tm, "w: set Workshop folder")
	view := m.View()
	if lines := strings.Count(view, "\n") + 1; lines > 24 {
		t.Errorf("frame is %d lines at a 24-line terminal", lines)
	}
	for _, want := range []string{"entries are pinned", "no Mod ID", "errors", "esc"} {
		if !strings.Contains(stripANSI(view), want) {
			t.Errorf("footer line with %q was cut off:\n%s", want, stripANSI(view))
		}
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

// TestAddSheetLeavesOptionalExtrasOff locks the add side of mod.info reading:
// an extra the item ships but its page doesn't name is listed, labelled and
// unticked, so adding the item enables only what its author intends.
func TestAddSheetLeavesOptionalExtrasOff(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	content := t.TempDir()
	for _, id := range []string{"Main", "Main_test"} {
		dir := filepath.Join(content, "100100", "mods", id, "42")
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "mod.info"), []byte("id="+id+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.New(store.WithRoot(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	ini := filepath.Join(t.TempDir(), "server.ini")
	if err := os.WriteFile(ini, []byte("Mods=\nWorkshopItems=\nMap=\n"), 0644); err != nil {
		t.Fatal(err)
	}
	p, _ := st.AddProfile(store.Profile{Name: "B42", IniPath: ini, Build: "b42", WorkshopContentPath: content})
	_ = st.SetGlobalKey("0123456789abcdef0123456789abcdef")
	fake := steamtest.New(steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100100",
		Title: "With Extras", Description: "Mod ID: Main\n"})
	m := New(nil, st, context.Background(), NewInstalled())
	m.s.NewSteam = func(string) steam.API { return fake }
	if err := m.s.OpenProfile(p); err != nil {
		t.Fatal(err)
	}
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(100, 30))
	tm.Send(tea.WindowSizeMsg{Width: 100, Height: 30})
	waitForText(t, tm, "nothing installed yet")

	tm.Send(keyRune('a'))
	waitForText(t, tm, "Workshop ID")
	for _, r := range "100100" {
		tm.Send(keyRune(r))
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	waitForText(t, tm, "Main_test (optional, not on the Workshop page)")
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter}) // apply as prefilled
	waitForText(t, tm, "added With Extras")
	if got, want := m.s.Cfg.ServerMods().Mods, []string{`\Main`}; !reflect.DeepEqual(got, want) {
		t.Errorf("Mods = %v; want %v (the optional extra stays off)", got, want)
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	waitForText(t, tm, "unsaved changes")
	tm.Send(keyRune('y'))
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

// openAdHoc opens a config the way `pzmod --file` does: its profile is not in
// the store, so nothing can be saved to it.
func openAdHoc(t *testing.T, fake *steamtest.Fake, iniBody string, p store.Profile, initial Screen, w, h int) (*teatest.TestModel, *model) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	st, err := store.New(store.WithRoot(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	ini := filepath.Join(t.TempDir(), "server.ini")
	if err := os.WriteFile(ini, []byte(iniBody), 0644); err != nil {
		t.Fatal(err)
	}
	_ = st.SetGlobalKey("0123456789abcdef0123456789abcdef")
	p.ID, p.IniPath = store.EphemeralProfileID(ini), ini
	m := New(nil, st, context.Background(), initial)
	m.s.NewSteam = func(string) steam.API { return fake }
	if err := m.s.OpenProfile(p); err != nil {
		t.Fatal(err)
	}
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(w, h))
	tm.Send(tea.WindowSizeMsg{Width: w, Height: h})
	return tm, m
}

func footerlessContent(t *testing.T, item, id string) string {
	t.Helper()
	content := t.TempDir()
	dir := filepath.Join(content, item, "mods", id, "42")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mod.info"), []byte("id="+id+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	return content
}

// TestWorkshopFolderAdHocSession locks `pzmod --file`: there is no stored
// profile to save to, so the folder applies to this session and says so.
func TestWorkshopFolderAdHocSession(t *testing.T) {
	fake := steamtest.New(steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "3453580134",
		Title: "Right Click To Wear", Description: "Prose.\n"})
	content := footerlessContent(t, "3453580134", "DELRAN_CLICK_TO_WEAR")
	tm, m := openAdHoc(t, fake, "Mods=\\DELRAN_CLICK_TO_WEAR\nWorkshopItems=3453580134\nMap=\n",
		store.Profile{Name: "server.ini", Build: "b42"}, NewValidate(), 100, 30)
	waitForText(t, tm, "↵ set folder")
	tm.Send(keyRune('w'))
	waitForText(t, tm, "The folder the server downloads mods into")
	for _, r := range content {
		tm.Send(keyRune(r))
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return bytes.Contains(b, []byte("for this session only")) && bytes.Contains(b, []byte("no problems found"))
	}, teatest.WithDuration(3*time.Second), teatest.WithCheckInterval(20*time.Millisecond))
	if m.s.Profile.WorkshopContentPath != content {
		t.Errorf("session folder = %q; want %q", m.s.Profile.WorkshopContentPath, content)
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

// TestFolderSetItemMissing locks the copy when the folder is set but the item
// isn't downloaded there: no "set folder" offer, no callout, and the row is
// manual.
func TestFolderSetItemMissing(t *testing.T) {
	fake := steamtest.New(steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "3453580134",
		Title: "Right Click To Wear", Description: "Prose.\n"})
	tm, m := openAdHoc(t, fake, "Mods=\nWorkshopItems=3453580134\nMap=\n",
		store.Profile{Name: "server.ini", Build: "b42", WorkshopContentPath: t.TempDir()}, NewValidate(), 100, 30)
	waitForText(t, tm, "isn't downloaded")
	view := stripANSI(m.View())
	if strings.Contains(view, "set folder") || strings.Contains(view, "w: read mod.info") || !strings.Contains(view, "manual") {
		t.Errorf("with a folder set, the row should be manual and offer no folder fix:\n%s", view)
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

// TestRemoveConfirmFitsNarrowTerminal locks that the remove question wraps.
func TestRemoveConfirmFitsNarrowTerminal(t *testing.T) {
	fake := steamtest.New(steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100100",
		Title: "Cool Mod", Description: "Mod ID: CoolMod\n"})
	tm, m := openAdHoc(t, fake, "Mods=\\CoolMod;\\Ghost\nWorkshopItems=100100\nMap=\n",
		store.Profile{Name: "server.ini", Build: "b42"}, NewValidate(), 60, 20)
	waitForText(t, tm, "↵ remove")
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	waitForText(t, tm, "Remove Ghost")
	for i, line := range strings.Split(m.View(), "\n") {
		if w := lipgloss.Width(line); w > 60 {
			t.Errorf("line %d is %d columns at a 60-column terminal: %q", i, w, stripANSI(line))
		}
	}
	tm.Send(keyRune('n'))
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

// TestWorkshopFolderConfirmsEmptyFolder locks the second chance before keeping
// a folder that holds none of the installed items.
func TestWorkshopFolderConfirmsEmptyFolder(t *testing.T) {
	fake := steamtest.New(steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "3453580134",
		Title: "Right Click To Wear", Description: "Prose.\n"})
	empty := t.TempDir()
	tm, m := openB42Model(t, fake, "Mods=\nWorkshopItems=3453580134\nMap=\n", NewWorkshopFolder())
	waitForText(t, tm, "The folder the server downloads mods into")
	for _, r := range empty {
		tm.Send(keyRune(r))
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	waitForText(t, tm, "None of the 1 installed items are in this folder.")
	if m.s.Profile.WorkshopContentPath != "" {
		t.Fatal("saved before the second enter")
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	waitForText(t, tm, "reading mod.info from")
	if got, _ := m.s.Store.Profile(m.s.Profile.ID); got.WorkshopContentPath != empty {
		t.Errorf("stored folder = %q; want %q", got.WorkshopContentPath, empty)
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

// TestValidateOffersRewriteFromModInfo locks the fix for an enabled ID the
// item's mod.info spells differently: the row rewrites it in place (y only),
// instead of offering to remove a mod that is installed.
func TestValidateOffersRewriteFromModInfo(t *testing.T) {
	content := footerlessContent(t, "1299328280", "ToadTraits")
	_ = os.WriteFile(filepath.Join(content, "1299328280", "mods", "ToadTraits", "42", "mod.info"), []byte("id=1299328280/ToadTraits\n"), 0644)
	fake := steamtest.New(steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "1299328280",
		Title: "More Traits", Description: "Mod ID: ToadTraits\n"})
	tm, m := openAdHoc(t, fake, "Mods=A;\\ToadTraits;B\nWorkshopItems=1299328280\nMap=\n",
		store.Profile{Name: "server.ini", Build: "b42", WorkshopContentPath: content}, NewValidate(), 100, 30)
	waitForText(t, tm, "should be \\1299328280/ToadTraits")
	// A and B are "not provided"; move to the ToadTraits rewrite row.
	for i := 0; i < 3; i++ {
		if strings.Contains(stripANSI(m.View()), "▸ WARN  Mods= entry \\ToadTraits") {
			break
		}
		tm.Send(keyRune('j'))
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.Contains(stripANSI(m.View()), "↵ rewrite") {
		t.Error("the rewrite row should say what enter does")
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	waitForText(t, tm, "Rewrite \\ToadTraits as \\1299328280/ToadTraits?")
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter}) // enter must not confirm this one
	time.Sleep(100 * time.Millisecond)
	if got := m.s.Cfg.ServerMods().Mods; !reflect.DeepEqual(got, []string{"A", `\ToadTraits`, "B"}) {
		t.Fatalf("enter confirmed the rewrite: %v", got)
	}
	tm.Send(keyRune('y'))
	waitForText(t, tm, "rewrote \\ToadTraits as \\1299328280/ToadTraits")
	if got, want := m.s.Cfg.ServerMods().Mods, []string{"A", `\1299328280/ToadTraits`, "B"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Mods = %v; want %v (rewritten in place)", got, want)
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	waitForText(t, tm, "unsaved changes")
	tm.Send(keyRune('y'))
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

// TestMissingSavedFolderOffersFix locks that a saved folder that is gone (an
// unmounted disk) is treated like an unset one: callout, "set folder" and w.
func TestMissingSavedFolderOffersFix(t *testing.T) {
	fake := steamtest.New(steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "3453580134",
		Title: "Right Click To Wear", Description: "Prose.\n"})
	tm, _ := openAdHoc(t, fake, "Mods=\nWorkshopItems=3453580134\nMap=\n",
		store.Profile{Name: "server.ini", Build: "b42", WorkshopContentPath: filepath.Join(t.TempDir(), "unmounted")}, NewValidate(), 100, 30)
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return bytes.Contains(b, []byte("content folder set for this server")) && bytes.Contains(b, []byte("↵ set folder"))
	}, teatest.WithDuration(3*time.Second), teatest.WithCheckInterval(20*time.Millisecond))
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

// TestSpellingNoteOpensFolderScreen locks the fix for a page-only spelling
// difference: read mod.info (set the folder), never remove the entry.
func TestSpellingNoteOpensFolderScreen(t *testing.T) {
	fake := steamtest.New(steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "1299328280",
		Title: "More Traits", Description: "Mod ID: 1299328280/ToadTraits\n"})
	tm, m := openAdHoc(t, fake, "Mods=ToadTraits\nWorkshopItems=1299328280\nMap=\n",
		store.Profile{Name: "server.ini", Build: "b41"}, NewValidate(), 100, 30)
	waitForText(t, tm, "↵ set folder")
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	waitForText(t, tm, "The folder the server downloads mods into")
	if got := m.s.Cfg.ServerMods().Mods; !reflect.DeepEqual(got, []string{"ToadTraits"}) {
		t.Errorf("Mods = %v; want the entry untouched", got)
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

// TestDetailFitsNarrowTerminal locks that long ID lists wrap on the Detail
// screen (More Traits with no build set lists eight IDs over three lines).
func TestDetailFitsNarrowTerminal(t *testing.T) {
	content := t.TempDir()
	for _, id := range []string{"ToadTraits", "ToadTraitsDisablePrepared", "ToadTraitsDisableSpec", "ToadTraitsDynamic"} {
		dir := filepath.Join(content, "1299328280", "mods", id)
		_ = os.MkdirAll(filepath.Join(dir, "42"), 0755)
		_ = os.WriteFile(filepath.Join(dir, "mod.info"), []byte("id="+id+"\n"), 0644)
		_ = os.WriteFile(filepath.Join(dir, "42", "mod.info"), []byte("id=1299328280/"+id+"\n"), 0644)
	}
	fake := steamtest.New(steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "1299328280",
		Title: "More Traits", Description: "Mod ID: ToadTraits\n"})
	tm, m := openAdHoc(t, fake, "Mods=\nWorkshopItems=\nMap=\n",
		store.Profile{Name: "server.ini", WorkshopContentPath: content}, NewDetail("1299328280"), 60, 24)
	waitForText(t, tm, "other build")
	view := m.View()
	lines := strings.Split(view, "\n")
	for i, line := range lines {
		if w := lipgloss.Width(line); w > 60 {
			t.Errorf("line %d is %d columns at a 60-column terminal: %q", i, w, stripANSI(line))
		}
	}
	// The wrapped ID lines must not push the footer off the screen.
	if len(lines) > 24 || !strings.Contains(stripANSI(view), "esc: back") {
		t.Errorf("frame is %d lines at a 24-line terminal (footer shown: %v)", len(lines), strings.Contains(stripANSI(view), "esc: back"))
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

// TestWorkshopFolderKeepsFolderNotCreatedYet locks that a fresh server's
// folder, which appears only on its first mod download, can be kept after a
// second enter.
func TestWorkshopFolderKeepsFolderNotCreatedYet(t *testing.T) {
	fake := steamtest.New(steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "3453580134",
		Title: "Right Click To Wear", Description: "Prose.\n"})
	future := filepath.Join(t.TempDir(), "steamapps", "workshop", "content", "108600")
	tm, m := openB42Model(t, fake, "Mods=\nWorkshopItems=3453580134\nMap=\n", NewWorkshopFolder())
	waitForText(t, tm, "The folder the server downloads mods into")
	for _, r := range future {
		tm.Send(keyRune(r))
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	waitForText(t, tm, "doesn't exist yet")
	if m.s.Profile.WorkshopContentPath != "" {
		t.Fatal("saved before the second enter")
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	waitForText(t, tm, "Workshop content folder kept")
	if got, _ := m.s.Store.Profile(m.s.Profile.ID); got.WorkshopContentPath != future {
		t.Errorf("stored folder = %q; want %q", got.WorkshopContentPath, future)
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

// TestValidateTwinEntryIsARemoval locks that an entry whose rewrite target is
// already enabled is offered, confirmed and reported as a removal.
func TestValidateTwinEntryIsARemoval(t *testing.T) {
	content := t.TempDir()
	dir := filepath.Join(content, "100", "mods", "Wallpapers")
	_ = os.MkdirAll(filepath.Join(dir, "42"), 0755)
	_ = os.WriteFile(filepath.Join(dir, "mod.info"), []byte("id=Wallpapers\n"), 0644)
	_ = os.WriteFile(filepath.Join(dir, "42", "mod.info"), []byte("id=WallpapersB42\n"), 0644)
	fake := steamtest.New(steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100",
		Title: "Wallpapers", Description: "Mod ID: Wallpapers\n"})
	tm, m := openAdHoc(t, fake, "Mods=\\Wallpapers;\\WallpapersB42\nWorkshopItems=100\nMap=\n",
		store.Profile{Name: "server.ini", Build: "b42", WorkshopContentPath: content}, NewValidate(), 120, 30)
	waitForText(t, tm, "↵ remove")
	if strings.Contains(stripANSI(m.View()), "↵ rewrite") {
		t.Error("a twin entry is not a rewrite")
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	waitForText(t, tm, "Remove \\Wallpapers from Mods=?")
	tm.Send(keyRune('y'))
	waitForText(t, tm, "WallpapersB42 is already enabled")
	if got := m.s.Cfg.ServerMods().Mods; !reflect.DeepEqual(got, []string{`\WallpapersB42`}) {
		t.Errorf("Mods = %v; want only \\WallpapersB42", got)
	}
}

// TestWorkshopFolderRejectsFile locks that a file is never kept as the
// folder, not even after a second enter.
func TestWorkshopFolderRejectsFile(t *testing.T) {
	fake := steamtest.New(steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "3453580134",
		Title: "Right Click To Wear", Description: "Prose.\n"})
	file := filepath.Join(t.TempDir(), "servertest.ini")
	_ = os.WriteFile(file, []byte("Mods=\n"), 0644)
	tm, m := openB42Model(t, fake, "Mods=\nWorkshopItems=3453580134\nMap=\n", NewWorkshopFolder())
	waitForText(t, tm, "The folder the server downloads mods into")
	for _, r := range file {
		tm.Send(keyRune(r))
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	waitForText(t, tm, "That's a file, not a folder.")
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	time.Sleep(150 * time.Millisecond)
	if got, _ := m.s.Store.Profile(m.s.Profile.ID); got.WorkshopContentPath != "" {
		t.Errorf("stored folder = %q; want nothing saved", got.WorkshopContentPath)
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}
