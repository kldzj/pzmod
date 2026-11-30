package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/kldzj/pzmod/internal/filelock"
	"github.com/kldzj/pzmod/pkg/domain"
	"github.com/kldzj/pzmod/pkg/serverconfig"
)

// dashboard is the main menu for the open profile.
type dashboard struct {
	menu      menu
	actions   []func(s *Session) tea.Cmd
	shortcuts map[string]int // key -> entry index
}

// NewDashboard returns the main menu screen. A profile must already be open.
func NewDashboard() Screen {
	d := &dashboard{shortcuts: map[string]int{}}
	type entry struct {
		key, label, desc string
		action           func(s *Session) tea.Cmd
	}
	entries := []entry{
		{"m", "Installed Mods", "view, remove, add by ID", func(s *Session) tea.Cmd { return Push(NewInstalled()) }},
		{"s", "Search Workshop", "find and add mods", func(s *Session) tea.Cmd { return Push(NewSearch()) }},
		{"l", "Load order", "suggest and apply a load order", func(s *Session) tea.Cmd { return Push(NewLoadOrder()) }},
		{"v", "Validate", "check dependencies and problems", func(s *Session) tea.Cmd { return Push(NewValidate()) }},
		{"b", "Backups", "snapshot and restore", func(s *Session) tea.Cmd { return Push(NewBackups()) }},
		{"i", "Server info", "name, description, slots", func(s *Session) tea.Cmd { return Push(NewServerInfo()) }},
		{",", "Settings", "Steam API key", func(s *Session) tea.Cmd { return Push(NewSettings()) }},
		{"ctrl+s", "Save config", "write changes to disk", func(s *Session) tea.Cmd {
			if s.Cfg == nil {
				return nil
			}
			if !s.Cfg.HasUnsavedChanges() {
				return Toast("nothing to save")
			}
			return Push(NewSaveConfirm())
		}},
		{"esc", "Switch profile", "open the profile list", func(s *Session) tea.Cmd { return switchProfile(s) }},
	}
	items := make([]menuItem, len(entries))
	d.actions = make([]func(s *Session) tea.Cmd, len(entries))
	for i, e := range entries {
		items[i] = menuItem{Label: fmt.Sprintf("%-5s %s", "["+e.key+"]", e.label), Desc: e.desc}
		d.actions[i] = e.action
		d.shortcuts[e.key] = i
	}
	d.menu.setItems(items)
	return d
}

func (d *dashboard) Title() string { return "Dashboard" }

// dashboardValidatedMsg carries the result of the one-shot background validation
// that fires when a profile is first opened.
type dashboardValidatedMsg struct {
	report domain.Report
	gen    int // Session.Gen when the check started
}

func (d *dashboard) Init(s *Session) tea.Cmd {
	if s.Cfg == nil || s.Validated {
		return nil
	}
	s.Validated = true
	sm := s.Cfg.ServerMods()
	b := s.Build()
	svc, gen := s.Svc, s.Gen // a profile switch swaps both while this runs
	return s.Do(func(ctx context.Context) tea.Msg {
		report, err := svc.Validate(ctx, sm, b)
		if err != nil {
			return nil
		}
		return dashboardValidatedMsg{report: report, gen: gen}
	})
}

func (d *dashboard) Update(s *Session, msg tea.Msg) (Screen, tea.Cmd) {
	if vm, ok := msg.(dashboardValidatedMsg); ok {
		if vm.gen == s.Gen { // else it's about a profile that has been closed
			r := vm.report
			s.LastValidation = &r
		}
		return d, nil
	}
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return d, nil
	}
	switch key.String() {
	case "up", "k":
		d.menu.up()
		return d, nil
	case "down", "j":
		d.menu.down()
		return d, nil
	case "enter":
		return d, d.actions[d.menu.selected()](s)
	}
	if idx, ok := d.shortcuts[key.String()]; ok {
		return d, d.actions[idx](s)
	}
	return d, nil
}

func (d *dashboard) View(s *Session) string {
	th := s.Theme
	var b strings.Builder
	b.WriteString(logoCompact(th) + "\n\n")

	if s.Cfg != nil {
		sm := s.Cfg.ServerMods()
		b.WriteString(th.Subtitle.Render(s.Cfg.Name()))
		b.WriteString("  ")
		b.WriteString(th.Muted.Render(fmt.Sprintf("%d mods · %d items · build %s",
			len(sm.Mods), len(sm.WorkshopItems), s.Build().Label())))
		b.WriteString("\n")
		b.WriteString(validationSummary(s) + "\n")
		// A purely local check, so it shows even before (or without) validation.
		if n := len(sm.PinnedMods()); n > 0 {
			b.WriteString(th.Warn.Render(pinnedCallout(n, s.ContentWidth(), s.Build(), "v: fix")) + "\n")
		}
		b.WriteString("\n")
	}
	b.WriteString(d.menu.View(th, s.ContentWidth()))
	b.WriteString("\n\n" + th.Muted.Render("★ free & open source · star it: github.com/kldzj/pzmod"))
	return pad(b.String())
}

// switchProfile goes back to the profile list, asking first when there are
// unsaved changes: reopening a profile reloads it from disk.
func switchProfile(s *Session) tea.Cmd {
	leave := func() tea.Msg { return closeProfileMsg{} }
	if s.Dirty() {
		return ConfirmY("You have unsaved changes. Switch profile and discard them?", leave)
	}
	return leave
}

// validationSummary renders a one-line status from the last validation run.
func validationSummary(s *Session) string {
	th := s.Theme
	r := s.LastValidation
	if r == nil {
		return th.Muted.Render("not validated yet - press v")
	}
	e := r.Count(domain.SeverityError)
	w := r.Count(domain.SeverityWarning)
	switch {
	case e > 0:
		return th.Error.Render(fmt.Sprintf("⚠ %d error(s), %d warning(s) (last check)", e, w))
	case w > 0:
		return th.Warn.Render(fmt.Sprintf("%d warning(s) (last check)", w))
	default:
		return th.OK.Render("✓ no problems (last check)")
	}
}

// lockConfig takes pzmod's lock on the open config for one write, so a save
// and a pzmod command changing the same file take turns.
func lockConfig(s *Session) (release func(), err error) {
	release, err = filelock.LockConfig(s.ctx(), s.Store.Root(), s.Cfg.Path(), 10*time.Second)
	switch {
	case errors.Is(err, filelock.ErrBusy):
		return nil, fmt.Errorf("%w; try again in a moment", err)
	case errors.Is(err, filelock.ErrUnavailable):
		return func() {}, nil // the merge-on-save still guards the file
	}
	return release, err
}

// saveCmd snapshots the config then writes it. Keys in override were shown on
// the save screen as on-disk changes the save overwrites, and take this
// session's value.
func saveCmd(s *Session, override ...string) tea.Cmd {
	return func() tea.Msg {
		if s.Cfg == nil {
			return nil
		}
		if !s.Cfg.HasUnsavedChanges() {
			return ToastMsg{Text: "nothing to save"}
		}
		release, err := lockConfig(s)
		if err != nil {
			return ErrMsg{Err: err}
		}
		defer release()
		// Check for a conflict first, so a refused save leaves no backup.
		if err := s.Cfg.CheckDisk(override...); err != nil {
			return ErrMsg{Err: fmt.Errorf("%w; press ctrl+s to review", err)}
		}
		if s.Profile != nil {
			if _, err := s.Svc.SnapshotProfile(*s.Profile, "before save", "auto"); err != nil {
				return ErrMsg{Err: err}
			}
		}
		mine := s.Cfg.Bytes()
		if err := s.Cfg.SaveOverriding(override...); err != nil {
			if errors.Is(err, serverconfig.ErrChangedOnDisk) {
				err = fmt.Errorf("%w; press ctrl+s to review", err)
			}
			return ErrMsg{Err: err}
		}
		if !bytes.Equal(mine, s.Cfg.Bytes()) {
			s.LastValidation = nil // the file's own changes may touch the mod lists
			return ToastMsg{Text: "saved, keeping the changes made outside pzmod"}
		}
		return ToastMsg{Text: "saved"}
	}
}
