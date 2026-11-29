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

// writeContent lays out a Workshop content folder: for each item, one Build 42
// mod folder per mod ID (<root>/<item>/mods/<id>/42/mod.info).
func writeContent(t *testing.T, root string, items map[string][]string) {
	t.Helper()
	for item, ids := range items {
		for _, id := range ids {
			dir := filepath.Join(root, item, "mods", id, "42")
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "mod.info"), []byte("name="+id+"\nid="+id+"\n"), 0644); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// TestValidateReadsModInfo is #41/#42 end to end: an item whose page has no
// usable footer is judged by its mod.info, so its enabled mod is neither
// "unknown" nor its item "declares no Mod ID"; an item that is not downloaded
// says so, and a mod nobody declares points at the item that might provide it.
func TestValidateReadsModInfo(t *testing.T) {
	root := t.TempDir()
	writeContent(t, root, map[string][]string{"100": {"Hidden"}})
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100",
			Title: "Footerless", Description: "Right click to wear clothes.\n"},
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "200",
			Title: "Not Downloaded", Description: "Prose only.\n"},
	)
	s := svc(fake)
	s.ContentPath = root
	sm := domain.ServerMods{Mods: []string{`\Hidden`, `\Mystery`}, WorkshopItems: []string{"100", "200"}}
	report, err := s.Validate(context.Background(), sm, build.B42)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range report.Findings {
		switch {
		case f.Subject == `\Hidden`:
			t.Errorf("\\Hidden is in item 100's mod.info, yet: %s", f.Message)
		case f.Code == domain.CodeNoModID && f.Subject == "100":
			t.Errorf("item 100 has a mod.info, yet: %s", f.Message)
		case f.Code == domain.CodeNoModID && f.Subject == "200" && !strings.Contains(f.Message, "isn't downloaded in the Workshop content folder"):
			t.Errorf("no-mod-id for an item that is not downloaded = %q", f.Message)
		case f.Code == domain.CodeUnknownModID && f.Subject == `\Mystery` && !strings.Contains(f.Message, "it may come from Not Downloaded, which declares no Mod ID"):
			t.Errorf("unknown-mod-id = %q; want it to name the item that might provide it", f.Message)
		}
	}
	if !hasFinding(report, domain.CodeUnknownModID, `\Mystery`) || !hasFinding(report, domain.CodeNoModID, "200") {
		t.Errorf("findings = %+v; want unknown \\\\Mystery and no-mod-id for 200", report.Findings)
	}
}

// TestValidateNoModIDSuggestsContentFolder locks the remedy in the finding
// itself when no content folder is set.
func TestValidateNoModIDSuggestsContentFolder(t *testing.T) {
	fake := steamtest.New(steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100",
		Title: "Footerless", Description: "Prose only.\n"})
	for _, root := range []string{"", filepath.Join(t.TempDir(), "mistyped")} {
		s := svc(fake)
		s.ContentPath = root // a folder that doesn't exist counts as unset
		report, err := s.Validate(context.Background(), domain.ServerMods{WorkshopItems: []string{"100"}}, build.B42)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, f := range report.Findings {
			if f.Code != domain.CodeNoModID {
				continue
			}
			n++
			if want := map[bool]string{true: "set the server's Workshop content folder", false: "the Workshop content folder isn't available"}[root == ""]; !strings.Contains(f.Message, want) {
				t.Errorf("root %q: no-mod-id = %q; want %q", root, f.Message, want)
			}
		}
		if n != 1 {
			t.Errorf("root %q: %d no-mod-id findings; want 1 (%+v)", root, n, report.Findings)
		}
		// A configured folder that is gone gets a finding of its own.
		if got := hasFinding(report, domain.CodeContentFolder, root); got != (root != "") {
			t.Errorf("root %q: content-folder finding = %v; want %v", root, got, root != "")
		}
	}
}

// TestValidateDownloadedButUnloadable locks the case the game skips silently:
// the item is downloaded, but nothing in it is a mod.info this build's loader
// reads (a Build 41-only mod on a Build 42 server).
func TestValidateDownloadedButUnloadable(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "100", "mods", "OldMod")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mod.info"), []byte("id=OldMod\n"), 0644); err != nil {
		t.Fatal(err)
	}
	fake := steamtest.New(steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100",
		Title: "Old Mod", Description: "Mod ID: OldMod\n"})
	s := svc(fake)
	s.ContentPath = root
	report, err := s.Validate(context.Background(), domain.ServerMods{Mods: []string{`\OldMod`}, WorkshopItems: []string{"100"}}, build.B42)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range report.Findings {
		if f.Code == domain.CodeBuildCompat && f.Subject == "100" && strings.Contains(f.Message, "only has a Build 41 mod.info") {
			found = true
		}
	}
	if !found {
		t.Errorf("findings = %+v; want a warning that Old Mod only has a Build 41 mod.info", report.Findings)
	}
	// On Build 41 the same download loads fine.
	if report, _ = s.Validate(context.Background(), domain.ServerMods{Mods: []string{"OldMod"}, WorkshopItems: []string{"100"}}, build.B41); hasFinding(report, domain.CodeBuildCompat, "100") {
		t.Errorf("Build 41 findings = %+v; want no build warning", report.Findings)
	}
}

// TestValidateNearMatchHint locks the hint for an enabled ID that differs from
// a declared one only by a "workshop/" prefix or case (More Traits declares
// "1299328280/ToadTraits" in its Build 42 mod.info; its page says ToadTraits).
func TestValidateNearMatchHint(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "1299328280", "mods", "ToadTraits", "42")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mod.info"), []byte("id=1299328280/ToadTraits\n"), 0644); err != nil {
		t.Fatal(err)
	}
	fake := steamtest.New(steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "1299328280",
		Title: "More Traits", Description: "Mod ID: ToadTraits\n"})
	s := svc(fake)
	s.ContentPath = root
	report, err := s.Validate(context.Background(), domain.ServerMods{Mods: []string{`\ToadTraits`}, WorkshopItems: []string{"1299328280"}}, build.B42)
	if err != nil {
		t.Fatal(err)
	}
	want := `Mods= entry \ToadTraits should be \1299328280/ToadTraits: More Traits declares it as 1299328280/ToadTraits in its mod.info`
	for _, f := range report.Findings {
		if f.Code == domain.CodeUnknownModID && !strings.Contains(f.Message, want) {
			t.Errorf("unknown-mod-id = %q; want the hint %q", f.Message, want)
		}
	}
	if !hasFinding(report, domain.CodeUnknownModID, `\ToadTraits`) {
		t.Errorf("findings = %+v; want \\ToadTraits flagged", report.Findings)
	}
	for _, f := range report.Findings {
		if f.Code == domain.CodeUnknownModID && f.Replacement != `\1299328280/ToadTraits` {
			t.Errorf("Replacement = %q; want \\1299328280/ToadTraits", f.Replacement)
		}
	}
	// The rewrite also enables 1299328280/ToadTraits, so no second finding.
	if hasFinding(report, domain.CodeUnusedModID, "1299328280/ToadTraits") {
		t.Errorf("findings = %+v; want no separate not-enabled finding", report.Findings)
	}
}

// TestResolveAndDetailsUseModInfo locks the add side: resolving an item adds
// the mods its page names (optional extras found only on disk stay off), and
// Details hands the TUI items whose Parse already knows the disk IDs, without
// changing what the Steam client caches.
func TestResolveAndDetailsUseModInfo(t *testing.T) {
	root := t.TempDir()
	writeContent(t, root, map[string][]string{"100": {"Main", "Main_test"}, "300": {"OnlyOnDisk"}})
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100",
			Title: "With extras", Description: "Mod ID: Main\n"},
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "300",
			Title: "Footerless", Description: "Prose.\n"},
	)
	s := svc(fake)
	s.ContentPath, s.Build = root, build.B42
	plan, err := s.Resolve(context.Background(), []string{"100", "300"}, domain.ServerMods{})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(plan.AddMods)
	if want := []string{"Main", "OnlyOnDisk"}; !reflect.DeepEqual(plan.AddMods, want) {
		t.Errorf("AddMods = %v; want %v (Main_test is an optional extra)", plan.AddMods, want)
	}
	if len(plan.NoModID) != 0 {
		t.Errorf("NoModID = %v; want none (300 has a mod.info)", plan.NoModID)
	}

	items, _, err := s.Details(context.Background(), []string{"300"})
	if err != nil || len(items) != 1 {
		t.Fatalf("Details = %v, %v", items, err)
	}
	if p := items[0].Parse(); !reflect.DeepEqual(p.Mods, []string{"OnlyOnDisk"}) || !p.FromModInfo {
		t.Errorf("Details item Parse = %+v; want OnlyOnDisk from mod.info", p)
	}
	s.ContentPath = ""
	items, _, _ = s.Details(context.Background(), []string{"300"})
	if items[0].LocalChecked || len(items[0].LocalMods) != 0 {
		t.Errorf("without a content folder the item must come back untouched, got %+v", items[0])
	}
}

// TestValidateNearMatchFromPageOnly locks that a page spelling alone never
// tells the user to change or remove a working ID: pages are a convention (a
// page may list Build 42's IDs for a mod a Build 41 server loads by another).
// It becomes a note whose fix is reading mod.info, and the page's spelling
// gets no "not enabled" finding of its own.
func TestValidateNearMatchFromPageOnly(t *testing.T) {
	fake := steamtest.New(steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "1299328280",
		Title: "More Traits", Description: "Mod ID: 1299328280/ToadTraits\n"})
	report, err := svc(fake).Validate(context.Background(), domain.ServerMods{Mods: []string{"ToadTraits"}, WorkshopItems: []string{"1299328280"}}, build.B41)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Findings) != 1 {
		t.Fatalf("findings = %+v; want only the spelling note", report.Findings)
	}
	f := report.Findings[0]
	if f.Code != domain.CodeIDSpelling || f.Severity != domain.SeverityInfo || f.Replacement != "" ||
		!strings.Contains(f.Message, "More Traits spells it 1299328280/ToadTraits on its Workshop page") ||
		!strings.Contains(f.Message, "set the server's Workshop content folder") {
		t.Errorf("finding = %+v; want an info note pointing at the content folder", f)
	}
}

// TestValidateUnknownBuildAcceptsBothIDs is MoodleFramework (2859296947) with
// no build set: Build 42 reads MoodleFrameworkOBSOLETE, Build 41
// MoodleFramework, and a working Build 41 config must not get false warnings.
func TestValidateUnknownBuildAcceptsBothIDs(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "2859296947", "mods", "MoodleFramework")
	if err := os.MkdirAll(filepath.Join(dir, "42.0"), 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "mod.info"), []byte("id=MoodleFramework\n"), 0644)
	_ = os.WriteFile(filepath.Join(dir, "42.0", "mod.info"), []byte("id=MoodleFrameworkOBSOLETE\n"), 0644)
	fake := steamtest.New(steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "2859296947",
		Title: "MoodleFramework", Description: "Mod ID: MoodleFramework\n"})
	s := svc(fake)
	s.ContentPath = root
	report, err := s.Validate(context.Background(), domain.ServerMods{Mods: []string{"MoodleFramework"}, WorkshopItems: []string{"2859296947"}}, build.Unknown)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Findings) != 0 {
		t.Errorf("findings = %+v; want none (either build's ID is fine when the build is unknown)", report.Findings)
	}
}

func writeModInfo(t *testing.T, path, id string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("id="+id+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
}

// TestValidateRewritesOtherFormsInPlace covers IDs an item really ships but
// the server doesn't load under: Stab Bunker (3662265843) declares StabBunker
// in common/ while Build 42 reads 42/ (idStabBunker), and pzmod 3.x could have
// written BBCode junk such as "[b]EatSmart[/b]". Both get a rewrite in place,
// never a removal, and no second "not enabled" finding.
func TestValidateRewritesOtherFormsInPlace(t *testing.T) {
	root := t.TempDir()
	writeModInfo(t, filepath.Join(root, "3662265843", "mods", "Stab Bunker", "42", "mod.info"), "idStabBunker")
	writeModInfo(t, filepath.Join(root, "3662265843", "mods", "Stab Bunker", "common", "mod.info"), "StabBunker")
	writeModInfo(t, filepath.Join(root, "200", "mods", "EatSmart", "42", "mod.info"), "EatSmart")
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "3662265843",
			Title: "Stab Bunker", Description: "Mod ID: idStabBunker\nMod ID: StabBunker\n"},
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "200",
			Title: "Eat Smart", Description: "[b]Mod ID:[/b] EatSmart\n"},
	)
	s := svc(fake)
	s.ContentPath = root
	sm := domain.ServerMods{Mods: []string{`\StabBunker`, `\[b]EatSmart[/b]`}, WorkshopItems: []string{"3662265843", "200"}}
	report, err := s.Validate(context.Background(), sm, build.B42)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{`\StabBunker`: `\idStabBunker`, `\[b]EatSmart[/b]`: `\EatSmart`}
	got := map[string]string{}
	for _, f := range report.Findings {
		switch f.Code {
		case domain.CodeUnknownModID:
			got[f.Subject] = f.Replacement
		case domain.CodeUnusedModID:
			t.Errorf("unexpected second finding: %s", f.Message)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("replacements = %v; want %v (findings %+v)", got, want, report.Findings)
	}
}

// TestValidateOneBuildWarningPerItem locks that an item tagged only "Build
// 41" whose download only has a Build 41 mod.info gets one warning, the
// precise one, not also the tag-based one.
func TestValidateOneBuildWarningPerItem(t *testing.T) {
	root := t.TempDir()
	writeModInfo(t, filepath.Join(root, "100", "mods", "Old", "mod.info"), "Old")
	fake := steamtest.New(steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100",
		Title: "Old Mod", Description: "Mod ID: Old\n", Tags: []steam.WorkshopTag{{Tag: "Build 41"}}})
	s := svc(fake)
	s.ContentPath = root
	report, err := s.Validate(context.Background(), domain.ServerMods{Mods: []string{`\Old`}, WorkshopItems: []string{"100"}}, build.B42)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, f := range report.Findings {
		if f.Code == domain.CodeBuildCompat {
			n++
		}
	}
	if n != 1 {
		t.Errorf("build-compat findings = %d; want 1 (%+v)", n, report.Findings)
	}
}

// TestValidateAlternatesDoNotClash locks that, with no build set, the other
// build's ID of one item doesn't clash with another item that declares it.
func TestValidateAlternatesDoNotClash(t *testing.T) {
	root := t.TempDir()
	writeModInfo(t, filepath.Join(root, "100", "mods", "MF", "mod.info"), "MoodleFramework")
	writeModInfo(t, filepath.Join(root, "100", "mods", "MF", "42.0", "mod.info"), "MoodleFrameworkOBSOLETE")
	writeModInfo(t, filepath.Join(root, "200", "mods", "MF2", "42", "mod.info"), "MoodleFramework")
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100", Title: "MF B41", Description: "Prose.\n"},
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "200", Title: "MF B42", Description: "Prose.\n"},
	)
	s := svc(fake)
	s.ContentPath = root
	report, err := s.Validate(context.Background(), domain.ServerMods{Mods: []string{"MoodleFramework"}, WorkshopItems: []string{"100", "200"}}, build.Unknown)
	if err != nil {
		t.Fatal(err)
	}
	if hasFinding(report, domain.CodeModIDClash, "MoodleFramework") {
		t.Errorf("findings = %+v; want no clash: item 100's MoodleFramework is only its Build 41 alternate", report.Findings)
	}
}

// TestValidateBuildAwareness covers what reviewers found on real items:
// with no build set a folder counts as enabled through either build's ID;
// items that load nothing on the build never feed clashes or "not enabled";
// two items only clash when they load an ID on a build they share; and an ID
// only found in older version folders gets a rewrite that says so.
func TestValidateBuildAwareness(t *testing.T) {
	root := t.TempDir()
	// More Traits (1299328280): B41 file ToadTraits, B42 file 1299328280/ToadTraits.
	writeModInfo(t, filepath.Join(root, "1299328280", "mods", "ToadTraits", "mod.info"), "ToadTraits")
	writeModInfo(t, filepath.Join(root, "1299328280", "mods", "ToadTraits", "42", "mod.info"), "1299328280/ToadTraits")
	// TchernoLib: a B41-only item and its B42 version.
	writeModInfo(t, filepath.Join(root, "2986578314", "mods", "TchernoLib", "mod.info"), "TchernoLib")
	writeModInfo(t, filepath.Join(root, "3389605231", "mods", "TchernoLib", "42", "mod.info"), "TchernoLib")
	// MoodleFramework pair: B41 item (42.0 says OBSOLETE) and the B42 item.
	writeModInfo(t, filepath.Join(root, "2859296947", "mods", "MoodleFramework", "mod.info"), "MoodleFramework")
	writeModInfo(t, filepath.Join(root, "2859296947", "mods", "MoodleFramework", "42.0", "mod.info"), "MoodleFrameworkOBSOLETE")
	writeModInfo(t, filepath.Join(root, "3396446795", "mods", "MoodleFramework", "42", "mod.info"), "MoodleFramework")
	// Firearms (2256623447): workshop-prefixed ID up to 42.15, plain from 42.16.
	writeModInfo(t, filepath.Join(root, "2256623447", "mods", "firearmmod", "42.15", "mod.info"), "2256623447/firearmmod")
	writeModInfo(t, filepath.Join(root, "2256623447", "mods", "firearmmod", "42.16", "mod.info"), "firearmmod")
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "1299328280", Title: "More Traits", Description: "Mod ID: 1299328280/ToadTraits\n"},
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "2986578314", Title: "TchernoLib B41", Description: "Mod ID: TchernoLib\n"},
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "3389605231", Title: "TchernoLib", Description: "Mod ID: TchernoLib\n"},
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "2859296947", Title: "Moodle Framework B41", Description: "Mod ID: MoodleFramework\n"},
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "3396446795", Title: "Moodle Framework", Description: "Mod ID: MoodleFramework\n"},
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "2256623447", Title: "Firearms", Description: "Prose.\n"},
	)
	s := svc(fake)
	s.ContentPath = root
	validate := func(b build.Build, mods []string, items ...string) domain.Report {
		t.Helper()
		r, err := s.Validate(context.Background(), domain.ServerMods{Mods: mods, WorkshopItems: items}, b)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	if r := validate(build.Unknown, []string{"ToadTraits"}, "1299328280"); len(r.Findings) != 0 {
		t.Errorf("no build, Mods=ToadTraits: findings %+v; want none (the folder's Build 41 ID is enabled)", r.Findings)
	}

	r := validate(build.B42, []string{`\TchernoLib`}, "2986578314", "3389605231")
	if hasFinding(r, domain.CodeModIDClash, "TchernoLib") || hasFinding(r, domain.CodeUnusedModID, "TchernoLib") {
		t.Errorf("B42 with a B41-only TchernoLib: findings %+v; want no clash and nothing to enable", r.Findings)
	}
	if !hasFinding(r, domain.CodeBuildCompat, "2986578314") {
		t.Errorf("B42 with a B41-only TchernoLib: findings %+v; want its build warning", r.Findings)
	}
	if r := validate(build.B42, nil, "2986578314"); hasFinding(r, domain.CodeUnusedModID, "TchernoLib") {
		t.Errorf("lone B41-only item: findings %+v; want no offer to enable a mod that can't load", r.Findings)
	}

	if r := validate(build.Unknown, []string{"MoodleFramework"}, "2859296947", "3396446795"); hasFinding(r, domain.CodeModIDClash, "MoodleFramework") {
		t.Errorf("no build, MoodleFramework pair: findings %+v; want no clash (one loads it on B41, the other on B42)", r.Findings)
	}

	r = validate(build.B42, []string{`\2256623447/firearmmod`}, "2256623447")
	var got domain.Finding
	for _, f := range r.Findings {
		if f.Code == domain.CodeUnknownModID {
			got = f
		}
	}
	if got.Replacement != `\firearmmod` || !strings.Contains(got.Message, "from its 42.16 folder") || !strings.Contains(got.Message, "on an up-to-date server") {
		t.Errorf("Firearms older-folder ID: %+v; want a rewrite to \\\\firearmmod that names the 42.16 folder", got)
	}
}

// TestValidateOtherBuildOnlyFolder locks the copy for an ID a mixed item ships
// only for the other build (Hot Brass on Build 41): the item does declare it,
// so "not provided by any workshop item" would be false.
func TestValidateOtherBuildOnlyFolder(t *testing.T) {
	root := t.TempDir()
	writeModInfo(t, filepath.Join(root, "3610677934", "mods", "HBVCEF", "mod.info"), "zHBVCEF")
	writeModInfo(t, filepath.Join(root, "3610677934", "mods", "HBVCEF", "42", "mod.info"), "HBVCEFb42")
	writeModInfo(t, filepath.Join(root, "3610677934", "mods", "HBTacReload", "42", "mod.info"), "HBTacReload")
	fake := steamtest.New(steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "3610677934",
		Title: "Hot Brass", Description: "Mod ID: HBVCEFb42\nMod ID: HBTacReload\n"})
	s := svc(fake)
	s.ContentPath = root
	report, err := s.Validate(context.Background(), domain.ServerMods{Mods: []string{"zHBVCEF", "HBTacReload"}, WorkshopItems: []string{"3610677934"}}, build.B41)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range report.Findings {
		if f.Code == domain.CodeUnknownModID && f.Subject == "HBTacReload" {
			found = true
			if !strings.Contains(f.Message, "Hot Brass only ships it for Build 42, so this server won't load it") {
				t.Errorf("message = %q", f.Message)
			}
		}
	}
	if !found {
		t.Errorf("findings = %+v; want HBTacReload flagged", report.Findings)
	}
}

// TestValidateTwinsAndOutdatedDownloads locks two copies: an entry whose
// rewrite target is already enabled "can go" (the fix drops it), and an ID
// the page names but the download lacks says so instead of "not provided".
func TestValidateTwinsAndOutdatedDownloads(t *testing.T) {
	root := t.TempDir()
	writeModInfo(t, filepath.Join(root, "100", "mods", "Wallpapers", "mod.info"), "Wallpapers")
	writeModInfo(t, filepath.Join(root, "100", "mods", "Wallpapers", "42", "mod.info"), "WallpapersB42")
	writeModInfo(t, filepath.Join(root, "200", "mods", "Grapeseed", "42", "mod.info"), "42Grapeseed")
	fake := steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100", Title: "Wallpapers", Description: "Mod ID: Wallpapers\n"},
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "200", Title: "Grapeseed", Description: "Mod ID: 41Grapeseed\nMod ID: 42Grapeseed\n"},
	)
	s := svc(fake)
	s.ContentPath = root
	report, err := s.Validate(context.Background(), domain.ServerMods{
		Mods: []string{`\Wallpapers`, `\WallpapersB42`, `\41Grapeseed`, `\42Grapeseed`}, WorkshopItems: []string{"100", "200"}}, build.B42)
	if err != nil {
		t.Fatal(err)
	}
	byEntry := map[string]domain.Finding{}
	for _, f := range report.Findings {
		if f.Code == domain.CodeUnknownModID {
			byEntry[f.Subject] = f
		}
	}
	if f := byEntry[`\Wallpapers`]; f.Replacement != `\WallpapersB42` || !strings.Contains(f.Message, "can go: Wallpapers loads it as WallpapersB42, which is already enabled") {
		t.Errorf("twin entry: %+v", f)
	}
	if f := byEntry[`\41Grapeseed`]; f.Replacement != "" || !strings.Contains(f.Message, "Grapeseed's Workshop page lists it, but none of its downloaded mod.info files declare it") {
		t.Errorf("page-only ID: %+v", f)
	}
	if len(byEntry) != 2 {
		t.Errorf("unknown findings = %+v; want exactly the two above", byEntry)
	}
}
