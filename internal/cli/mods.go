package cli

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/dustin/go-humanize"
	"github.com/kldzj/pzmod/pkg/build"
	"github.com/kldzj/pzmod/pkg/domain"
	"github.com/kldzj/pzmod/pkg/service"
	"github.com/kldzj/pzmod/pkg/steam"
	"github.com/kldzj/pzmod/pkg/store"
	"github.com/spf13/cobra"
)

func newModsCmd(st *store.Store) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mods",
		Short: "List, add, and remove mods",
	}
	cmd.AddCommand(newModsListCmd(st), newModsAddCmd(st), newModsRemoveCmd(st), newModsUnpinCmd(st), newModsShowCmd(st))
	return cmd
}

func newModsListCmd(st *store.Store) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List enabled mods and workshop items",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			t, err := resolveTarget(cmd, st)
			if err != nil {
				return err
			}
			cfg, err := t.config()
			if err != nil {
				return err
			}
			sm := cfg.ServerMods()
			if jsonEnabled(cmd) {
				return emitJSON(cmd, modsListJSON{
					Mods:          orEmpty(sm.Mods),
					WorkshopItems: orEmpty(sm.WorkshopItems),
					Maps:          orEmpty(sm.Maps),
					Pinned:        orEmpty(sm.PinnedMods()),
				})
			}
			cmd.Printf("%s (%d)\n", styleInfo.Render("Mods"), len(sm.Mods))
			for i, m := range sm.Mods {
				mark := ""
				if domain.ParseModRef(m).Pinned() {
					label := "pinned, won't load"
					if t.build() == build.B41 {
						label = "pinned to a Workshop ID"
					}
					mark = "  " + styleWarn.Render(label)
				}
				cmd.Printf("  %2d. %s%s\n", i+1, m, mark)
			}
			cmd.Printf("%s (%d)\n", styleInfo.Render("WorkshopItems"), len(sm.WorkshopItems))
			for _, id := range sm.WorkshopItems {
				cmd.Printf("  %s\n", id)
			}
			if len(sm.Maps) > 0 {
				cmd.Printf("%s: %s\n", styleInfo.Render("Map"), strings.Join(sm.Maps, "; "))
			}
			if n := len(sm.PinnedMods()); n > 0 {
				what := "the pinned entry"
				if n > 1 {
					what = fmt.Sprintf("the %d pinned entries", n)
				}
				cmd.Printf("hint: run `%s` to rewrite %s\n", unpinHint(cmd, t), what)
			}
			return nil
		},
	}
	addTargetFlags(cmd)
	return cmd
}

func newModsAddCmd(st *store.Store) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "add <workshop-id...>",
		Short: "Add workshop items (and optionally resolve dependencies)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			t, err := resolveTarget(cmd, st)
			if err != nil {
				return err
			}
			svc, err := t.servicesWithSteam(st)
			if err != nil {
				return err
			}
			if dry, _ := cmd.Flags().GetBool("dry-run"); !dry {
				release, err := t.lockForEdit(cmd, st)
				if err != nil {
					return err
				}
				defer release()
			}
			cfg, err := t.config()
			if err != nil {
				return err
			}
			sm := cfg.ServerMods()

			asJSON := jsonEnabled(cmd)
			dryRun, _ := cmd.Flags().GetBool("dry-run")
			resolveDeps, _ := cmd.Flags().GetBool("resolve-deps")
			var projected domain.ServerMods
			var result any                      // JSON payload for the chosen path
			var considered []steam.WorkshopItem // items whose mods were added
			if resolveDeps {
				plan, err := svc.Resolve(cmd.Context(), args, sm)
				if err != nil {
					return err
				}
				projected = plan.Apply(sm, t.build().ExplicitTokens())
				for _, it := range plan.Items {
					considered = append(considered, it)
				}
				if asJSON {
					rj := newResolveJSON(plan)
					rj.DryRun = dryRun
					result = rj
				} else {
					printPlan(cmd, plan, sm)
				}
			} else {
				updated, missing, added, err := shallowAdd(cmd.Context(), svc, sm, args, t.build().ExplicitTokens())
				if err != nil {
					return err
				}
				projected = updated
				considered = added
				// Name the IDs written: they are what the server loads.
				var newMods []string
				for _, tok := range removedFrom(updated.Mods, sm.Mods) {
					newMods = append(newMods, domain.ModID(tok))
				}
				newMods = newModsOnly(newMods, sm) // pinned entries rewritten in place are "repaired"
				newMaps := removedFrom(updated.Maps, sm.Maps)
				if asJSON {
					addedIDs := make([]string, len(added))
					for i, it := range added {
						addedIDs[i] = it.PublishedFileID
					}
					result = shallowAddJSON{Added: addedIDs, AddMods: orEmpty(newMods), AddMaps: orEmpty(newMaps),
						Missing: orEmpty(missing), DryRun: dryRun}
				} else {
					verb := "added"
					if dryRun {
						verb = "would add"
					}
					cmd.Printf("%s %d item(s)\n", verb, len(added))
					if len(newMods) > 0 {
						cmd.Println(styleMuted.Render("  mods:"), strings.Join(newMods, ", "))
					}
					if len(newMaps) > 0 {
						cmd.Println(styleMuted.Render("  maps:"), strings.Join(newMaps, ", "))
					}
					if len(missing) > 0 {
						cmd.Println(styleWarn.Render("could not fetch:"), strings.Join(missing, ", "))
					}
				}
			}

			// Adding a mod whose only entries are pinned rewrites them in place
			// (domain.ServerMods.AddMod); say so rather than leave it to a diff.
			repaired := orEmpty(removedFrom(sm.PinnedMods(), projected.PinnedMods()))
			switch r := result.(type) {
			case resolveJSON:
				r.Repaired = repaired
				r.AddMods = orEmpty(newModsOnly(r.AddMods, sm)) // repairs are listed once, under repaired
				result = r
			case shallowAddJSON:
				r.Repaired = repaired
				result = r
			}
			if !asJSON {
				// With no build set, an item whose two builds' mod.info files
				// disagree got one of the IDs; say which, and how to choose.
				// Only items this add wrote mods for: an item already enabled
				// (a resolved dependency, say) got nothing to note.
				fresh := map[string]bool{}
				for _, tok := range removedFrom(projected.Mods, sm.Mods) {
					fresh[domain.ModID(tok)] = true
				}
				sort.Slice(considered, func(i, j int) bool { return considered[i].PublishedFileID < considered[j].PublishedFileID })
				for i := range considered {
					if p := considered[i].Parse(); len(p.Alternates) > 0 && anyIn(p.DefaultMods(), fresh) {
						cmd.Printf("%s %s has different mod IDs per game build: %s %s, %s left off; to choose, set the build: `%s`\n",
							styleWarn.Render("note:"), itemTitleOf(&considered[i]), wouldVerb(dryRun, "added", "would add"),
							strings.Join(p.DefaultMods(), ", "), strings.Join(p.Alternates, ", "), buildHint(t))
					}
				}
			}
			if n := len(repaired); n > 0 && !asJSON {
				verb := "fixed"
				if dryRun {
					verb = "would fix"
				}
				cmd.Printf("%s %s\n", verb, count(n, "pinned Mods= entry", "pinned Mods= entries"))
			}

			if dryRun {
				if asJSON {
					return emitJSON(cmd, result)
				}
				cmd.Println(styleMuted.Render("dry run: nothing written"))
				return nil
			}

			cfg.ApplyServerMods(projected)
			if err := saveConfig(cmd, svc, t, cfg, "before mods add"); err != nil {
				return err
			}
			if asJSON {
				return emitJSON(cmd, result)
			}
			return nil
		},
	}
	cmd.Flags().Bool("resolve-deps", false, "also add transitive dependencies")
	cmd.Flags().Bool("no-backup", false, "do not snapshot before saving")
	cmd.Flags().Bool("dry-run", false, "resolve and show the plan without writing")
	addTargetFlags(cmd)
	addWorkshopFlag(cmd)
	return cmd
}

func newModsRemoveCmd(st *store.Store) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "remove <id...>",
		Short: "Remove mod IDs and/or workshop items",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			t, err := resolveTarget(cmd, st)
			if err != nil {
				return err
			}
			if dry, _ := cmd.Flags().GetBool("dry-run"); !dry {
				release, err := t.lockForEdit(cmd, st)
				if err != nil {
					return err
				}
				defer release()
			}
			cfg, err := t.config()
			if err != nil {
				return err
			}
			before := cfg.ServerMods().Clone()
			after := before
			for _, id := range args {
				after = after.RemoveItem(id).RemoveMod(id).RemoveMap(id)
			}

			if dryRun, _ := cmd.Flags().GetBool("dry-run"); dryRun {
				prev := removePreviewJSON{
					RemovedMods:  orEmpty(removedFrom(before.Mods, after.Mods)),
					RemovedItems: orEmpty(removedFrom(before.WorkshopItems, after.WorkshopItems)),
					RemovedMaps:  orEmpty(removedFrom(before.Maps, after.Maps)),
					DryRun:       true,
				}
				if jsonEnabled(cmd) {
					return emitJSON(cmd, prev)
				}
				cmd.Printf("would remove %d mod(s), %d item(s), %d map(s) (dry run, nothing written)\n",
					len(prev.RemovedMods), len(prev.RemovedItems), len(prev.RemovedMaps))
				return nil
			}

			cfg.ApplyServerMods(after)
			if err := saveConfig(cmd, t.services(st), t, cfg, "before mods remove"); err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return emitJSON(cmd, map[string][]string{"removed": args})
			}
			return nil
		},
	}
	cmd.Flags().Bool("no-backup", false, "do not snapshot before saving")
	cmd.Flags().Bool("dry-run", false, "show what would be removed without writing")
	cmd.ValidArgsFunction = completeInstalledIDs(st)
	addTargetFlags(cmd)
	return cmd
}

func newModsUnpinCmd(st *store.Store) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "unpin",
		Short: "Rewrite workshop-pinned Mods= entries (workshop\\id), which Build 42.20 cannot load",
		Long: "Build 42.20 and later remove every backslash from Mods= before loading, so an entry\n" +
			"pinned to a Workshop ID (100100\\CoolMod, as older pzmod versions wrote it) is read as\n" +
			"100100CoolMod and never loads. unpin rewrites each one to \\CoolMod on a Build 42 profile\n" +
			"(plain CoolMod on Build 41 or when no build is set), keeping its place in the load order,\n" +
			"and drops it when another entry already enables the mod. A backup is taken first unless\n" +
			"--no-backup is set.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			t, err := resolveTarget(cmd, st)
			if err != nil {
				return err
			}
			dryRun, _ := cmd.Flags().GetBool("dry-run")
			if !dryRun {
				release, err := t.lockForEdit(cmd, st)
				if err != nil {
					return err
				}
				defer release()
			}
			cfg, err := t.config()
			if err != nil {
				return err
			}
			after, changes := cfg.ServerMods().UnpinMods(t.build().ExplicitTokens())

			if len(changes) > 0 && !dryRun {
				cfg.ApplyServerMods(after)
				if err := saveConfig(cmd, t.services(st), t, cfg, "before mods unpin"); err != nil {
					return err
				}
			}

			if jsonEnabled(cmd) {
				out := unpinJSON{Changes: make([]tokenChangeJSON, 0, len(changes)), DryRun: dryRun}
				for _, c := range changes {
					out.Changes = append(out.Changes, tokenChangeJSON{From: c.From, To: c.To})
				}
				return emitJSON(cmd, out)
			}
			if len(changes) == 0 {
				cmd.Println(styleOK.Render("OK") + " no pinned entries")
				return nil
			}
			sm := cfg.ServerMods()
			rewrote, dropped := 0, 0
			for _, c := range changes {
				switch {
				case c.To != "":
					rewrote++
					note := ""
					if ws := domain.ParseModRef(c.From).Workshop; !sm.HasItem(ws) {
						note = styleMuted.Render(" (Workshop item " + ws + " is not installed)")
					}
					cmd.Printf("%s -> %s%s\n", c.From, c.To, note)
				case dryRun:
					dropped++
					cmd.Printf("%s would be dropped (%s is already enabled)\n", c.From, domain.ModID(c.From))
				default:
					dropped++
					cmd.Printf("%s dropped (%s is already enabled)\n", c.From, domain.ModID(c.From))
				}
			}
			if dryRun {
				cmd.Printf("would %s (dry run, nothing written)\n", unpinSummary(rewrote, dropped, "rewrite", "drop"))
				return nil
			}
			saved := "saved (backup taken)"
			if noBackup, _ := cmd.Flags().GetBool("no-backup"); noBackup {
				saved = "saved (no backup)"
			}
			cmd.Printf("%s · %s\n", unpinSummary(rewrote, dropped, "rewrote", "dropped"), saved)
			return nil
		},
	}
	cmd.Flags().Bool("no-backup", false, "do not snapshot before saving")
	cmd.Flags().Bool("dry-run", false, "show what would be rewritten without writing")
	addTargetFlags(cmd)
	return cmd
}

// unpinSummary renders "rewrote 2 entries and dropped 1 duplicate" from the
// counts, leaving out a zero part.
func unpinSummary(rewrote, dropped int, rewriteVerb, dropVerb string) string {
	var parts []string
	if rewrote > 0 {
		parts = append(parts, rewriteVerb+" "+count(rewrote, "entry", "entries"))
	}
	if dropped > 0 {
		parts = append(parts, dropVerb+" "+count(dropped, "duplicate", "duplicates"))
	}
	return strings.Join(parts, " and ")
}

// count renders "1 entry" / "2 entries".
func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func shallowAdd(ctx context.Context, svc *service.Services, sm domain.ServerMods, ids []string, explicit bool) (domain.ServerMods, []string, []steam.WorkshopItem, error) {
	items, missing, err := svc.Details(ctx, ids)
	if err != nil {
		return sm, nil, nil, err
	}
	var content []steam.WorkshopItem
	var memberIDs []string
	for _, it := range items {
		if it.IsCollection() {
			memberIDs = append(memberIDs, it.GetChildIDs()...)
		} else {
			content = append(content, it)
		}
	}
	if len(memberIDs) > 0 {
		members, miss, err := svc.Details(ctx, memberIDs)
		if err != nil {
			return sm, nil, nil, err
		}
		missing = append(missing, miss...)
		for _, m := range members {
			if !m.IsCollection() {
				content = append(content, m)
			}
		}
	}
	for _, it := range content {
		sm = sm.AddItem(it.PublishedFileID)
		parsed := it.Parse()
		for _, mod := range parsed.DefaultMods() { // optional extras found only on disk stay off
			sm = sm.AddMod(domain.ModToken(mod, explicit))
		}
		for _, mp := range parsed.Maps {
			sm = sm.AddMap(mp)
		}
	}
	return sm, missing, content, nil
}

// newModsOnly drops the planned mods that sm already lists. The resolver plans
// those only because their entries are pinned (they never load), so applying
// the plan rewrites them rather than adding anything.
func newModsOnly(planned []string, sm domain.ServerMods) []string {
	var out []string
	for _, m := range planned {
		if !sm.HasMod(m) {
			out = append(out, m)
		}
	}
	return out
}

// printPlan prints a resolution plan against the config sm. Planned mods that
// sm already lists (only as pinned entries, which never load) are rewrites,
// reported separately, so they are not counted as new here.
func printPlan(cmd *cobra.Command, plan service.ResolvePlan, sm domain.ServerMods) {
	cmd.Printf("resolved: +%d items, +%d mods, +%d maps\n",
		len(plan.AddWorkshopItems), len(newModsOnly(plan.AddMods, sm)), len(plan.AddMaps))
	if len(plan.Missing) > 0 {
		cmd.Println(styleWarn.Render("missing:"), strings.Join(plan.Missing, ", "))
	}
	for _, mm := range plan.MultiMod {
		cmd.Printf("%s item %s declares multiple mods: %s\n",
			styleWarn.Render("note:"), mm.ItemID, strings.Join(mm.ModIDs, ", "))
	}
	if len(plan.Cycles) > 0 {
		cmd.Println(styleWarn.Render(fmt.Sprintf("%d dependency cycle(s) detected", len(plan.Cycles))))
	}
}

func newModsShowCmd(st *store.Store) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "show <id...>",
		Short: "Show resolved Workshop details for one or more items",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			profile, _ := cmd.Flags().GetString("profile")
			if !st.HasAPIKey(profile) {
				return errNoKey
			}
			key, _ := st.APIKey(profile)
			svc := service.New(steamFactory(key), st)
			// Read mod IDs where the given (or default) profile's server keeps
			// its mods, like the commands that take a target do.
			p, perr := st.Profile(profile)
			if profile == "" {
				p, perr = st.DefaultProfile()
			}
			if perr == nil {
				svc.ContentPath, svc.Build = p.WorkshopContentPath, build.Parse(p.Build)
			}
			if v, _ := cmd.Flags().GetString("workshop-path"); v != "" {
				wp, err := workshopPathFlag(v)
				if err != nil {
					return err
				}
				svc.ContentPath = wp
			}

			items, missing, err := svc.Details(cmd.Context(), args)
			if err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				out := modShowResultJSON{
					Items:   make([]modShowJSON, 0, len(items)),
					Missing: orEmpty(missing),
				}
				for i := range items {
					out.Items = append(out.Items, newModShowJSON(&items[i]))
				}
				return emitJSON(cmd, out)
			}
			for i := range items {
				printModDetails(cmd, &items[i])
			}
			if len(missing) > 0 {
				cmd.Println(styleWarn.Render("could not fetch:"), strings.Join(missing, ", "))
			}
			return nil
		},
	}
	cmd.ValidArgsFunction = completeInstalledIDs(st)
	cmd.Flags().StringP("profile", "p", "", "use a profile's API key, build and Workshop content folder (default: the default profile's)")
	cmd.Flags().String("workshop-path", "", "server's Workshop content folder, to read mod IDs from mod.info")
	return cmd
}

func printModDetails(cmd *cobra.Command, it *steam.WorkshopItem) {
	parsed := it.Parse()
	kind := "mod"
	if it.IsCollection() {
		kind = "collection"
	}
	cmd.Printf("%s  %s\n", styleInfo.Render(it.PublishedFileID), it.Title)
	cmd.Printf("  type: %s   size: %s\n", kind, humanize.Bytes(uint64(it.FileSize)))
	if ids := parsed.DefaultMods(); len(ids) > 0 {
		from := ""
		if parsed.FromModInfo {
			from = styleMuted.Render(" (from mod.info)")
		}
		cmd.Printf("  mod ids: %s%s\n", strings.Join(ids, ", "), from)
	}
	if len(parsed.Optional) > 0 {
		cmd.Printf("  optional: %s %s\n", strings.Join(parsed.Optional, ", "), styleMuted.Render("(in mod.info, not on the Workshop page; not added by default)"))
	}
	if len(parsed.Alternates) > 0 {
		cmd.Printf("  other build: %s %s\n", strings.Join(parsed.Alternates, ", "), styleMuted.Render("(the profile has no build set; this is the other build's ID)"))
	}
	if len(parsed.Maps) > 0 {
		cmd.Printf("  maps: %s\n", strings.Join(parsed.Maps, ", "))
	}
	if it.IsCollection() && len(it.Children) > 0 {
		cmd.Printf("  items: %s\n", strings.Join(it.GetChildIDs(), ", "))
	}
	if it.ShortDesc != "" {
		cmd.Printf("  %s\n", styleMuted.Render(it.ShortDesc))
	}
	cmd.Println()
}

// removedFrom returns the entries in before that are absent from after.
func removedFrom(before, after []string) []string {
	inAfter := make(map[string]bool, len(after))
	for _, x := range after {
		inAfter[x] = true
	}
	var out []string
	for _, x := range before {
		if !inAfter[x] {
			out = append(out, x)
		}
	}
	return out
}

func wouldVerb(dryRun bool, done, would string) string {
	if dryRun {
		return would
	}
	return done
}

func itemTitleOf(it *steam.WorkshopItem) string {
	if it.Title != "" {
		return it.Title
	}
	return it.PublishedFileID
}

// buildHint is the command that sets the target's game build: a profile edit
// for a stored profile; for an ad-hoc --file, saving it as a profile, since
// only a profile can remember a build.
func buildHint(t target) string {
	if t.adHoc {
		return "pzmod profile add --name <name> --file " + shellArg(t.iniPath()) + " --build <b41|b42>"
	}
	return "pzmod profile edit " + shellArg(t.profileID()) + " --build <b41|b42>"
}

func anyIn(ids []string, set map[string]bool) bool {
	for _, id := range ids {
		if set[id] {
			return true
		}
	}
	return false
}
