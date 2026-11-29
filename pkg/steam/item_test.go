package steam

import (
	"reflect"
	"testing"
)

func TestParseScopesToOwnWorkshopID(t *testing.T) {
	tests := []struct {
		name     string
		id       string
		desc     string
		wantMods []string
		wantMaps []string
	}{
		{
			name: "advertised footer is ignored (real 3042138819 case)",
			id:   "3042138819",
			desc: "The new multiplayer true music jukebox is now available!\n" +
				"True Music Jukebox\n" +
				"https://steamcommunity.com/sharedfiles/filedetails/?id=3118990099\n" +
				"Workshop ID: 3118990099\n" +
				"Mod ID: TrueMusicJukebox\n" +
				"\n" +
				"Workshop ID: 3042138819\n" +
				"Mod ID: FunctionalAppliances2\n",
			wantMods: []string{"FunctionalAppliances2"},
			wantMaps: []string{},
		},
		{
			name: "several mod ids under the item's own workshop id are all kept",
			id:   "555",
			desc: "A bundle.\n" +
				"Workshop ID: 555\n" +
				"Mod ID: ModA\n" +
				"Mod ID: ModB\n",
			wantMods: []string{"ModA", "ModB"},
			wantMaps: []string{},
		},
		{
			name: "reversed footer (Mod ID before Workshop ID, blank between) is kept (real 3654929003 case)",
			id:   "3654929003",
			desc: "Other batch action work:\n" +
				"https://steamcommunity.com/sharedfiles/filedetails/?id=3584890848 batch recipe action\n" +
				"https://steamcommunity.com/sharedfiles/filedetails/?id=3660401764 pick everything on floor\n" +
				"\n" +
				"Mod ID: vac_mod_b42_4\n" +
				"\n" +
				"Workshop ID: 3654929003\n",
			wantMods: []string{"vac_mod_b42_4"},
			wantMaps: []string{},
		},
		{
			name: "other mods advertised only as URLs do not cause drops",
			id:   "100",
			desc: "Check out my other mods:\n" +
				"https://steamcommunity.com/sharedfiles/filedetails/?id=999\n" +
				"Mod ID: MyMod\n" +
				"Workshop ID: 100\n",
			wantMods: []string{"MyMod"},
			wantMaps: []string{},
		},
		{
			name: "a separated foreign footer block is dropped, own block kept",
			id:   "100",
			desc: "Workshop ID: 999\n" +
				"Mod ID: ForeignMod\n" +
				"Map Folder: ForeignMap\n" +
				"\n" +
				"\n" +
				"Workshop ID: 100\n" +
				"Mod ID: MyMod\n" +
				"Map Folder: MyMap\n",
			wantMods: []string{"MyMod"},
			wantMaps: []string{"MyMap"},
		},
		{
			name: "no workshop id line falls back to keeping everything",
			id:   "42",
			desc: "A simple mod.\n" +
				"Mod ID: Simple\n" +
				"Map Folder: SimpleMap\n",
			wantMods: []string{"Simple"},
			wantMaps: []string{"SimpleMap"},
		},
		{
			name: "casing variants are tolerated",
			id:   "88",
			desc: "WorkshopID: 88\n" +
				"ModID: CasedMod\n",
			wantMods: []string{"CasedMod"},
			wantMaps: []string{},
		},
		{
			name: "only a foreign workshop id present keeps everything (own id absent)",
			id:   "200",
			desc: "Check out my other mod:\n" +
				"Workshop ID: 999\n" +
				"Mod ID: OtherMod\n" +
				"Mod ID: BareMod\n",
			wantMods: []string{"OtherMod", "BareMod"},
			wantMaps: []string{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := WorkshopItem{PublishedFileID: tc.id, Description: tc.desc}
			got := w.Parse()
			if !reflect.DeepEqual(got.Mods, tc.wantMods) {
				t.Errorf("mods = %#v, want %#v", got.Mods, tc.wantMods)
			}
			if !reflect.DeepEqual(got.Maps, tc.wantMaps) {
				t.Errorf("maps = %#v, want %#v", got.Maps, tc.wantMaps)
			}
		})
	}
}

// TestParseNormalizesDeclaredModIDs locks that a Workshop page declaring its
// mod ID in Mods= form ("\X", or pinned "100100\X") yields the logical ID X.
// The raw value used to flow straight into the token writer, producing
// "\100100\X" (which the game reads as "100100X") and false "unused mod ID"
// findings, since every comparison downstream is on the logical ID.
func TestParseNormalizesDeclaredModIDs(t *testing.T) {
	item := WorkshopItem{
		PublishedFileID: "100100",
		Description: "Workshop ID: 100100\n" +
			"Mod ID: \\CoolMod\n" +
			"Mod ID: 100100\\CoolAddon\n" +
			"Mod ID: \\\\CoolExtras\n" +
			"Mod ID: CoolMod\n" + // same logical ID as "\CoolMod": listed once
			"Mod ID: 100100\\\n", // no ID after the backslash: dropped
	}
	got := item.Parse()
	if want := []string{"CoolMod", "CoolAddon", "CoolExtras"}; !reflect.DeepEqual(got.Mods, want) {
		t.Errorf("Parse().Mods = %q; want %q", got.Mods, want)
	}
}

// TestParseSplitsMultiIDLines locks that one footer line listing several mod
// IDs keeps all of them. Normalizing the whole value to "the text after the
// last backslash" would keep only the last one.
func TestParseSplitsMultiIDLines(t *testing.T) {
	item := WorkshopItem{
		PublishedFileID: "100100",
		Description: "Mod ID: \\A;\\B\n" +
			"Mod ID: C, D\n" +
			"Mod ID: 100100\\E ; 100100\\F\n",
	}
	if got, want := item.Parse().Mods, []string{"A", "B", "C", "D", "E", "F"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Parse().Mods = %q; want %q", got, want)
	}
}

// TestParseBBCodeAndCaseFooters locks the footers real Workshop pages write
// (#41, #42): keys wrapped in BBCode, in lower or upper case, with or without a
// space before the colon. Only known BBCode tags are stripped, so an ID that
// itself contains brackets survives.
func TestParseBBCodeAndCaseFooters(t *testing.T) {
	cases := []struct {
		name, id, desc string
		mods, maps     []string
	}{
		{"bold key in a list item (3733603053)", "3733603053",
			"[list]\n[*][b]Mod ID:[/b] EPR_Community\n[*][b]Workshop ID:[/b] 3733603053\n[/list]\n",
			[]string{"EPR_Community"}, nil},
		{"bold key (3739256322)", "3739256322",
			"[b]Workshop ID:[/b] 3739256322\n[b]Mod ID:[/b] RetroDashboard\n",
			[]string{"RetroDashboard"}, nil},
		{"lower case inside headings (3777350445)", "3777350445",
			"[h2] workshop id: 3777350445 [/h2]\n[h1]mod id: Studyying[/h1]\n",
			[]string{"Studyying"}, nil},
		{"upper case, space before the colon", "1", "MOD ID : Foo\nMAP FOLDER : Town\n", []string{"Foo"}, []string{"Town"}},
		{"tag right after the colon", "1", "[b]Mod ID:[/b]Foo\n", []string{"Foo"}, nil},
		{"bold value", "1", "Mod ID: [b]Foo[/b]\n", []string{"Foo"}, nil},
		{"brackets that are not BBCode stay", "1", "Mod ID: [B42]Foo\n", []string{"[B42]Foo"}, nil},
		{"url-wrapped map folder", "1", "[url=https://example.com]Map Folder:[/url] Riverside, KY\n", nil, []string{"Riverside, KY"}},
		{"an advertised footer in BBCode is still dropped", "555",
			"[b]Workshop ID:[/b] 999\n[b]Mod ID:[/b] Foreign\n\n[b]Workshop ID:[/b] 555\n[b]Mod ID:[/b] Mine\n",
			[]string{"Mine"}, nil},
		// 3629464135 writes no space after the colon; the key still starts the line.
		{"no space after the colon", "1", "Mod ID:CustomizableWeightMultiplierContinued\n", []string{"CustomizableWeightMultiplierContinued"}, nil},
		// 3424309174 starts its footer with an emoji and a dash.
		{"emoji bullet", "1", "🧬 - Mod ID: HGOEXP\n", []string{"HGOEXP"}, nil},
		{"Workshop ID before Mod ID on one line", "555", "Workshop ID: 555 | Mod ID: Mine\n", []string{"Mine"}, nil},
		{"a key inside prose is not a footer", "1", "Note: the Mod ID: field is shown in game\n", nil, nil},
		{"bulleted and plural keys", "1", "- Mod IDs: Foo; Bar\n• Map Folders: Town\n* Mod ID: Baz\n", []string{"Foo", "Bar", "Baz"}, []string{"Town"}},
		// Real footers that put several keys on one line (3624020087, 3669589584).
		{"two keys on one line", "3624020087", "modID: BetterSort42-13Patch, workshopID: 3624020087\n", []string{"BetterSort42-13Patch"}, nil},
		{"keys separated by a bar", "3669589584", "[b]Mod ID:[/b] SiegeNight | [b]Workshop ID:[/b] 3669589584\n", []string{"SiegeNight"}, nil},
		{"IDs separated by bars", "1", "[b]Mod IDs:[/b] A | B\n", []string{"A", "B"}, nil},
		{"map folder then another key", "1", "Map Folder: Riverside | Workshop ID: 1\n", nil, []string{"Riverside"}},
		{"IDs with spaces and brackets survive", "1", "Mod ID: Daisy County B42 version\nMod ID: [B42] Tatrapan\n", []string{"Daisy County B42 version", "[B42] Tatrapan"}, nil},
		// An inline Workshop ID anchors attribution like a line of its own.
		{"inline Workshop IDs attribute advertised mods", "555",
			"Mod ID: Foreign | Workshop ID: 999\nMod ID: Mine | Workshop ID: 555\n", []string{"Mine"}, nil},
		// A Workshop ID in prose is not an anchor (2169435993 is Mod Options).
		{"a Workshop ID in prose doesn't attribute", "555",
			"Requires Mod Options (Workshop ID: 2169435993) to be enabled.\nMod ID: MyMod\n\n\nWorkshop ID: 555\n", []string{"MyMod"}, nil},
		// 3695670830 shows a footer template; its placeholder ID is foreign.
		// Annotated Workshop IDs are still numbers, and still anchor.
		{"an annotated Workshop ID is not a template", "111",
			"Workshop ID: 111 (B42)\nMod ID: Foo\n\nWorkshop ID: 111.\nMod ID: Bar\n\nMod ID: Baz\nWorkshop ID: 111 / 222\n\n\n\nWorkshop ID: 999\nMod ID: Foreign\n",
			[]string{"Foo", "Bar", "Baz"}, nil},
		// A template's placeholder is no anchor, so it can't claim RealMod
		// from the item's own Workshop ID further down.
		{"a template is no anchor", "555",
			"Mod ID: RealMod\n\n[b]Workshop ID:[/b] YOUR_WORKSHOP_ID_HERE\n[b]Mod ID:[/b] YOUR_MOD_ID_HERE\n\n\n\n\n\nWorkshop ID: 555\n", []string{"RealMod"}, nil},
		// A digit-free Workshop ID on the only footer is the item's own.
		{"a lone footer with no Workshop ID yet", "555", "Workshop ID: TBA\nMod ID: MyMod\n", []string{"MyMod"}, nil},
		{"a Workshop link anchors by its id", "2169435993",
			"Workshop ID: https://steamcommunity.com/sharedfiles/filedetails/?id=2169435993\nMod ID: ModOptions\n\n\n\nWorkshop ID: 999\nMod ID: Foreign\n",
			[]string{"ModOptions"}, nil},
		{"a template footer is not the item's, even with no own anchor", "555",
			"Mod ID: RealMod\n\nTemplate:\n[b]Workshop ID:[/b] YOUR_WORKSHOP_ID_HERE\n[b]Mod ID:[/b] YOUR_MOD_ID_HERE\n[b]Map Folder:[/b] YOUR_MAP_FOLDER_HERE\n", []string{"RealMod"}, nil},
		{"a lone unfilled template names nothing", "555",
			"[b]Workshop ID:[/b] YOUR_WORKSHOP_ID_HERE\n[b]Mod ID:[/b] YOUR_MOD_ID_HERE\n", nil, nil},
		{"a template right below the real footer", "555",
			"Workshop ID: 555\nMod ID: Mine\n[b]Workshop ID:[/b] YOUR_WORKSHOP_ID_HERE\n[b]Mod ID:[/b] <your mod id>\n", []string{"Mine"}, nil},
		{"a Workshop ID given as a BBCode link", "555",
			"Workshop ID: [url=https://steamcommunity.com/sharedfiles/filedetails/?id=555]here[/url]\nMod ID: Mine\n\n\n\nWorkshop ID: 999\nMod ID: Foreign\n", []string{"Mine"}, nil},
		{"a real ID that merely starts with Your", "555", "Mod ID: Your_Base\n", []string{"Your_Base"}, nil},
		{"a template footer is not the item's", "3695670830",
			"Workshop ID: 3695670830\nMod ID: RealMod\n\n\n\nTemplate:\n[b]Workshop ID:[/b] YOUR_WORKSHOP_ID_HERE\n[b]Mod ID:[/b] YOUR_MOD_ID_HERE\n", []string{"RealMod"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := (&WorkshopItem{PublishedFileID: c.id, Description: c.desc}).Parse()
			if len(got.Mods) != len(c.mods) || (len(c.mods) > 0 && !reflect.DeepEqual(got.Mods, c.mods)) {
				t.Errorf("Mods = %q; want %q", got.Mods, c.mods)
			}
			if len(got.Maps) != len(c.maps) || (len(c.maps) > 0 && !reflect.DeepEqual(got.Maps, c.maps)) {
				t.Errorf("Maps = %q; want %q", got.Maps, c.maps)
			}
		})
	}
}

// folders builds one LocalMod per ID, each declaring only itself.
func folders(ids ...string) []LocalMod {
	var out []LocalMod
	for _, id := range ids {
		out = append(out, LocalMod{ID: id, Declared: []string{id}})
	}
	return out
}

// TestParsePrefersModInfo locks how mod IDs read from disk combine with the
// page: the game loads by mod.info, so those IDs win (a page typo or a page
// with no footer no longer matters); mod folders the page doesn't name, when
// it names others, are optional extras that are not enabled by default. A
// folder counts as named when the page uses any ID its mod.info files declare.
func TestParsePrefersModInfo(t *testing.T) {
	cases := []struct {
		name             string
		desc             string
		local            []LocalMod
		checked          bool
		mods, def, extra []string
		alt              []string
		fromModInfo      bool
	}{
		{"page only", "Mod ID: A\n", nil, false, []string{"A"}, []string{"A"}, nil, nil, false},
		{"folder consulted, item not downloaded", "Mod ID: A\n", nil, true, []string{"A"}, []string{"A"}, nil, nil, false},
		{"no footer, mod.info has it", "Just prose.\n", folders("A"), true, []string{"A"}, []string{"A"}, nil, nil, true},
		{"page typo, mod.info wins", "Mod ID: Aa\n", folders("A"), true, []string{"A"}, []string{"A"}, nil, nil, true},
		{"extras the page doesn't name are optional", "Mod ID: A\n", folders("A", "A_test"), true, []string{"A", "A_test"}, []string{"A"}, []string{"A_test"}, nil, true},
		{"page names none: everything on disk is default", "Prose.\n", folders("A", "B"), true, []string{"A", "B"}, []string{"A", "B"}, nil, nil, true},
		// More Traits (1299328280): Build 42 mod.info says "1299328280/ToadTraits",
		// the page says "ToadTraits".
		{"page names the mod without the workshop/ prefix", "Mod ID: ToadTraits\n",
			folders("1299328280/ToadTraits", "1299328280/ToadTraitsDisablePrepared"), true,
			[]string{"1299328280/ToadTraits", "1299328280/ToadTraitsDisablePrepared"},
			[]string{"1299328280/ToadTraits"}, []string{"1299328280/ToadTraitsDisablePrepared"}, nil, true},
		{"page names the mod in another case", "Mod ID: main\n", folders("Main", "Main_test"), true,
			[]string{"Main", "Main_test"}, []string{"Main"}, []string{"Main_test"}, nil, true},
		// Boots Expanded (2850935956) on Build 41: the page lists only the
		// Build 42 IDs, but each folder's Build 42 file declares them, so the
		// folders count as named and the base mod is not an "extra".
		{"page names another build's ID of the same folder", "Mod ID: SM4BootsExpandedB42\nMod ID: SM4BootsExpandedFlatshoes\n",
			[]LocalMod{
				{ID: "SM4BootsExpanded", Declared: []string{"SM4BootsExpanded", "SM4BootsExpandedB42"}},
				{ID: "SM4BootsExpandedFlatshoes", Declared: []string{"SM4BootsExpandedFlatshoes"}},
			}, true,
			[]string{"SM4BootsExpanded", "SM4BootsExpandedFlatshoes"}, []string{"SM4BootsExpanded", "SM4BootsExpandedFlatshoes"}, nil, nil, true},
		// MoodleFramework (2859296947) with no build set: Build 42 reads
		// MoodleFrameworkOBSOLETE, Build 41 MoodleFramework, and the page names
		// the latter. Both are provided; the page's one is added by default.
		{"unknown build: the page picks between the builds' IDs", "Mod ID: MoodleFramework\n",
			[]LocalMod{{ID: "MoodleFrameworkOBSOLETE", AltID: "MoodleFramework", Declared: []string{"MoodleFramework", "MoodleFrameworkOBSOLETE"}}}, true,
			[]string{"MoodleFramework", "MoodleFrameworkOBSOLETE"}, []string{"MoodleFramework"}, nil, []string{"MoodleFrameworkOBSOLETE"}, true},
		// Hot Brass (3610677934): folders sort add-ons before the framework,
		// but Mods= is load order, so the page's order wins.
		{"page order beats folder order", "Mod ID: HBVCEFb42\nMod ID: HBAmmoCraft\nMod ID: HBTacReload\n",
			folders("HBAmmoCraft", "HBTacReload", "HBVCEFb42"), true,
			[]string{"HBVCEFb42", "HBAmmoCraft", "HBTacReload"}, []string{"HBVCEFb42", "HBAmmoCraft", "HBTacReload"}, nil, nil, true},
		// Dynamic Trading (3635333613): its body mentions DynamicTrading before
		// the footer lists the library first; the mods' own require= decides.
		{"an item's own requirements load first", "Use [b]Mod ID:[/b] DynamicTrading to...\nMod ID: DynamicTradingCommon\nMod ID: DynamicTrading\nMod ID: DynamicTradingV2\n",
			[]LocalMod{
				{ID: "DynamicTrading", Declared: []string{"DynamicTrading"}, Requires: []string{"DynamicTradingCommon"}},
				{ID: "DynamicTradingCommon", Declared: []string{"DynamicTradingCommon"}},
				{ID: "DynamicTradingV2", Declared: []string{"DynamicTradingV2"}, Requires: []string{"DynamicTradingCommon"}},
			}, true,
			[]string{"DynamicTradingCommon", "DynamicTrading", "DynamicTradingV2"}, []string{"DynamicTradingCommon", "DynamicTrading", "DynamicTradingV2"}, nil, nil, true},
		{"only a numeric workshop prefix is ignored when matching", "Mod ID: Core\n",
			folders("MyStuff/Core", "Core2"), true,
			[]string{"MyStuff/Core", "Core2"}, []string{"MyStuff/Core", "Core2"}, nil, nil, true},
		// An ID one folder only offers as the other build's can be another
		// folder's own default; it stays a default then.
		{"an alternate never hides a sibling's default", "Prose.\n",
			[]LocalMod{{ID: "New", AltID: "Old", Declared: []string{"Old", "New"}}, {ID: "Old", Declared: []string{"Old"}}}, true,
			[]string{"New", "Old"}, []string{"New", "Old"}, nil, nil, true},
		{"unknown build, page names neither: Build 42's ID by default", "Prose.\n",
			[]LocalMod{{ID: "New", AltID: "Old", Declared: []string{"Old", "New"}}}, true,
			[]string{"New", "Old"}, []string{"New"}, nil, []string{"Old"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			item := WorkshopItem{PublishedFileID: "1", Description: c.desc, LocalMods: c.local, LocalChecked: c.checked}
			p := item.Parse()
			if !reflect.DeepEqual(p.Mods, c.mods) || p.FromModInfo != c.fromModInfo {
				t.Errorf("Mods = %q (fromModInfo %v); want %q (%v)", p.Mods, p.FromModInfo, c.mods, c.fromModInfo)
			}
			if got := p.DefaultMods(); !reflect.DeepEqual(got, c.def) {
				t.Errorf("DefaultMods = %q; want %q", got, c.def)
			}
			if !reflect.DeepEqual(p.Optional, c.extra) {
				t.Errorf("Optional = %q; want %q", p.Optional, c.extra)
			}
			if !reflect.DeepEqual(p.Alternates, c.alt) {
				t.Errorf("Alternates = %q; want %q", p.Alternates, c.alt)
			}
		})
	}
}

// TestKnownModIDs locks that removing an item finds every form it may be
// enabled as: the page's ID, and every mod.info's (other build, older folder).
func TestKnownModIDs(t *testing.T) {
	w := WorkshopItem{PublishedFileID: "100", Description: "Mod ID: Wallpapers\n", LocalMods: []LocalMod{
		{ID: "WallpapersB42", Declared: []string{"Wallpapers", "WallpapersB42", "100/WallpapersOld"}},
	}}
	if p := w.Parse(); !reflect.DeepEqual(p.Page, []string{"Wallpapers"}) || !reflect.DeepEqual(p.Mods, []string{"WallpapersB42"}) {
		t.Errorf("Parse = Mods %v, Page %v", p.Mods, p.Page)
	}
	if got, want := w.KnownModIDs(), []string{"WallpapersB42", "Wallpapers", "100/WallpapersOld"}; !reflect.DeepEqual(got, want) {
		t.Errorf("KnownModIDs = %v; want %v", got, want)
	}
}
