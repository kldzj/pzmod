package tui

import (
	"bytes"
	"context"
	"errors"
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
