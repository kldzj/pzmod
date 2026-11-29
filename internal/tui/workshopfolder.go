package tui

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/kldzj/pzmod/internal/pathutil"
	"github.com/kldzj/pzmod/pkg/modinfo"
	"github.com/kldzj/pzmod/pkg/store"
)

// workshopFolder sets the open profile's Workshop content folder: where the
// server downloads mods, and where pzmod reads each mod's mod.info (the file
// the game itself loads mods by). Reached with w from the Validate screen.
type workshopFolder struct {
	input      textinput.Model
	candidates []folderCandidate // folders on this machine that hold the profile's items
	next       int               // which candidate tab fills in next
	err        string
	confirmed  string // a folder the user chose to keep although it holds none of the items
}

type folderCandidate struct {
	path         string
	found, total int
}

// NewWorkshopFolder returns the Workshop content folder screen.
func NewWorkshopFolder() Screen {
	ti := textinput.New()
	ti.Placeholder = ".../steamapps/workshop/content/108600"
	ti.CharLimit = 4096
	ti.Focus()
	return &workshopFolder{input: ti}
}

func (w *workshopFolder) Title() string { return "Workshop content folder" }

// folderCandidatesMsg delivers the folders found on this machine.
type folderCandidatesMsg struct{ candidates []folderCandidate }

// folderCheckedMsg delivers what save found about the entered folder.
type folderCheckedMsg struct {
	path         string
	exists       bool
	isFile       bool
	found, total int
}

func (w *workshopFolder) Init(s *Session) tea.Cmd {
	if s.Profile != nil && s.Profile.WorkshopContentPath != "" {
		w.input.SetValue(pathutil.Abbreviate(s.Profile.WorkshopContentPath))
		w.input.CursorEnd()
	}
	// Looking for folders touches the disk (maybe a stale network mount), so
	// it runs off the UI thread like every other check here.
	items := s.Cfg.WorkshopItems()
	return tea.Batch(textinput.Blink, s.Do(func(context.Context) tea.Msg {
		var found []folderCandidate
		for _, c := range modinfo.CandidateRoots() {
			if n := modinfo.CountItems(c, items); n > 0 {
				found = append(found, folderCandidate{path: c, found: n, total: len(items)})
			}
		}
		sort.SliceStable(found, func(i, j int) bool { return found[i].found > found[j].found })
		return folderCandidatesMsg{found}
	}))
}

func (w *workshopFolder) Update(s *Session, msg tea.Msg) (Screen, tea.Cmd) {
	switch msg := msg.(type) {
	case folderCandidatesMsg:
		w.candidates = msg.candidates
		if w.input.Value() == "" && len(w.candidates) > 0 {
			w.input.SetValue(pathutil.Abbreviate(w.candidates[0].path))
			w.input.CursorEnd()
			w.next = 1
		}
		return w, nil
	case folderCheckedMsg:
		return w, w.saveChecked(s, msg)
	}
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "esc":
			return w, Pop()
		case "enter":
			return w, w.save(s)
		case "tab":
			if len(w.candidates) > 0 {
				w.input.SetValue(pathutil.Abbreviate(w.candidates[w.next%len(w.candidates)].path))
				w.input.CursorEnd()
				w.next++
				w.err, w.confirmed = "", "" // a second chance per visit to a folder
			}
			return w, nil
		}
	}
	var cmd tea.Cmd
	before := w.input.Value()
	w.input, cmd = w.input.Update(msg)
	if w.input.Value() != before {
		w.err, w.confirmed = "", ""
	}
	return w, cmd
}

func (w *workshopFolder) save(s *Session) tea.Cmd {
	if s.Profile == nil {
		return Pop()
	}
	path := pathutil.Expand(w.input.Value())
	items := s.Cfg.WorkshopItems()
	return s.Do(func(context.Context) tea.Msg { // disk checks off the UI thread
		m := folderCheckedMsg{path: path, total: len(items)}
		if path != "" {
			m.exists = pathutil.DirExists(path)
			m.isFile = pathutil.FileExists(path)
			m.found = modinfo.CountItems(path, items)
		}
		return m
	})
}

func (w *workshopFolder) saveChecked(s *Session, m folderCheckedMsg) tea.Cmd {
	if m.path != pathutil.Expand(w.input.Value()) {
		return nil // the input changed while checking; wait for the next enter
	}
	if m.isFile {
		w.err = "That's a file, not a folder. The Workshop content folder ends in .../workshop/content/108600."
		return nil
	}
	if m.path != "" && w.confirmed != m.path {
		switch {
		case !m.exists:
			w.confirmed = m.path
			w.err = "That folder doesn't exist yet. A new server creates it on its first mod download. Press enter again to keep it."
			return nil
		case m.found == 0 && m.total > 0:
			w.confirmed = m.path
			w.err = fmt.Sprintf("None of the %d installed items are in this folder. Is it the server's? Press enter again to keep it.", m.total)
			return nil
		}
	}

	p := *s.Profile
	p.WorkshopContentPath = m.path
	sessionOnly := false
	if err := s.Store.UpdateProfile(p); errors.Is(err, store.ErrNoProfile) {
		// pzmod --file opens a config without a stored profile: apply the
		// folder for this session; --workshop-path remembers it next time.
		sessionOnly = true
	} else if err != nil {
		return Fail(err)
	}
	s.Profile = &p
	key, _ := s.Store.APIKey(p.ID)
	s.Svc = s.NewServices(key)

	msg := "Workshop content folder cleared: mod IDs come from Workshop pages"
	switch {
	case m.path != "" && !m.exists:
		msg = "Workshop content folder kept: pzmod reads mod.info from it once the server downloads mods there"
	case m.path != "":
		msg = fmt.Sprintf("reading mod.info from %s (%d of %d installed items there)", pathutil.Abbreviate(m.path), m.found, m.total)
	}
	if sessionOnly {
		// Lead with it: a narrow terminal truncates the end of a toast.
		msg = "for this session only (pass --workshop-path next time): " + msg
	}
	return tea.Batch(Toast(msg), Pop()) // Validate re-runs when it is shown again
}

func (w *workshopFolder) View(s *Session) string {
	th := s.Theme
	width := s.ContentWidth()
	w.input.Width = max(10, width-4)

	var b strings.Builder
	for _, line := range wrapWords("The folder the server downloads mods into (…/steamapps/workshop/content/108600). "+
		"pzmod reads each mod's ID from its mod.info there, the file the game loads mods by, "+
		"so Workshop pages without a usable \"Mod ID:\" line stop mattering. Leave it empty to use Workshop pages only.", width) {
		b.WriteString(th.Muted.Render(line) + "\n")
	}
	b.WriteString("\n" + w.input.View() + "\n")
	for _, line := range wrapWords(w.err, width) {
		b.WriteString(th.Error.Render(line) + "\n")
	}
	if len(w.candidates) > 0 {
		b.WriteString("\n" + th.Subtitle.Render("Found on this machine") + "\n")
		for _, c := range w.candidates {
			b.WriteString(renderRow(th, width, "  ", pathutil.Abbreviate(c.path),
				fmt.Sprintf("%d of %d installed items", c.found, c.total), false) + "\n")
		}
	}
	hint := "enter: save   esc: cancel"
	if len(w.candidates) > 0 {
		hint = "enter: save   tab: next suggestion   esc: cancel"
	}
	b.WriteString("\n" + th.Muted.Render(fitLine(width, hint, strings.ReplaceAll(hint, ": ", " "))))
	return pad(b.String())
}

// wrapWords breaks text into lines of at most width columns at spaces.
func wrapWords(text string, width int) []string {
	var lines []string
	line := ""
	for _, word := range strings.Fields(text) {
		switch {
		case line == "":
			line = word
		case len([]rune(line))+1+len([]rune(word)) <= width:
			line += " " + word
		default:
			lines = append(lines, line)
			line = word
		}
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}
