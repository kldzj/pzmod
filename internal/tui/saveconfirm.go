package tui

import (
	"bytes"
	"fmt"
	"os"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/kldzj/pzmod/pkg/domain"
	"github.com/kldzj/pzmod/internal/pathutil"
	"github.com/kldzj/pzmod/pkg/serverconfig"
)

// saveConfirm shows a change summary before writing, with a diff one key away.
// When the file changed on disk since it was opened, the summary and diff show
// what the save writes over the current file (its own changes are kept), and
// the on-disk changes the save would overwrite are listed.
type saveConfirm struct {
	summary    serverconfig.Summary
	disk       string // on-disk file content, cached for the diff view
	after      string // what the save writes
	unreadable bool
	external   bool     // the file changed on disk, and the save keeps those changes
	conflicts  []string // on-disk changes the save overwrites with ours (missing included)
	missing    []string // the conflicts that are keys gone from the file
}

// NewSaveConfirm returns the pre-save confirmation screen.
func NewSaveConfirm() Screen { return &saveConfirm{} }

func (sc *saveConfirm) Title() string { return "Save changes" }

func (sc *saveConfirm) Init(s *Session) tea.Cmd {
	if s.Cfg == nil {
		return nil
	}
	// One cheap local read: used both for the summary baseline and the diff view.
	b, err := os.ReadFile(s.Cfg.Path())
	if err != nil {
		sc.unreadable = true
		b = nil // treat as all-added
	}
	sc.disk = string(b)
	after := s.Cfg
	if !sc.unreadable {
		after, sc.conflicts = s.Cfg.MergeOnto(b)
		sc.external = !bytes.Equal(after.Bytes(), s.Cfg.Bytes())
		onDisk := serverconfig.FromBytes(s.Cfg.Path(), b)
		for _, k := range sc.conflicts {
			if _, ok := onDisk.Get(k); !ok {
				sc.missing = append(sc.missing, k)
			}
		}
	}
	sc.after = after.String()
	sc.summary = serverconfig.Summarize(serverconfig.FromBytes(s.Cfg.Path(), b), after)
	return nil
}

func (sc *saveConfirm) Update(s *Session, msg tea.Msg) (Screen, tea.Cmd) {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return sc, nil
	}
	switch key.String() {
	case "esc", "n":
		return sc, Pop()
	case "s", "enter", "y":
		// The conflicts on screen were shown: the save resolves them to ours.
		// Any new conflict since then still refuses it.
		return sc, tea.Batch(Pop(), saveCmd(s, sc.conflicts...))
	case "d":
		return sc, Push(NewDiffView("Diff", sc.disk, sc.after))
	case "r":
		if sc.external || len(sc.conflicts) > 0 {
			return sc, ConfirmY("Reload servertest.ini from disk and discard your unsaved changes?",
				tea.Batch(Pop(), reloadCmd(s)))
		}
	}
	return sc, nil
}

// keyList names keys for a message, at most five of them.
func keyList(keys []string) string {
	if len(keys) <= 5 {
		return strings.Join(keys, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(keys[:5], ", "), len(keys)-5)
}

// reloadCmd replaces the session's config with the file on disk, dropping
// unsaved edits.
func reloadCmd(s *Session) tea.Cmd {
	return func() tea.Msg {
		cfg, err := serverconfig.Load(s.Cfg.Path())
		if err != nil {
			return ErrMsg{Err: err}
		}
		s.Cfg = cfg
		s.Validated = false
		return modsChangedMsg{toast: "reloaded from disk"}
	}
}

func (sc *saveConfirm) View(s *Session) string {
	th := s.Theme
	var b strings.Builder
	b.WriteString(th.Subtitle.Render("Save changes to "+pathutil.Abbreviate(s.Cfg.Path())+"?") + "\n\n")
	if sc.unreadable {
		b.WriteString(th.Warn.Render("could not read existing file - treating as new") + "\n\n")
	}
	if sc.external || len(sc.conflicts) > 0 {
		keeps := "Saving keeps those changes and writes yours on top."
		if len(sc.conflicts) > 0 {
			keeps = "Saving keeps its other changes and writes yours on top."
		}
		note := "The file changed on disk since pzmod read it (the game server rewrites it when it starts; " +
			"an editor or another pzmod command may have saved it). " + keeps
		b.WriteString(th.Warn.Render(strings.Join(wrapWords(note, s.ContentWidth()), "\n")) + "\n")
		var changed []string
		for _, k := range sc.conflicts {
			if !slices.Contains(sc.missing, k) {
				changed = append(changed, k)
			}
		}
		if len(changed) > 0 {
			c := "Saving would overwrite changes made on disk to " + keyList(changed) + ". s saves your version of these."
			b.WriteString(th.Error.Render(strings.Join(wrapWords(c, s.ContentWidth()), "\n")) + "\n")
		}
		if len(sc.missing) > 0 {
			verb := "are"
			if len(sc.missing) == 1 {
				verb = "is"
			}
			c := plural(len(sc.missing), "setting", "settings") + " the file had " + verb + " no longer in it: " + keyList(sc.missing) +
				". The game server drops settings it doesn't know, and a file cut short loses them too. " +
				"s puts them back; r reloads the file as it is, dropping your edits."
			b.WriteString(th.Error.Render(strings.Join(wrapWords(c, s.ContentWidth()), "\n")) + "\n")
		}
		b.WriteString("\n")
	}
	if sc.summary.Empty() {
		b.WriteString(th.Muted.Render("no changes") + "\n\n")
	} else {
		b.WriteString(deltaLine(th, "Mods", sc.summary.Mods))
		b.WriteString(deltaLine(th, "WorkshopItems", sc.summary.WorkshopItems))
		b.WriteString(deltaLine(th, "Map", sc.summary.Maps))
		for _, f := range sc.summary.ChangedFields {
			b.WriteString("  " + th.Item.Render(f) + th.Muted.Render(" changed") + "\n")
		}
		b.WriteString("\n")
	}
	hint := "s: save   d: view diff   esc: cancel"
	if sc.external || len(sc.conflicts) > 0 {
		hint = "s: save   d: view diff   r: reload from disk   esc: cancel"
	}
	b.WriteString(th.Muted.Render(hint))
	return pad(b.String())
}

func deltaLine(th Theme, label string, d domain.Delta) string {
	if d.Empty() {
		return ""
	}
	var parts []string
	if d.Added > 0 {
		parts = append(parts, th.OK.Render(fmt.Sprintf("+%d", d.Added)))
	}
	if d.Removed > 0 {
		parts = append(parts, th.Error.Render(fmt.Sprintf("-%d", d.Removed)))
	}
	if d.Rewritten > 0 {
		parts = append(parts, th.Warn.Render(fmt.Sprintf("%d rewritten", d.Rewritten)))
	}
	if d.Reordered {
		parts = append(parts, th.Warn.Render("reordered"))
	}
	return "  " + th.Item.Render(fmt.Sprintf("%-14s", label)) + strings.Join(parts, " ") + "\n"
}
