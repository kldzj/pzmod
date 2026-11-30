package tui

import (
	"context"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/kldzj/pzmod/pkg/build"
	"github.com/kldzj/pzmod/pkg/domain"
	"github.com/kldzj/pzmod/pkg/service"
	"github.com/kldzj/pzmod/internal/openurl"
	"github.com/kldzj/pzmod/internal/pathutil"
	"github.com/kldzj/pzmod/pkg/steam"
)

// TUI-local finding codes - not produced by the service layer.
const codeMapOrder = "tui.maporder"
const codeModOrder = "tui.modorder"

// validate runs the validation pipeline against the (possibly unsaved) config -
// a live dry-run - and shows categorized, actionable findings.
type validate struct {
	loading  bool
	load     loader
	report   domain.Report
	findings []domain.Finding
	cursor   int
	filter   filterState
	offline  bool // the Workshop check failed (network, outage, key); only local checks ran
	folderOK bool // the profile's Workshop content folder existed at the last run
	shown    bool // results have been shown at least once
}

// NewValidate returns the validation screen.
func NewValidate() Screen { return &validate{loading: true, load: newLoader()} }

func (v *validate) Title() string { return "Validate" }

type validateMsg struct {
	report   domain.Report
	extra    []domain.Finding
	err      error
	folderOK bool // the profile's Workshop content folder exists (checked off the UI thread)
	gen      int  // Session.Gen when the run started
}

type revalidateMsg struct{}

func (v *validate) Init(s *Session) tea.Cmd { return tea.Batch(v.load.tick(), v.run(s)) }

func (v *validate) run(s *Session) tea.Cmd {
	v.loading = true
	sm := s.Cfg.ServerMods()
	b := s.Build()
	profile := s.Profile // captured pointer; may be nil if no profile open
	folder := ""
	if profile != nil {
		folder = profile.WorkshopContentPath
	}
	svc := s.Svc // the folder screen may swap s.Svc while this runs
	gen := s.Gen
	return s.Do(func(ctx context.Context) tea.Msg {
		// A stale network mount can block a stat for seconds, so check the
		// folder here, once per run, and never from View.
		folderOK := pathutil.DirExists(folder)
		report, err := svc.Validate(ctx, sm, b)
		if err != nil {
			// Pinned entries are found from the config alone, so they can still
			// be shown and fixed while the Workshop is unreachable.
			return validateMsg{err: err, report: service.LocalChecks(sm, b), folderOK: folderOK, gen: gen}
		}
		var extra []domain.Finding
		if mp := domain.SuggestMapOrder(sm.Maps); len(mp.Moved) > 0 {
			extra = append(extra, domain.Finding{
				Code:     codeMapOrder,
				Severity: domain.SeverityWarning,
				Message:  fmt.Sprintf("Map order: %d map(s) should move so the base map loads last", len(mp.Moved)),
			})
		}
		if profile != nil {
			if lp, lerr := svc.SuggestLoadOrder(ctx, sm, *profile); lerr == nil && len(lp.Moved) > 0 {
				extra = append(extra, domain.Finding{
					Code:     codeModOrder,
					Severity: domain.SeverityInfo,
					Message:  fmt.Sprintf("Load order: %d mod(s) could be reordered (frameworks/dependencies first)", len(lp.Moved)),
				})
			}
		}
		return validateMsg{report: report, extra: extra, folderOK: folderOK, gen: gen}
	})
}

func (v *validate) Update(s *Session, msg tea.Msg) (Screen, tea.Cmd) {
	if cmd, ok := v.load.update(msg); ok {
		if v.loading {
			return v, cmd
		}
		return v, nil
	}
	switch msg := msg.(type) {
	case validateMsg:
		if msg.gen != s.Gen {
			return v, nil // a run for a profile that has since been closed
		}
		if msg.err != nil && len(msg.report.Findings) == 0 && !v.shown {
			return v, tea.Batch(Fail(msg.err), Pop()) // nothing to show at all
		}
		wasOffline := v.offline
		v.loading = false
		v.shown = true
		v.offline = msg.err != nil
		v.folderOK = msg.folderOK
		v.report = msg.report
		v.findings = append(msg.report.Sorted(), msg.extra...)
		if !v.offline { // a partial report would mislead the dashboard status line
			r := msg.report
			s.LastValidation = &r
		}
		v.clampCursor()
		if v.offline && !wasOffline { // the banner keeps saying so after this
			return v, Fail(msg.err)
		}
		return v, nil
	case revalidateMsg:
		return v, tea.Batch(v.load.tick(), v.run(s))
	case resumedMsg:
		// Re-run when returning from a screen a fix navigated to (Load order via
		// the mod-order advisory, or the deps resolver via 'r'), so the findings
		// reflect changes made there instead of going stale.
		return v, tea.Batch(v.load.tick(), v.run(s))
	case tea.KeyMsg:
		if v.filter.active {
			if v.filter.handleKey(msg) {
				v.clampCursor()
				return v, nil
			}
		}
		switch msg.String() {
		case "esc":
			if v.filter.has() {
				v.filter.clear()
				v.clampCursor()
				return v, nil
			}
			return v, Pop()
		case "/":
			v.filter.start()
			return v, nil
		case "up", "k":
			if v.cursor > 0 {
				v.cursor--
			}
		case "down", "j":
			if v.cursor < len(v.shownFindings())-1 {
				v.cursor++
			}
		case "pgup":
			h := v.listHeight(s)
			v.cursor = max(0, v.cursor-h)
		case "pgdown":
			h := v.listHeight(s)
			if n := len(v.shownFindings()); n > 0 {
				v.cursor = min(n-1, v.cursor+h)
			}
		case "home":
			v.cursor = 0
		case "end":
			if n := len(v.shownFindings()); n > 0 {
				v.cursor = n - 1
			}
		case "o":
			if f, ok := v.current(); ok {
				if id := findingItemID(f); id != "" {
					item := steam.WorkshopItem{PublishedFileID: id}
					_ = openurl.Open(item.WorkshopURL())
					return v, Toast("opening in browser…")
				}
			}
			return v, Toast("no Workshop page for this finding")
		case "r":
			return v, Push(NewDeps(s.Cfg.WorkshopItems())) // resolve all missing
		case "F":
			if v.loading { // findings are about to be replaced
				return v, nil
			}
			return v, v.fixAllPinned(s)
		case "w":
			if s.Profile == nil {
				return v, Toast("open a profile to set its Workshop content folder")
			}
			return v, Push(NewWorkshopFolder())
		case "enter":
			if f, ok := v.current(); ok {
				return v, v.fix(s, f)
			}
		}
	}
	return v, nil
}

// shownFindings returns the findings matching the current filter (message +
// subject; Severity is an int, not text, so it is not matched).
func (v *validate) shownFindings() []domain.Finding {
	if !v.filter.has() {
		return v.findings
	}
	var out []domain.Finding
	for _, f := range v.findings {
		tag := ""
		if f.Code == domain.CodePinnedModRef {
			tag = "pinned" // the word the row shows
		}
		if filterMatch(v.filter.query, f.Message, f.Subject, tag) {
			out = append(out, f)
		}
	}
	return out
}

func (v *validate) clampCursor() {
	if n := len(v.shownFindings()); v.cursor >= n {
		v.cursor = max(0, n-1)
	}
	if v.cursor < 0 {
		v.cursor = 0
	}
}

func (v *validate) current() (domain.Finding, bool) {
	sh := v.shownFindings()
	if v.cursor < 0 || v.cursor >= len(sh) {
		return domain.Finding{}, false
	}
	return sh[v.cursor], true
}

// fix applies a targeted remedy for the selected finding, then re-validates.
func (v *validate) fix(s *Session, f domain.Finding) tea.Cmd {
	switch f.Code {
	case domain.CodeMissingDependency:
		id := f.Subject
		return s.Do(func(ctx context.Context) tea.Msg {
			plan, err := s.Svc.Resolve(ctx, []string{id}, s.Cfg.ServerMods())
			if err != nil {
				return ErrMsg{Err: err}
			}
			s.Cfg.ApplyServerMods(plan.Apply(s.Cfg.ServerMods(), s.ExplicitTokens()))
			return revalidateMsg{}
		})
	case domain.CodeUnusedModID:
		s.Cfg.ApplyServerMods(s.Cfg.ServerMods().AddMod(domain.ModToken(f.Subject, s.ExplicitTokens())))
		return tea.Batch(Toast("enabled "+f.Subject), func() tea.Msg { return revalidateMsg{} })
	case domain.CodeUnusedMap:
		s.Cfg.ApplyServerMods(s.Cfg.ServerMods().AddMap(f.Subject))
		return tea.Batch(Toast("enabled map "+f.Subject), func() tea.Msg { return revalidateMsg{} })
	case domain.CodePinnedModRef:
		out, c, ok := s.Cfg.ServerMods().UnpinMod(f.Subject, s.ExplicitTokens())
		if !ok { // the entry changed since this report was made
			return func() tea.Msg { return revalidateMsg{} }
		}
		s.Cfg.ApplyServerMods(out)
		return tea.Batch(Toast(unpinToast(c)), func() tea.Msg { return revalidateMsg{} })
	case domain.CodeUnknownModID:
		subject := f.Subject
		id := domain.ModID(subject)
		if to := f.Replacement; to != "" && s.Cfg.ServerMods().EnabledBesides(domain.ModID(to), subject) {
			// The ID it should be is already enabled: the entry just goes.
			return ConfirmY("Remove "+strings.TrimSpace(subject)+" from Mods=?\n\n"+f.Message+".",
				func() tea.Msg {
					s.Cfg.ApplyServerMods(s.Cfg.ServerMods().RewriteMod(subject, to))
					return tea.Batch(Toast("removed "+strings.TrimSpace(subject)+": "+domain.ModID(to)+" is already enabled"), func() tea.Msg { return revalidateMsg{} })()
				})
		}
		if to := f.Replacement; to != "" {
			// The item's mod.info spells the ID differently; offer that.
			return ConfirmY("Rewrite "+strings.TrimSpace(subject)+" as "+to+"?\n\n"+f.Message+".",
				func() tea.Msg {
					s.Cfg.ApplyServerMods(s.Cfg.ServerMods().RewriteMod(subject, to))
					return tea.Batch(Toast("rewrote "+strings.TrimSpace(subject)+" as "+to), func() tea.Msg { return revalidateMsg{} })()
				})
		}
		// Removing is only right when the mod really is gone: a local mod, or
		// one whose item states no Mod ID, shows up here too. So ask first.
		why := f.Message + "."
		if strings.Contains(f.Message, "not provided by any workshop item") && !strings.Contains(f.Message, " may come from ") {
			why += " It may also be a local mod, or come from an item whose page lists no Mod ID."
		}
		return ConfirmY("Remove "+id+" from Mods=?\n\n"+why,
			func() tea.Msg {
				s.Cfg.ApplyServerMods(s.Cfg.ServerMods().RemoveMod(subject))
				return tea.Batch(Toast("removed "+id), func() tea.Msg { return revalidateMsg{} })()
			})
	case domain.CodeDelisted, domain.CodeBanned:
		id := f.Subject
		return Confirm("Remove workshop item "+id+"?", func() tea.Msg {
			s.Cfg.ApplyServerMods(s.Cfg.ServerMods().RemoveItem(id))
			return revalidateMsg{}
		})
	case codeMapOrder:
		plan := domain.SuggestMapOrder(s.Cfg.Maps())
		s.Cfg.SetMaps(plan.Ordered)
		return tea.Batch(Toast("map order updated"), func() tea.Msg { return revalidateMsg{} })
	case codeModOrder:
		return Push(NewLoadOrder())
	case domain.CodeContentFolder:
		if s.Profile != nil {
			return Push(NewWorkshopFolder())
		}
		return Toast("open a profile to set its Workshop content folder")
	case domain.CodeNoModID, domain.CodeIDSpelling:
		if v.folderUnset(s) {
			return Push(NewWorkshopFolder()) // its mod.info has the ID
		}
		return Toast("no automatic fix (w to change the Workshop content folder)")
	default:
		if findingItemID(f) != "" {
			return Toast("no automatic fix - press o to open the mod's page")
		}
		return Toast("no automatic fix for this finding")
	}
}

// fixAllPinned rewrites every workshop-pinned Mods= entry at once, the usual
// state of a Build 42 config written by pzmod v3.1.x, then re-validates.
func (v *validate) fixAllPinned(s *Session) tea.Cmd {
	if v.pinnedCount() == 0 {
		return Toast("no pinned entries to fix")
	}
	out, changes := s.Cfg.ServerMods().UnpinMods(s.ExplicitTokens())
	if len(changes) == 0 {
		return tea.Batch(Toast("no pinned entries to fix"), func() tea.Msg { return revalidateMsg{} })
	}
	s.Cfg.ApplyServerMods(out)
	rewrote, dropped := 0, 0
	for _, c := range changes {
		if c.To == "" {
			dropped++
		} else {
			rewrote++
		}
	}
	var parts []string
	if rewrote > 0 {
		parts = append(parts, "rewrote "+plural(rewrote, "pinned entry", "pinned entries"))
	}
	if dropped > 0 {
		parts = append(parts, "removed "+plural(dropped, "duplicate", "duplicates"))
	}
	return tea.Batch(Toast(strings.Join(parts, ", ")+" (unsaved)"), func() tea.Msg { return revalidateMsg{} })
}

// noModIDCallout is how many items declare no mod ID when setting the
// Workshop content folder would let pzmod read their mod.info instead (no
// folder is set yet); 0 means no callout.
func (v *validate) noModIDCallout(s *Session) int {
	if !v.folderUnset(s) {
		return 0
	}
	n := 0
	for _, f := range v.findings {
		if f.Code == domain.CodeNoModID {
			n++
		}
	}
	return n
}

// folderUnset reports whether a profile is open without a usable Workshop
// content folder (none set, or the saved one is gone), so pointing pzmod at
// one is the fix for items that declare no ID.
func (v *validate) folderUnset(s *Session) bool {
	return s.Profile != nil && !v.folderOK
}

// listHeight is how many finding rows fit: the body minus the screen's fixed
// lines (scroll markers, blank, counts, hint) and whichever banner, filter and
// callout lines are showing, so the footer is never cut off.
func (v *validate) listHeight(s *Session) int {
	extra := v.filter.chrome()
	if v.offline {
		extra += 2
	}
	if v.pinnedCount() > 0 {
		extra++
	}
	if v.noModIDCallout(s) > 0 {
		extra++
	}
	return max(3, s.BodyHeight()-7-extra)
}

// pinnedCount is how many findings are pinned Mods= entries.
func (v *validate) pinnedCount() int {
	n := 0
	for _, f := range v.findings {
		if f.Code == domain.CodePinnedModRef {
			n++
		}
	}
	return n
}

// pinnedCallout is the one-line explanation shown wherever pinned entries are
// listed, shortened to fit width. action names the key that fixes them.
func pinnedCallout(n, width int, b build.Build, action string) string {
	entries := plural(n, "Mods= entry is", "Mods= entries are")
	pinned := plural(n, "pinned entry", "pinned entries")
	if b == build.B41 {
		return fitLine(width,
			fmt.Sprintf("%s pinned to a Workshop ID; Build 41 uses plain mod IDs · %s", entries, action),
			fmt.Sprintf("%s pinned to a Workshop ID · %s", entries, action),
			fmt.Sprintf("%s · %s", pinned, action))
	}
	return fitLine(width,
		fmt.Sprintf("%s pinned to a Workshop ID and won't load on Build 42.20+ · %s", entries, action),
		fmt.Sprintf("%s pinned to a Workshop ID and won't load · %s", entries, action),
		fmt.Sprintf("%s won't load · %s", pinned, action))
}

// pinnedLabel is a pinned finding's row text: the entry and what the fix turns
// it into, which the full message would truncate away on most terminals.
func pinnedLabel(s *Session, f domain.Finding) string {
	subject := strings.TrimSpace(f.Subject)
	to := domain.ModToken(f.Subject, s.ExplicitTokens())
	sm := s.Cfg.ServerMods()
	if _, c, ok := sm.UnpinMod(f.Subject, s.ExplicitTokens()); ok && c.To == "" {
		return "pinned " + subject + " → remove (duplicate)" // the mod loads from another entry
	}
	if ws := domain.ParseModRef(subject).Workshop; !sm.HasItem(ws) {
		return "pinned " + subject + " → " + to + " (item " + ws + " not installed)"
	}
	return "pinned " + subject + " → " + to
}

// unpinToast describes one UnpinMod change in the user's terms.
func unpinToast(c domain.TokenChange) string {
	if c.To == "" {
		return "removed duplicate " + c.From // its mod already loads from another entry
	}
	return "rewrote " + c.From + " as " + c.To
}

// plural renders "1 entry" / "2 entries".
func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// findingItemID returns the finding's Workshop item ID if its Subject is one
// (numeric), else "". Used to offer "open in Steam" for item-level findings.
func findingItemID(f domain.Finding) string {
	if f.Code == domain.CodeContentFolder { // its subject is a path, not an item
		return ""
	}
	return parseWorkshopID(f.Subject)
}

func actionable(code string) bool {
	switch code {
	case domain.CodeMissingDependency, domain.CodeUnusedModID, domain.CodeUnusedMap,
		domain.CodeUnknownModID, domain.CodePinnedModRef, domain.CodeDelisted, domain.CodeBanned,
		codeMapOrder, codeModOrder:
		return true
	}
	return false
}

// countSeverity counts findings at the given severity level.
func countSeverity(findings []domain.Finding, sev domain.Severity) int {
	n := 0
	for _, f := range findings {
		if f.Severity == sev {
			n++
		}
	}
	return n
}

func (v *validate) View(s *Session) string {
	th := s.Theme
	if v.loading {
		return pad(v.load.view(th, "validating…"))
	}
	var b strings.Builder
	if v.offline {
		b.WriteString(th.Warn.Render(fitLine(s.ContentWidth(),
			"Couldn't check with the Steam Workshop, so only checks that need no Workshop data ran",
			"Steam Workshop check failed: local checks only")) + "\n\n")
	}
	if len(v.findings) == 0 {
		ok := "✓ no problems found"
		if v.offline {
			ok = "✓ no problems found by the local checks"
		}
		b.WriteString(th.OK.Render(ok) + "\n\n")
		b.WriteString(th.Muted.Render("esc: back"))
		return pad(b.String())
	}
	if line := v.filter.view(th); line != "" {
		b.WriteString(line + "\n\n")
	}
	shown := v.shownFindings()
	if len(shown) == 0 {
		b.WriteString(th.Muted.Render(fmt.Sprintf("no matches for %q", v.filter.query)) + "\n\n")
	}
	h := v.listHeight(s)
	start, end := listWindow(v.cursor, len(shown), h)
	if start > 0 {
		b.WriteString(th.Muted.Render(fmt.Sprintf("  ↑ %d more", start)) + "\n")
	}
	sm := s.Cfg.ServerMods()
	for i := start; i < end; i++ {
		f := shown[i]
		sel := i == v.cursor
		prefix := cursorPrefix(th, sel) + severityTagFor(th, f.Severity) + " "
		label := f.Message
		if f.Code == domain.CodePinnedModRef {
			label = pinnedLabel(s, f) // the callout below explains why
		}
		right := "manual"
		if ((f.Code == domain.CodeNoModID || f.Code == domain.CodeIDSpelling) && v.folderUnset(s)) || (f.Code == domain.CodeContentFolder && s.Profile != nil) {
			right = "↵ set folder"
		} else if f.Code == codeModOrder {
			right = "↵ open"
		} else if f.Replacement != "" && !sm.EnabledBesides(domain.ModID(f.Replacement), f.Subject) {
			right = "↵ rewrite"
		} else if f.Code == domain.CodeUnknownModID {
			right = "↵ remove" // name it: a plain "fix" here once removed working mods
		} else if actionable(f.Code) {
			right = "↵ fix"
		}
		b.WriteString(renderRow(th, s.ContentWidth(), prefix, label, right, sel) + "\n")
	}
	if end < len(shown) {
		b.WriteString(th.Muted.Render(fmt.Sprintf("  ↓ %d more", len(shown)-end)) + "\n")
	}

	b.WriteString("\n")
	if n := v.pinnedCount(); n > 0 {
		b.WriteString(th.Warn.Render(pinnedCallout(n, s.ContentWidth(), s.Build(), "F: fix all")) + "\n")
	}
	if n := v.noModIDCallout(s); n > 0 {
		b.WriteString(th.Warn.Render(fitLine(s.ContentWidth(),
			plural(n, "item declares no Mod ID on its Workshop page", "items declare no Mod ID on their Workshop pages")+" · w: read mod.info from the Workshop content folder",
			plural(n, "item declares", "items declare")+" no Mod ID · w: set Workshop folder",
			plural(n, "item", "items")+" without a Mod ID · w: fix")) + "\n")
	}
	b.WriteString(fmt.Sprintf("%s  %s  %s\n",
		th.Error.Render(fmt.Sprintf("%d errors", countSeverity(shown, domain.SeverityError))),
		th.Warn.Render(fmt.Sprintf("%d warnings", countSeverity(shown, domain.SeverityWarning))),
		th.Muted.Render(fmt.Sprintf("%d info", countSeverity(shown, domain.SeverityInfo)))))
	b.WriteString(th.Muted.Render(fitLine(s.ContentWidth(),
		"↵: fix selected   o: open page   r: resolve all missing   w: Workshop folder   /: filter   esc: back",
		"↵: fix   o: open page   r: resolve   w: folder   /: filter   esc: back",
		"↵ fix · o page · r resolve · w folder · / filter", // the bottom bar has esc
		"↵ fix · o page · r resolve · / filter · esc back")))
	return pad(b.String())
}

func severityTagFor(th Theme, sev domain.Severity) string {
	switch sev {
	case domain.SeverityError:
		return th.Error.Render("ERROR")
	case domain.SeverityWarning:
		return th.Warn.Render("WARN ")
	default:
		return th.Subtitle.Render("INFO ")
	}
}
