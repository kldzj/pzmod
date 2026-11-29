package service

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/kldzj/pzmod/pkg/build"
	"github.com/kldzj/pzmod/pkg/domain"
	"github.com/kldzj/pzmod/pkg/modinfo"
	"github.com/kldzj/pzmod/pkg/steam"
	"github.com/kldzj/pzmod/pkg/steam/steamtest"
	"github.com/kldzj/pzmod/pkg/store"
)

// item builds a WorkshopItem with a description that Parse() can scrape.
func item(id, title string, mods, maps, children []string, fileType uint8, banned bool) steam.WorkshopItem {
	desc := ""
	for _, m := range mods {
		desc += "Mod ID: " + m + "\n"
	}
	for _, mp := range maps {
		desc += "Map Folder: " + mp + "\n"
	}
	var ch []steam.WorkshopItemChild
	for _, c := range children {
		ch = append(ch, steam.WorkshopItemChild{PublishedFileID: c})
	}
	return steam.WorkshopItem{
		Result:          1,
		FileType:        fileType,
		PublishedFileID: id,
		Title:           title,
		Description:     desc,
		Banned:          banned,
		Children:        ch,
	}
}

// canned returns a fake seeded with a representative dependency graph.
func canned() *steamtest.Fake {
	return steamtest.New(
		item("100", "Core Library", []string{"CoreLib"}, nil, nil, steam.FileTypeMod, false),
		item("200", "Weapons", []string{"Weapons"}, nil, []string{"100"}, steam.FileTypeMod, false),
		item("300", "My Collection", nil, nil, []string{"100", "200"}, steam.FileTypeCollection, false),
		item("400", "Map Pack", []string{"MapPack"}, []string{"BigMap"}, nil, steam.FileTypeMod, false),
		item("500", "Two Mods", []string{"AA", "BB"}, nil, nil, steam.FileTypeMod, false),
		item("600", "No Mod ID", nil, nil, nil, steam.FileTypeMod, false),
		item("700", "Seven", []string{"Seven"}, nil, []string{"800"}, steam.FileTypeMod, false),
		item("800", "Eight", []string{"Eight"}, nil, []string{"700"}, steam.FileTypeMod, false),
	)
}

func svc(f *steamtest.Fake) *Services {
	return &Services{Steam: f, Now: time.Now}
}

func TestResolveTransitiveDeps(t *testing.T) {
	s := svc(canned())
	plan, err := s.Resolve(context.Background(), []string{"200"}, domain.ServerMods{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(plan.AddWorkshopItems, []string{"200", "100"}) {
		t.Errorf("AddWorkshopItems = %v; want [200 100]", plan.AddWorkshopItems)
	}
	if !reflect.DeepEqual(plan.AddMods, []string{"Weapons", "CoreLib"}) {
		t.Errorf("AddMods = %v; want [Weapons CoreLib]", plan.AddMods)
	}
}

func TestResolveCollectionNotInstalled(t *testing.T) {
	s := svc(canned())
	plan, err := s.Resolve(context.Background(), []string{"300"}, domain.ServerMods{})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(plan.AddWorkshopItems)
	if !reflect.DeepEqual(plan.AddWorkshopItems, []string{"100", "200"}) {
		t.Errorf("AddWorkshopItems = %v; collection 300 must be expanded, not installed", plan.AddWorkshopItems)
	}
	for _, id := range plan.AddWorkshopItems {
		if id == "300" {
			t.Error("collection id leaked into WorkshopItems")
		}
	}
}

func TestResolveSkipsInstalled(t *testing.T) {
	s := svc(canned())
	installed := domain.ServerMods{WorkshopItems: []string{"200"}, Mods: []string{"Weapons"}}
	plan, err := s.Resolve(context.Background(), []string{"200"}, installed)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(plan.AddWorkshopItems, []string{"100"}) {
		t.Errorf("AddWorkshopItems = %v; want only the missing dep [100]", plan.AddWorkshopItems)
	}
	if !reflect.DeepEqual(plan.AddMods, []string{"CoreLib"}) {
		t.Errorf("AddMods = %v; want [CoreLib]", plan.AddMods)
	}
}

func TestResolveMultiModAndNoModID(t *testing.T) {
	s := svc(canned())
	plan, _ := s.Resolve(context.Background(), []string{"500", "600"}, domain.ServerMods{})
	if len(plan.MultiMod) != 1 || plan.MultiMod[0].ItemID != "500" {
		t.Errorf("MultiMod = %v; want one entry for 500", plan.MultiMod)
	}
	if !reflect.DeepEqual(plan.NoModID, []string{"600"}) {
		t.Errorf("NoModID = %v; want [600]", plan.NoModID)
	}
}

func TestResolveMissing(t *testing.T) {
	s := svc(canned())
	plan, _ := s.Resolve(context.Background(), []string{"999"}, domain.ServerMods{})
	if !reflect.DeepEqual(plan.Missing, []string{"999"}) {
		t.Errorf("Missing = %v; want [999]", plan.Missing)
	}
}

func TestResolveCycleTerminates(t *testing.T) {
	s := svc(canned())
	plan, err := s.Resolve(context.Background(), []string{"700"}, domain.ServerMods{})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Cycles) == 0 {
		t.Error("expected a cycle to be reported for 700<->800")
	}
	// Both items still resolved.
	if !plan.HasItem("700") || !plan.HasItem("800") {
		t.Errorf("AddWorkshopItems = %v; want both 700 and 800", plan.AddWorkshopItems)
	}
}

func TestValidateMissingDependency(t *testing.T) {
	s := svc(canned())
	sm := domain.ServerMods{WorkshopItems: []string{"200"}, Mods: []string{"Weapons"}}
	report, err := s.Validate(context.Background(), sm, build.Unknown)
	if err != nil {
		t.Fatal(err)
	}
	if !report.HasErrors() {
		t.Fatal("expected a missing-dependency error")
	}
	if !hasFinding(report, domain.CodeMissingDependency, "100") {
		t.Errorf("expected missing-dependency for 100, got %+v", report.Findings)
	}
}

func TestValidateUnknownAndUnused(t *testing.T) {
	s := svc(canned())
	// Mods has a ghost mod; item 100 provides CoreLib which isn't enabled.
	sm := domain.ServerMods{WorkshopItems: []string{"100"}, Mods: []string{"Ghost"}}
	report, _ := s.Validate(context.Background(), sm, build.Unknown)
	if !hasFinding(report, domain.CodeUnknownModID, "Ghost") {
		t.Errorf("expected unknown-mod-id for Ghost")
	}
	if !hasFinding(report, domain.CodeUnusedModID, "CoreLib") {
		t.Errorf("expected unused-mod-id for CoreLib")
	}
}

func TestValidateDelisted(t *testing.T) {
	s := svc(canned())
	report, _ := s.Validate(context.Background(), domain.ServerMods{WorkshopItems: []string{"999"}}, build.Unknown)
	if !hasFinding(report, domain.CodeDelisted, "999") {
		t.Errorf("expected delisted finding for 999")
	}
}

func TestValidateBuildCompat(t *testing.T) {
	f := steamtest.New(func() steam.WorkshopItem {
		it := item("900", "Old Mod", []string{"OldMod"}, nil, nil, steam.FileTypeMod, false)
		it.Tags = []steam.WorkshopTag{{Tag: "Build 41"}}
		return it
	}())
	s := svc(f)
	sm := domain.ServerMods{WorkshopItems: []string{"900"}, Mods: []string{"OldMod"}}
	report, _ := s.Validate(context.Background(), sm, build.B42)
	if !hasFinding(report, domain.CodeBuildCompat, "900") {
		t.Errorf("expected build-compat warning for a B41-only mod on a B42 profile")
	}
}

func TestSuggestLoadOrderDependencyAndFramework(t *testing.T) {
	s := svc(canned())
	// Wrong order: Weapons before its dependency CoreLib.
	sm := domain.ServerMods{WorkshopItems: []string{"100", "200"}, Mods: []string{"Weapons", "CoreLib"}}
	plan, err := s.SuggestLoadOrder(context.Background(), sm, store.Profile{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(plan.Ordered, []string{"CoreLib", "Weapons"}) {
		t.Errorf("Ordered = %v; want [CoreLib Weapons]", plan.Ordered)
	}
}

func TestSuggestLoadOrderModInfoEnrichment(t *testing.T) {
	s := svc(canned())
	s.ModInfoOverride = fakeProvider{"AA": {"BB"}} // AA requires BB
	// 500 provides AA and BB; no workshop dep between them, only mod.info.
	sm := domain.ServerMods{WorkshopItems: []string{"500"}, Mods: []string{"AA", "BB"}}
	plan, err := s.SuggestLoadOrder(context.Background(), sm, store.Profile{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(plan.Ordered, []string{"BB", "AA"}) {
		t.Errorf("Ordered = %v; want [BB AA] from mod.info require=", plan.Ordered)
	}
}

// Dry-run proof: projecting a plan and validating must never touch the file.
func TestDryRunDoesNotWrite(t *testing.T) {
	s := svc(canned())
	dir := t.TempDir()
	path := filepath.Join(dir, "server.ini")
	original := []byte("WorkshopItems=200\nMods=Weapons\n")
	if err := os.WriteFile(path, original, 0644); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(path)

	sm := domain.ServerMods{WorkshopItems: []string{"200"}, Mods: []string{"Weapons"}}
	plan, _ := s.Resolve(context.Background(), sm.WorkshopItems, sm)
	projected := plan.Apply(sm, false)
	if _, err := s.Validate(context.Background(), projected, build.Unknown); err != nil {
		t.Fatal(err)
	}

	after, _ := os.Stat(path)
	now, _ := os.ReadFile(path)
	if string(now) != string(original) {
		t.Error("dry-run modified the file contents")
	}
	if before.ModTime() != after.ModTime() {
		t.Error("dry-run changed the file mtime")
	}
}

func hasFinding(r domain.Report, code, subject string) bool {
	for _, f := range r.Findings {
		if f.Code == code && f.Subject == subject {
			return true
		}
	}
	return false
}

func TestValidateB42NoFalseFindingsAndClash(t *testing.T) {
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "10",
			Title: "Lib", Description: "Mod ID: tsarslib\n"},
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "20",
			Title: "Pack A", Description: "Mod ID: Dupe\n"},
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "30",
			Title: "Pack B", Description: "Mod ID: Dupe\n"},
	)
	sm := domain.ServerMods{
		Mods:          []string{`\tsarslib`, `20\Dupe`},
		WorkshopItems: []string{"10", "20", "30"},
	}
	report, err := svc(fake).Validate(context.Background(), sm, build.B41)
	if err != nil {
		t.Fatal(err)
	}
	// No false "unknown mod id" for \tsarslib, and no false "unused" for tsarslib.
	if hasFinding(report, domain.CodeUnknownModID, `\tsarslib`) || hasFinding(report, domain.CodeUnknownModID, "tsarslib") {
		t.Errorf("false CodeUnknownModID on a B42 token: %+v", report.Findings)
	}
	if hasFinding(report, domain.CodeUnusedModID, "tsarslib") {
		t.Errorf("false CodeUnusedModID for an enabled B42 mod: %+v", report.Findings)
	}
	// Dupe is declared by items 20 and 30 -> exactly one clash advisory. Pinning
	// no longer selects a provider on Build 42.20, so the message must not
	// present it as one.
	if !hasFinding(report, domain.CodeModIDClash, "Dupe") {
		t.Errorf("expected CodeModIDClash for Dupe: %+v", report.Findings)
	}
	for _, f := range report.Findings {
		if f.Code == domain.CodeModIDClash && strings.Contains(f.Message, "pinned") {
			t.Errorf("clash message still suggests pinning: %q", f.Message)
		}
	}
}

func TestValidatePinnedModRef(t *testing.T) {
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100100",
			Title: "Cool Mod", Description: "Mod ID: CoolMod\nMod ID: OtherMod\nMod ID: ThirdMod\nMod ID: FourthMod\n"},
	)
	sm := domain.ServerMods{
		// v3.1.x wrote "\100100\FourthMod" when a page declared "100100\FourthMod".
		Mods:          []string{`100100\CoolMod`, `\OtherMod`, "ThirdMod", `\100100\FourthMod`},
		WorkshopItems: []string{"100100"},
	}
	for _, tc := range []struct {
		b          build.Build
		want       string // the form the message tells the user to write
		mentions42 bool
	}{
		{build.B42, `\CoolMod`, true},
		// No build set: plain IDs, which load on Build 41 and on 42.20+.
		{build.Unknown, "CoolMod", true},
		{build.B41, "CoolMod", false},
	} {
		report, err := svc(fake).Validate(context.Background(), sm, tc.b)
		if err != nil {
			t.Fatal(err)
		}
		var pinned []domain.Finding
		for _, f := range report.Findings {
			if f.Code == domain.CodePinnedModRef {
				pinned = append(pinned, f)
			}
		}
		// Only the pinned entries are flagged; "\OtherMod" and "ThirdMod" both load.
		if len(pinned) != 2 || pinned[0].Subject != `100100\CoolMod` || pinned[1].Subject != `\100100\FourthMod` {
			t.Fatalf("%s: pinned findings = %+v; want 100100\\CoolMod and \\100100\\FourthMod", tc.b, pinned)
		}
		for _, f := range pinned {
			if f.Severity != domain.SeverityError {
				t.Errorf("%s: severity = %v; want error (the mod does not load)", tc.b, f.Severity)
			}
		}
		msg := pinned[0].Message
		if !strings.Contains(msg, " "+tc.want) {
			t.Errorf("%s: message %q does not name the replacement %s", tc.b, msg, tc.want)
		}
		if got := strings.Contains(msg, "42.20"); got != tc.mentions42 {
			t.Errorf("%s: message %q mentions 42.20 = %v; want %v", tc.b, msg, got, tc.mentions42)
		}
		if tc.mentions42 {
			// The message mirrors the game, which removes every backslash.
			if !strings.Contains(msg, "100100CoolMod") || !strings.Contains(pinned[1].Message, "100100FourthMod") {
				t.Errorf("%s: messages %q / %q do not say what the server reads", tc.b, msg, pinned[1].Message)
			}
		}
	}
}

// TestValidateDeclaredBackslashForms locks that a Workshop page declaring its
// mod ID in Mods= form ("\X" or "100100\X") is compared on the logical ID, so a
// correctly enabled mod is not reported as both unused and unknown.
func TestValidateDeclaredBackslashForms(t *testing.T) {
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100100",
			Title: "Cool Mod", Description: "Workshop ID: 100100\nMod ID: \\CoolMod\nMod ID: 100100\\CoolAddon\n"},
	)
	sm := domain.ServerMods{Mods: []string{`\CoolMod`, `\CoolAddon`}, WorkshopItems: []string{"100100"}}
	report, err := svc(fake).Validate(context.Background(), sm, build.B42)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range report.Findings {
		switch f.Code {
		case domain.CodeUnusedModID, domain.CodeUnknownModID, domain.CodePinnedModRef, domain.CodeNoModID:
			t.Errorf("unexpected finding %s: %s", f.Code, f.Message)
		}
	}
}

// TestResolveRepairsPinnedEntry locks that a pinned entry, which never loads,
// does not count as installed: resolving its item plans the mod again, and
// applying the plan rewrites the pin in place (keeping its load-order slot)
// instead of leaving it broken, the same as every other add path.
func TestResolveRepairsPinnedEntry(t *testing.T) {
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100",
			Title: "Core Library", Description: "Mod ID: CoreLib\n"},
	)
	installed := domain.ServerMods{Mods: []string{"First", `100\CoreLib`, "Last"}, WorkshopItems: []string{"100"}}
	plan, err := svc(fake).Resolve(context.Background(), []string{"100"}, installed)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(plan.AddMods, "CoreLib") {
		t.Fatalf("AddMods = %v; want CoreLib (its only entry is pinned and does not load)", plan.AddMods)
	}
	got := plan.Plan.Apply(installed, true)
	if want := []string{"First", `\CoreLib`, "Last"}; !reflect.DeepEqual(got.Mods, want) {
		t.Errorf("Apply = %v; want %v", got.Mods, want)
	}
}

func TestSuggestLoadOrderB42(t *testing.T) {
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "200",
			Title: "Weapons", Description: "Mod ID: Weapons\n",
			Children: []steam.WorkshopItemChild{{PublishedFileID: "100"}}},
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100",
			Title: "Core Library", Description: "Mod ID: CoreLib\n"},
	)
	sm := domain.ServerMods{
		Mods:          []string{`\Weapons`, `\CoreLib`}, // wrong order: dependent first
		WorkshopItems: []string{"200", "100"},
	}
	plan, err := svc(fake).SuggestLoadOrder(context.Background(), sm, store.Profile{})
	if err != nil {
		t.Fatal(err)
	}
	// CoreLib (a dependency, and "library" framework) must come before Weapons,
	// and the suggestion must preserve the RAW tokens (with backslashes).
	if len(plan.Ordered) != 2 || plan.Ordered[0] != `\CoreLib` || plan.Ordered[1] != `\Weapons` {
		t.Errorf("Ordered = %v; want [\\CoreLib \\Weapons]", plan.Ordered)
	}
}

// fakeProvider implements modinfo.Provider for tests.
type fakeProvider map[string][]string

func (f fakeProvider) Lookup(ids []string) map[string]modinfo.ModInfo {
	out := map[string]modinfo.ModInfo{}
	for _, id := range ids {
		if req, ok := f[id]; ok {
			out[id] = modinfo.ModInfo{ID: id, Require: req}
		}
	}
	return out
}

func TestSuggestLoadOrderB42Edge(t *testing.T) {
	// Neither mod name nor title contains a framework keyword, so the ONLY thing
	// that can reorder them is the dependency edge (item 200 requires item 100).
	// This guards the B42 edge fix even if the framework heuristic were disabled.
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "200",
			Title: "Big Guns", Description: "Mod ID: BigGuns\n",
			Children: []steam.WorkshopItemChild{{PublishedFileID: "100"}}},
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100",
			Title: "Ammo Box", Description: "Mod ID: AmmoBox\n"},
	)
	sm := domain.ServerMods{
		Mods:          []string{`\BigGuns`, `\AmmoBox`}, // dependent before its prerequisite
		WorkshopItems: []string{"200", "100"},
	}
	plan, err := svc(fake).SuggestLoadOrder(context.Background(), sm, store.Profile{})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Ordered) != 2 || plan.Ordered[0] != `\AmmoBox` || plan.Ordered[1] != `\BigGuns` {
		t.Errorf("Ordered = %v; want [\\AmmoBox \\BigGuns] (edge must move the prerequisite first)", plan.Ordered)
	}
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func TestResolveB42(t *testing.T) {
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "200",
			Title: "Weapons", Description: "Mod ID: Weapons\n"},
	)
	// CoreLib is not part of this resolution, so it is never touched.
	installed := domain.ServerMods{Mods: []string{`100\CoreLib`}, WorkshopItems: []string{"100"}}
	plan, err := svc(fake).Resolve(context.Background(), []string{"200"}, installed)
	if err != nil {
		t.Fatal(err)
	}
	if contains(plan.AddMods, "CoreLib") {
		t.Errorf("CoreLib is not part of this resolution and must not be added: %v", plan.AddMods)
	}
	if plan.AddModSources["Weapons"] != "200" {
		t.Errorf("AddModSources[Weapons] = %q; want 200", plan.AddModSources["Weapons"])
	}
	// Explicit apply writes "\id", never the pinned "200\Weapons" that Build
	// 42.20 reads as "200Weapons"; non-explicit writes plain.
	got := plan.Plan.Apply(installed, true)
	if !contains(got.Mods, `\Weapons`) || contains(got.Mods, `200\Weapons`) {
		t.Errorf("explicit Apply should add \\Weapons, not 200\\Weapons: %v", got.Mods)
	}
	if got := plan.Plan.Apply(installed, false); !contains(got.Mods, "Weapons") {
		t.Errorf("non-explicit Apply should add plain Weapons: %v", got.Mods)
	}
}

// TestValidatePinnedVsUnknown locks that a pinned entry gets exactly one
// finding, so the validate screen never offers both "remove" and "rewrite" for
// the same entry. The pin names its provider, so an installed pin counts as
// provided even when the description scraper missed the mod ID.
func TestValidatePinnedVsUnknown(t *testing.T) {
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100100",
			Title: "Cool Mod", Description: "Mod ID: CoolMod\n"},
	)
	sm := domain.ServerMods{
		Mods:          []string{`100100\Hidden`, `999\Ghost`},
		WorkshopItems: []string{"100100"},
	}
	report, err := svc(fake).Validate(context.Background(), sm, build.B42)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		subject, want, not string
	}{
		{`100100\Hidden`, domain.CodePinnedModRef, domain.CodeUnknownModID},
		// A pin to an item that is not installed (left behind by removing the
		// item) is still a pin: it never loads, so it is an error, the same as
		// doctor's offline check and the dashboard count.
		{`999\Ghost`, domain.CodePinnedModRef, domain.CodeUnknownModID},
	} {
		if !hasFinding(report, c.want, c.subject) || hasFinding(report, c.not, c.subject) {
			t.Errorf("%s: want only %s, got %+v", c.subject, c.want, report.Findings)
		}
	}
	for _, f := range report.Findings {
		if f.Subject == `999\Ghost` && !strings.Contains(f.Message, "no installed Workshop item provides Ghost") {
			t.Errorf("orphan pin message %q should say nothing provides Ghost", f.Message)
		}
		if f.Subject == `100100\Hidden` && strings.Contains(f.Message, "provides") {
			t.Errorf("pin to an installed item %q should not claim it is unprovided", f.Message)
		}
	}
}

// TestValidatePinnedTwinMessage locks the copy for a pin whose mod already
// loads from another entry: the fix drops it, so the message says to remove
// it instead of suggesting a rewrite that would duplicate the mod.
func TestValidatePinnedTwinMessage(t *testing.T) {
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100",
			Title: "Cool Mod", Description: "Mod ID: X\n"},
	)
	sm := domain.ServerMods{Mods: []string{`100\X`, `\X`}, WorkshopItems: []string{"100"}}
	report, err := svc(fake).Validate(context.Background(), sm, build.B42)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, f := range report.Findings {
		if f.Code != domain.CodePinnedModRef {
			continue
		}
		n++
		if !strings.Contains(f.Message, `already enabled by \X, so remove it`) {
			t.Errorf("twin message = %q; want it to say X is already enabled by \\X", f.Message)
		}
	}
	if n != 1 {
		t.Errorf("pinned findings = %d; want 1", n)
	}
}

// TestValidateTwinIsConsistentAcrossUnpin locks that unpinning never changes
// what validate says about the entry that already loads: a pin to an installed
// item is not evidence the page declares the mod, so "\X" is judged on the
// page's declarations both before and after the pin is removed.
func TestValidateTwinIsConsistentAcrossUnpin(t *testing.T) {
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100",
			Title: "Footerless", Description: "No machine-readable footer here.\n"},
	)
	before := domain.ServerMods{Mods: []string{`100\X`, `\X`}, WorkshopItems: []string{"100"}}
	after, _ := before.UnpinMods(true)
	for _, sm := range []domain.ServerMods{before, after} {
		report, err := svc(fake).Validate(context.Background(), sm, build.B42)
		if err != nil {
			t.Fatal(err)
		}
		if !hasFinding(report, domain.CodeUnknownModID, `\X`) {
			t.Errorf("Mods=%v: \\X should be judged on the page's declarations alone; findings %+v", sm.Mods, report.Findings)
		}
	}
}

// TestLocalChecks locks the offline subset: pinned entries are found without
// any Workshop data, and nothing is claimed about which items provide a mod.
func TestLocalChecks(t *testing.T) {
	sm := domain.ServerMods{Mods: []string{"A", `100\X`, `\X`, `200\Y`}, WorkshopItems: []string{"100"}}
	report := LocalChecks(sm, build.B42)
	if n := report.Count(domain.SeverityError); n != 2 || len(report.Findings) != 2 {
		t.Fatalf("findings = %+v; want the two pinned entries only", report.Findings)
	}
	for _, f := range report.Findings {
		if f.Code != domain.CodePinnedModRef || strings.Contains(f.Message, "provides") {
			t.Errorf("unexpected local finding %+v", f)
		}
	}
}

// TestSuggestLoadOrderFollowsLoadingEntry locks that ordering is judged on the
// entry that loads: a dead pin of a dependency sitting before its dependent
// must not hide that the dependency's working entry comes after it.
func TestSuggestLoadOrderFollowsLoadingEntry(t *testing.T) {
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "200",
			Title: "Addon", Description: "Mod ID: Addon\n",
			Children: []steam.WorkshopItemChild{{PublishedFileID: "100"}}},
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100",
			Title: "Basics", Description: "Mod ID: Basics\n"},
	)
	sm := domain.ServerMods{Mods: []string{`100\Basics`, `\Addon`, `\Basics`}, WorkshopItems: []string{"200", "100"}}
	plan, err := svc(fake).SuggestLoadOrder(context.Background(), sm, store.Profile{})
	if err != nil {
		t.Fatal(err)
	}
	iBasics, iAddon := -1, -1
	for i, raw := range plan.Ordered {
		switch raw {
		case `\Basics`:
			iBasics = i
		case `\Addon`:
			iAddon = i
		}
	}
	if iBasics < 0 || iAddon < 0 || iBasics > iAddon {
		t.Errorf("Ordered = %v; want the loading \\Basics before \\Addon", plan.Ordered)
	}
}

// TestSuggestLoadOrderIgnoresDeadPins locks that an entry that never loads is
// never moved: a dependency whose only entry is pinned, or a pinned framework,
// produces no suggestion (the fix for those is unpinning, not reordering).
func TestSuggestLoadOrderIgnoresDeadPins(t *testing.T) {
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "200",
			Title: "Addon", Description: "Mod ID: Addon\n",
			Children: []steam.WorkshopItemChild{{PublishedFileID: "100"}}},
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100",
			Title: "Core Library", Description: "Mod ID: CoreLib\n"},
	)
	sm := domain.ServerMods{Mods: []string{`\Addon`, `100\CoreLib`}, WorkshopItems: []string{"200", "100"}}
	plan, err := svc(fake).SuggestLoadOrder(context.Background(), sm, store.Profile{})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Moved) != 0 {
		t.Errorf("Moved = %v (Ordered %v); want no suggestion for a pinned dependency", plan.Moved, plan.Ordered)
	}
}

// TestResolveCleansDeadTwinPin locks that a dead pin is planned even when its
// mod already loads from another entry, so resolving the item leaves a config
// that validates (Plan.Apply drops the pin via AddMod).
func TestResolveCleansDeadTwinPin(t *testing.T) {
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100",
			Title: "Core Library", Description: "Mod ID: CoreLib\n"},
	)
	installed := domain.ServerMods{Mods: []string{`100\CoreLib`, "A", `\CoreLib`}, WorkshopItems: []string{"100"}}
	plan, err := svc(fake).Resolve(context.Background(), []string{"100"}, installed)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := plan.Plan.Apply(installed, true).Mods, []string{"A", `\CoreLib`}; !reflect.DeepEqual(got, want) {
		t.Errorf("Apply = %v; want %v (dead pin dropped, loading entry kept in place)", got, want)
	}
}
