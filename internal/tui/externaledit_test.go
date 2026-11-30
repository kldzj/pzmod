package tui

import (
	"os"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// TestSaveKeepsExternalChanges: the file changed on disk while the app had it
// open (the game server rewrites it on start). Saving used to write the stale
// copy over those changes; now it adds the session's edits to the current file.
func TestSaveKeepsExternalChanges(t *testing.T) {
	tm, m := openProfileModel(t, true) // dirty: Mods=SomeMod
	path := m.s.Profile.IniPath
	waitForText(t, tm, "Server info")
	external := "PublicName=Renamed outside\nMods=\nWorkshopItems=\nPVP=false\n"
	if err := os.WriteFile(path, []byte(external), 0644); err != nil {
		t.Fatal(err)
	}

	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlS})
	waitForText(t, tm, "changed on disk")
	tm.Send(keyRune('s'))
	waitForText(t, tm, "saved")

	got, _ := os.ReadFile(path)
	if want := "PublicName=Renamed outside\nMods=SomeMod\nWorkshopItems=\nPVP=false\n"; string(got) != want {
		t.Errorf("file =\n%s\nwant\n%s", got, want)
	}
}

// TestSaveShowsConflictsAndKeepsMine: a key changed in both places is listed
// before saving; saving writes the session's value for it and keeps the
// file's other changes.
func TestSaveShowsConflictsAndKeepsMine(t *testing.T) {
	tm, m := openProfileModel(t, true) // dirty: Mods=SomeMod
	path := m.s.Profile.IniPath
	waitForText(t, tm, "Server info")
	if err := os.WriteFile(path, []byte("PublicName=Demo\nMods=OtherMod\nWorkshopItems=9\n"), 0644); err != nil {
		t.Fatal(err)
	}

	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlS})
	waitForText(t, tm, "overwrite changes made on disk to Mods")
	tm.Send(keyRune('s'))
	waitForText(t, tm, "saved")

	got, _ := os.ReadFile(path)
	if want := "PublicName=Demo\nMods=SomeMod\nWorkshopItems=9\n"; string(got) != want {
		t.Errorf("file =\n%s\nwant\n%s", got, want)
	}
}

// TestSaveConfirmReloadDiscardsMine: r reloads the file from disk, after a
// y-only confirm, dropping the session's edits.
func TestSaveConfirmReloadDiscardsMine(t *testing.T) {
	tm, m := openProfileModel(t, true)
	path := m.s.Profile.IniPath
	waitForText(t, tm, "Server info")
	if err := os.WriteFile(path, []byte("PublicName=Demo\nMods=OtherMod\nWorkshopItems=\n"), 0644); err != nil {
		t.Fatal(err)
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlS})
	waitForText(t, tm, "r: reload from disk")
	tm.Send(keyRune('r'))
	waitForText(t, tm, "discard")
	tm.Send(keyRune('y'))
	waitForText(t, tm, "reloaded")
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC}) // clean now: quits without the guard
	tm.WaitFinished(t)
	if got := strings.Join(m.s.Cfg.Mods(), ","); got != "OtherMod" {
		t.Errorf("Mods after reload = %q; want the file's OtherMod", got)
	}
}

// TestSaveConfirmNamesMissingSettings: settings gone from the file get their
// own line, saying what s and r do about them.
func TestSaveConfirmNamesMissingSettings(t *testing.T) {
	tm, m := openProfileModel(t, true) // dirty: Mods=SomeMod
	path := m.s.Profile.IniPath
	waitForText(t, tm, "Server info")
	if err := os.WriteFile(path, []byte("PublicName=Demo\nMods=\n"), 0644); err != nil { // WorkshopItems gone
		t.Fatal(err)
	}
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlS})
	waitForText(t, tm, "no longer in it: WorkshopItems")
	tm.Send(keyRune('s'))
	waitForText(t, tm, "saved")
	got, _ := os.ReadFile(path)
	if want := "PublicName=Demo\nMods=SomeMod\nWorkshopItems=\n"; string(got) != want {
		t.Errorf("file = %q; want %q (s puts the setting back)", got, want)
	}
}
