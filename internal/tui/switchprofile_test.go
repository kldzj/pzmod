package tui

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/exp/teatest"
	"github.com/kldzj/pzmod/pkg/domain"
	"github.com/kldzj/pzmod/pkg/service"
	"github.com/kldzj/pzmod/pkg/steam"
	"github.com/kldzj/pzmod/pkg/steam/steamtest"
	"github.com/kldzj/pzmod/pkg/store"
)

// editServerName opens Server info from the dashboard, types into the name
// field and goes back, leaving the session with an unsaved edit.
func editServerName(t *testing.T, tm *teatest.TestModel) {
	t.Helper()
	tm.Send(keyRune('i'))
	waitForText(t, tm, "Public name")
	tm.Send(keyRune('X'))
	tm.Send(tea.KeyMsg{Type: tea.KeyEsc})
	waitForText(t, tm, "● unsaved")
}

// TestSwitchProfileGuardsUnsavedEdits: esc on the dashboard ("switch profile")
// used to pop to the profile list without a word, and reopening the profile
// reloaded it from disk, silently dropping every unsaved edit.
func TestSwitchProfileGuardsUnsavedEdits(t *testing.T) {
	tm, m, _ := testModel(t, steamtest.New())
	waitForText(t, tm, "Demo Server")
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	waitForText(t, tm, "Server info")
	editServerName(t, tm)

	// esc asks first; n keeps the session and its edit.
	tm.Send(tea.KeyMsg{Type: tea.KeyEsc})
	waitForText(t, tm, "unsaved changes")
	tm.Send(keyRune('n'))
	waitForText(t, tm, "[esc] Switch profile")

	// enter must not confirm discarding work: after enter, n still answers
	// the dialog and the dashboard comes back. (Had enter switched, n would
	// open the new-profile form on the profile list instead.)
	tm.Send(tea.KeyMsg{Type: tea.KeyEsc})
	waitForText(t, tm, "unsaved changes")
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	tm.Send(keyRune('n'))
	waitForText(t, tm, "[esc] Switch profile") // the dashboard menu, not the dialog

	tm.Send(tea.KeyMsg{Type: tea.KeyEsc})
	waitForText(t, tm, "unsaved changes")
	tm.Send(keyRune('y'))
	waitForText(t, tm, "enter: open")

	// Reopening loads the file from disk, and the discarded edit is gone.
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	waitForText(t, tm, "Server info")
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC}) // clean session: quits without a guard
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
	if m.s.Dirty() {
		t.Error("reopened profile should be clean after discarding")
	}
}

// TestSwitchProfileCleanLeavesNoTrace: without unsaved edits esc goes straight
// to the profile list, and the list no longer shows the closed profile in the
// top bar.
func TestSwitchProfileCleanLeavesNoTrace(t *testing.T) {
	tm, m, _ := testModel(t, steamtest.New())
	waitForText(t, tm, "Demo Server")
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
	waitForText(t, tm, "Server info")
	tm.Send(tea.KeyMsg{Type: tea.KeyEsc})
	waitForText(t, tm, "enter: open")
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
	if m.s.Profile != nil || m.s.Cfg != nil {
		t.Error("switching profile should close the open one")
	}
	if strings.Contains(m.renderTopBar(), "Demo Server") {
		t.Error("the profile list's top bar still names the closed profile")
	}
}

// sessionWithProfile is a bare Session (no running program) and a stored
// profile, for tests that call Session methods directly.
func sessionWithProfile(t *testing.T) (*Session, store.Profile) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	st, err := store.New(store.WithRoot(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	ini := filepath.Join(t.TempDir(), "server.ini")
	if err := os.WriteFile(ini, []byte("Mods=\nWorkshopItems=\n"), 0644); err != nil {
		t.Fatal(err)
	}
	p, err := st.AddProfile(store.Profile{Name: "Demo", IniPath: ini})
	if err != nil {
		t.Fatal(err)
	}
	fake := steamtest.New()
	return &Session{Store: st, Theme: DefaultTheme(), NewSteam: func(string) steam.API { return fake }}, p
}

// TestOpenProfileForgetsLastValidation: the dashboard status line must never
// show another profile's validation result (e.g. when the new one can't be
// validated offline).
func TestOpenProfileForgetsLastValidation(t *testing.T) {
	s, p := sessionWithProfile(t)
	s.LastValidation = &domain.Report{}
	if err := s.OpenProfile(p); err != nil {
		t.Fatal(err)
	}
	if s.LastValidation != nil {
		t.Error("OpenProfile kept the previous profile's validation result")
	}
}

// TestRestoreWarnsAboutUnsavedEdits: restoring a backup replaces the in-memory
// config, so the confirm must say that unsaved edits go too (the pre-restore
// backup only covers the file on disk).
func TestRestoreWarnsAboutUnsavedEdits(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st, err := store.New(store.WithRoot(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	ini := filepath.Join(t.TempDir(), "server.ini")
	if err := os.WriteFile(ini, []byte("Mods=a\nWorkshopItems=\n"), 0644); err != nil {
		t.Fatal(err)
	}
	p, _ := st.AddProfile(store.Profile{Name: "Demo", IniPath: ini})
	_ = st.SetGlobalKey("0123456789abcdef0123456789abcdef")
	if _, err := service.New(steamtest.New(), st).SnapshotProfile(p, "manual", "manual"); err != nil {
		t.Fatal(err)
	}
	m := New(nil, st, context.Background(), NewBackups())
	m.s.NewSteam = func(string) steam.API { return steamtest.New() }
	if err := m.s.OpenProfile(p); err != nil {
		t.Fatal(err)
	}
	m.s.Cfg.SetMods([]string{"a", "b"}) // unsaved edit, before the program starts
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(100, 30))
	tm.Send(tea.WindowSizeMsg{Width: 100, Height: 30})

	waitForText(t, tm, "[manual]")
	tm.Send(keyRune('r'))
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return bytes.Contains(b, []byte("Restore")) && bytes.Contains(b, []byte("unsaved changes"))
	}, teatest.WithDuration(3*time.Second), teatest.WithCheckInterval(20*time.Millisecond))
	tm.Send(keyRune('n'))
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	waitForText(t, tm, "Quit anyway") // still dirty: declining kept the edit
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
	if !m.s.Dirty() {
		t.Error("declining the restore must keep the unsaved edit")
	}
}

// TestRestoreDiscardsUnsavedEdits: confirming with y restores the backup and
// leaves a clean session (the edit is gone, as the prompt said).
func TestRestoreDiscardsUnsavedEdits(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st, err := store.New(store.WithRoot(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	ini := filepath.Join(t.TempDir(), "server.ini")
	if err := os.WriteFile(ini, []byte("Mods=a\nWorkshopItems=\n"), 0644); err != nil {
		t.Fatal(err)
	}
	p, _ := st.AddProfile(store.Profile{Name: "Demo", IniPath: ini})
	_ = st.SetGlobalKey("0123456789abcdef0123456789abcdef")
	if _, err := service.New(steamtest.New(), st).SnapshotProfile(p, "manual", "manual"); err != nil {
		t.Fatal(err)
	}
	m := New(nil, st, context.Background(), NewBackups())
	m.s.NewSteam = func(string) steam.API { return steamtest.New() }
	if err := m.s.OpenProfile(p); err != nil {
		t.Fatal(err)
	}
	m.s.Cfg.SetMods([]string{"a", "b"})
	m.s.LastValidation = &domain.Report{}
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(100, 30))
	tm.Send(tea.WindowSizeMsg{Width: 100, Height: 30})

	waitForText(t, tm, "[manual]")
	tm.Send(keyRune('r'))
	waitForText(t, tm, "restoring discards them")
	tm.Send(keyRune('y'))
	waitForText(t, tm, "restored")
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC}) // clean: quits without the guard
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
	if m.s.Dirty() || strings.Join(m.s.Cfg.Mods(), ",") != "a" {
		t.Errorf("after restore: dirty %v, Mods %v; want the backup's clean config", m.s.Dirty(), m.s.Cfg.Mods())
	}
	if m.s.LastValidation != nil {
		t.Error("the dashboard status still describes the replaced config")
	}
}

// TestCtrlCInDiscardDialogGuards: ctrl+c in the "discard?" dialog used to quit
// on the spot, dropping the edits; it now brings up the quit guard, where a
// second ctrl+c still quits (and enter does nothing).
func TestCtrlCInDiscardDialogGuards(t *testing.T) {
	tm, m := openProfileModel(t, true)
	waitForText(t, tm, "Server info")
	tm.Send(tea.KeyMsg{Type: tea.KeyEsc})
	waitForText(t, tm, "Switch profile and discard them")
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	waitForText(t, tm, "Quit anyway")
	tm.Send(tea.KeyMsg{Type: tea.KeyEnter}) // must not quit
	tm.Send(keyRune('n'))
	waitForText(t, tm, "[esc] Switch profile") // back on the dashboard
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	waitForText(t, tm, "Quit anyway")
	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
	if !m.s.Dirty() {
		t.Error("the edit should still be there when the app quits")
	}
}

// TestStaleValidationIsDropped: a validation that finishes after its profile
// was closed must not become the next profile's status.
func TestStaleValidationIsDropped(t *testing.T) {
	s, p := sessionWithProfile(t)
	if err := s.OpenProfile(p); err != nil {
		t.Fatal(err)
	}
	stale := s.Gen
	s.CloseProfile()
	if err := s.OpenProfile(p); err != nil {
		t.Fatal(err)
	}
	d := NewDashboard()
	d.Update(s, dashboardValidatedMsg{report: domain.Report{}, gen: stale})
	if s.LastValidation != nil {
		t.Error("a stale dashboard check set the status")
	}
	d.Update(s, dashboardValidatedMsg{report: domain.Report{}, gen: s.Gen})
	if s.LastValidation == nil {
		t.Error("a current check should set the status")
	}
	v := NewValidate()
	v.Update(s, validateMsg{report: domain.Report{Findings: []domain.Finding{{Code: "x"}}}, gen: stale})
	if vs := v.(*validate); vs.shown {
		t.Error("the Validate screen showed a stale run")
	}
	v.Update(s, validateMsg{report: domain.Report{Findings: []domain.Finding{{Code: "x"}}}, gen: s.Gen})
	if vs := v.(*validate); !vs.shown {
		t.Error("the Validate screen should show a current run")
	}
}
