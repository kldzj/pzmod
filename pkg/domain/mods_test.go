package domain

import (
	"reflect"
	"testing"
)

func TestDedupe(t *testing.T) {
	got := Dedupe([]string{"a", "", "b", "a", "c", "b", ""})
	want := []string{"a", "b", "c"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Dedupe = %v; want %v", got, want)
	}
}

func TestAddRemove(t *testing.T) {
	s := ServerMods{Mods: []string{"a"}}
	s2 := s.AddMod("b").AddMod("a") // "a" already present
	if !reflect.DeepEqual(s2.Mods, []string{"a", "b"}) {
		t.Errorf("AddMod = %v", s2.Mods)
	}
	s3 := s2.RemoveMod("a")
	if !reflect.DeepEqual(s3.Mods, []string{"b"}) {
		t.Errorf("RemoveMod = %v", s3.Mods)
	}
}

func TestCloneNoAlias(t *testing.T) {
	s := ServerMods{Mods: []string{"a", "b"}}
	c := s.Clone()
	c.Mods[0] = "x"
	if s.Mods[0] != "a" {
		t.Error("Clone aliases the original slice")
	}
}

func TestAddMapBaseLast(t *testing.T) {
	cases := []struct {
		name     string
		start    ServerMods
		add      string
		wantMaps []string
	}{
		{
			name:     "custom after base goes before base",
			start:    ServerMods{Maps: []string{"Muldraugh, KY"}},
			add:      "Basements",
			wantMaps: []string{"Basements", "Muldraugh, KY"},
		},
		{
			name:     "empty list adds custom",
			start:    ServerMods{},
			add:      "Basements",
			wantMaps: []string{"Basements"},
		},
		{
			name:     "existing custom and base, add another custom before base",
			start:    ServerMods{Maps: []string{"Basements", "Muldraugh, KY"}},
			add:      "Riverside",
			wantMaps: []string{"Basements", "Riverside", "Muldraugh, KY"},
		},
		{
			name:     "adding a base map appends at end",
			start:    ServerMods{Maps: []string{"Basements"}},
			add:      "West Point, KY",
			wantMaps: []string{"Basements", "West Point, KY"},
		},
		{
			name:     "duplicate custom leaves maps unchanged",
			start:    ServerMods{Maps: []string{"Basements", "Muldraugh, KY"}},
			add:      "Basements",
			wantMaps: []string{"Basements", "Muldraugh, KY"},
		},
		{
			name:     "multiple bases, custom inserted before first base",
			start:    ServerMods{Maps: []string{"Muldraugh, KY", "Riverside, KY"}},
			add:      "Custom",
			wantMaps: []string{"Custom", "Muldraugh, KY", "Riverside, KY"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.start.AddMap(tc.add)
			if !reflect.DeepEqual(got.Maps, tc.wantMaps) {
				t.Errorf("AddMap(%q): got %v; want %v", tc.add, got.Maps, tc.wantMaps)
			}
		})
	}
}

func TestAddIgnoresEmptyAndDup(t *testing.T) {
	s := ServerMods{}.AddItem("1").AddItem("").AddItem("1").AddMap("Muldraugh, KY")
	if !reflect.DeepEqual(s.WorkshopItems, []string{"1"}) {
		t.Errorf("WorkshopItems = %v", s.WorkshopItems)
	}
	if !reflect.DeepEqual(s.Maps, []string{"Muldraugh, KY"}) {
		t.Errorf("Maps = %v", s.Maps)
	}
}

func TestReplaceModUnexported(t *testing.T) {
	sm := ServerMods{Mods: []string{"A", `100\X`, "B", `200\Y`, `\Y`}}

	// Replacing keeps the load-order position.
	got := sm.replaceMod(`100\X`, `\X`)
	if want := []string{"A", `\X`, "B", `200\Y`, `\Y`}; !reflect.DeepEqual(got.Mods, want) {
		t.Errorf("replaceMod(100\\X) = %v; want %v", got.Mods, want)
	}
	// When the mod ID is already enabled by another entry, old is dropped so the
	// ID stays listed once.
	got = sm.replaceMod(`200\Y`, `\Y`)
	if want := []string{"A", `100\X`, "B", `\Y`}; !reflect.DeepEqual(got.Mods, want) {
		t.Errorf("replaceMod(200\\Y) = %v; want %v", got.Mods, want)
	}
	// A pinned twin cannot load, so it does not count as already enabled: the
	// first pinned entry is rewritten in place and keeps its load-order slot.
	twins := ServerMods{Mods: []string{`1\X`, "Y", `2\X`}}
	if got = twins.replaceMod(`1\X`, `\X`); !reflect.DeepEqual(got.Mods, []string{`\X`, "Y", `2\X`}) {
		t.Errorf("ReplaceMod with pinned twin = %v; want [\\X Y 2\\X]", got.Mods)
	}
	// An empty token is a no-op, not a drop.
	if got = sm.replaceMod(`100\X`, ""); !reflect.DeepEqual(got.Mods, sm.Mods) {
		t.Errorf("replaceMod(empty token) = %v; want unchanged", got.Mods)
	}
	// Absent old is a no-op, and the receiver is never mutated.
	if got = sm.replaceMod("Nope", `\Nope`); !reflect.DeepEqual(got.Mods, sm.Mods) {
		t.Errorf("replaceMod(absent) = %v; want unchanged %v", got.Mods, sm.Mods)
	}
	if want := []string{"A", `100\X`, "B", `200\Y`, `\Y`}; !reflect.DeepEqual(sm.Mods, want) {
		t.Errorf("receiver mutated: %v", sm.Mods)
	}
}

func TestUnpinMods(t *testing.T) {
	sm := ServerMods{Mods: []string{"A", `100\X`, `\B`, `200\Y`, `\Y`}}

	got, changes := sm.UnpinMods(true)
	if want := []string{"A", `\X`, `\B`, `\Y`}; !reflect.DeepEqual(got.Mods, want) {
		t.Errorf("UnpinMods(B42).Mods = %v; want %v", got.Mods, want)
	}
	wantChanges := []TokenChange{{From: `100\X`, To: `\X`}, {From: `200\Y`, To: ""}}
	if !reflect.DeepEqual(changes, wantChanges) {
		t.Errorf("UnpinMods(B42) changes = %+v; want %+v", changes, wantChanges)
	}

	// Several pins of one ID (or exact duplicates): the first keeps its slot, the
	// rest are dropped, so load order does not shift.
	got, changes = (ServerMods{Mods: []string{`1\X`, "Y", `2\X`, `1\X`}}).UnpinMods(true)
	if want := []string{`\X`, "Y"}; !reflect.DeepEqual(got.Mods, want) {
		t.Errorf("UnpinMods(pinned twins).Mods = %v; want %v", got.Mods, want)
	}
	wantChanges = []TokenChange{{From: `1\X`, To: `\X`}, {From: `2\X`, To: ""}, {From: `1\X`, To: ""}}
	if !reflect.DeepEqual(changes, wantChanges) {
		t.Errorf("UnpinMods(pinned twins) changes = %+v; want %+v", changes, wantChanges)
	}

	// Build 41 rewrites to the plain ID and leaves unpinned tokens alone.
	got, _ = sm.UnpinMods(false)
	if want := []string{"A", "X", `\B`, `\Y`}; !reflect.DeepEqual(got.Mods, want) {
		t.Errorf("UnpinMods(B41).Mods = %v; want %v", got.Mods, want)
	}

	// A pinned entry ahead of a loadable twin is dropped, not rewritten: the
	// unpinned entry is the one the server was already loading, so its load-order
	// slot wins and nothing between them moves.
	got, changes = (ServerMods{Mods: []string{`100\X`, "A", `\X`}}).UnpinMods(true)
	if want := []string{"A", `\X`}; !reflect.DeepEqual(got.Mods, want) {
		t.Errorf("UnpinMods(pin before twin).Mods = %v; want %v", got.Mods, want)
	}
	if want := []TokenChange{{From: `100\X`, To: ""}}; !reflect.DeepEqual(changes, want) {
		t.Errorf("UnpinMods(pin before twin) changes = %+v; want %+v", changes, want)
	}

	// Tokens v3.1.x wrote for pages that declared "\X" or "100100\X" are pins too.
	got, changes = (ServerMods{Mods: []string{`\100\X`, `100\100\Y`, `\\Z`}}).UnpinMods(true)
	if want := []string{`\X`, `\Y`, `\\Z`}; !reflect.DeepEqual(got.Mods, want) {
		t.Errorf("UnpinMods(multi-backslash).Mods = %v; want %v (\\\\Z loads, so it is left alone)", got.Mods, want)
	}
	if len(changes) != 2 {
		t.Errorf("UnpinMods(multi-backslash) changes = %+v; want 2", changes)
	}

	// Nothing pinned (a pin with no mod ID is garbage, not a pin): no changes.
	if _, changes := (ServerMods{Mods: []string{"A", `\B`, `100\`}}).UnpinMods(true); len(changes) != 0 {
		t.Errorf("UnpinMods(no pins) changes = %+v; want none", changes)
	}
}

// TestAddModRepairsPinnedOnly locks that adding a mod whose only entries are
// pinned (which Build 42.20 cannot load) rewrites the first one in place, drops
// the other dead pins of that mod, and never writes a pin itself.
func TestAddModRepairsPinnedOnly(t *testing.T) {
	sm := ServerMods{Mods: []string{"A", `100\X`, "B"}}
	if got := sm.AddMod(`\X`); !reflect.DeepEqual(got.Mods, []string{"A", `\X`, "B"}) {
		t.Errorf("AddMod over pinned-only = %v; want [A \\X B]", got.Mods)
	}
	// Several pins of one mod: the first slot is kept, the rest are dropped.
	sm = ServerMods{Mods: []string{`1\X`, "A", `2\X`, "B"}}
	if got := sm.AddMod(`\X`); !reflect.DeepEqual(got.Mods, []string{`\X`, "A", "B"}) {
		t.Errorf("AddMod over two pins = %v; want [\\X A B]", got.Mods)
	}
	// A pinned token handed to AddMod is written as the plain mod ID instead.
	if got := (ServerMods{Mods: []string{"A"}}).AddMod(`100\Y`); !reflect.DeepEqual(got.Mods, []string{"A", "Y"}) {
		t.Errorf("AddMod(pinned token) = %v; want [A Y]", got.Mods)
	}
	if got := (ServerMods{Mods: []string{`100\X`}}).AddMod(`200\X`); !reflect.DeepEqual(got.Mods, []string{"X"}) {
		t.Errorf("AddMod(pinned token over pin) = %v; want [X]", got.Mods)
	}
	// A loadable entry already present stays as it is, and the mod's dead pins
	// go, so re-adding always leaves a config that validates.
	sm = ServerMods{Mods: []string{`100\X`, "A", "X"}}
	if got := sm.AddMod(`\X`); !reflect.DeepEqual(got.Mods, []string{"A", "X"}) {
		t.Errorf("AddMod with loadable twin = %v; want [A X]", got.Mods)
	}
	sm = ServerMods{Mods: []string{"A", `\X`}}
	if got := sm.AddMod("X"); !reflect.DeepEqual(got.Mods, sm.Mods) {
		t.Errorf("AddMod of a mod that already loads = %v; want unchanged", got.Mods)
	}
}

func TestServerModsRefAware(t *testing.T) {
	sm := ServerMods{Mods: []string{`\tsarslib`, `2392709985\Containers`, "PlainMod"}}
	for _, id := range []string{"tsarslib", "Containers", "PlainMod"} {
		if !sm.HasMod(id) {
			t.Errorf("HasMod(%q) = false; want true", id)
		}
	}
	if sm.HasMod("Nope") {
		t.Error("HasMod(Nope) = true; want false")
	}
	// AddMod is a no-op when the ID is already enabled in another form.
	if got := sm.AddMod("tsarslib"); len(got.Mods) != len(sm.Mods) {
		t.Errorf("AddMod(tsarslib) should be a no-op; got %v", got.Mods)
	}
	// AddMod appends a new token verbatim.
	if got := sm.AddMod(`\NewMod`); !contains(got.Mods, `\NewMod`) {
		t.Errorf("AddMod(\\NewMod) not added: %v", got.Mods)
	}
	// RemoveMod drops the raw token by logical ID.
	rm := sm.RemoveMod("tsarslib")
	if rm.HasMod("tsarslib") || contains(rm.Mods, `\tsarslib`) {
		t.Errorf("RemoveMod(tsarslib) should drop \\tsarslib: %v", rm.Mods)
	}
}

func TestUnpinMod(t *testing.T) {
	sm := ServerMods{Mods: []string{"A", `100\X`, "B", `200\Y`, `\Y`}}

	got, ch, ok := sm.UnpinMod(`100\X`, true)
	if !ok || ch != (TokenChange{From: `100\X`, To: `\X`}) {
		t.Errorf("UnpinMod(100\\X) = %+v, %v; want rewrite to \\X", ch, ok)
	}
	if want := []string{"A", `\X`, "B", `200\Y`, `\Y`}; !reflect.DeepEqual(got.Mods, want) {
		t.Errorf("UnpinMod(100\\X).Mods = %v; want %v", got.Mods, want)
	}

	// A loadable twin elsewhere: the pin is dropped and reported as such.
	got, ch, ok = sm.UnpinMod(`200\Y`, true)
	if !ok || ch != (TokenChange{From: `200\Y`, To: ""}) {
		t.Errorf("UnpinMod(200\\Y) = %+v, %v; want drop", ch, ok)
	}
	if want := []string{"A", `100\X`, "B", `\Y`}; !reflect.DeepEqual(got.Mods, want) {
		t.Errorf("UnpinMod(200\\Y).Mods = %v; want %v", got.Mods, want)
	}

	// Build 41 rewrites to the plain ID.
	if _, ch, _ = sm.UnpinMod(`100\X`, false); ch.To != "X" {
		t.Errorf("UnpinMod(B41).To = %q; want X", ch.To)
	}

	// Not present, or present but not pinned: no-op, ok=false, receiver untouched.
	for _, tok := range []string{"Nope", "A", `\Y`, `100\`} {
		got, ch, ok = sm.UnpinMod(tok, true)
		if ok || ch != (TokenChange{}) || !reflect.DeepEqual(got.Mods, sm.Mods) {
			t.Errorf("UnpinMod(%q) = %v, %+v, %v; want unchanged, false", tok, got.Mods, ch, ok)
		}
	}
	if want := []string{"A", `100\X`, "B", `200\Y`, `\Y`}; !reflect.DeepEqual(sm.Mods, want) {
		t.Errorf("receiver mutated: %v", sm.Mods)
	}
}

func TestPinnedMods(t *testing.T) {
	sm := ServerMods{Mods: []string{"A", `100\X`, `\B`, `\\C`, `\200\Y`, `100\`, `100\X`}}
	want := []string{`100\X`, `\200\Y`, `100\X`}
	if got := sm.PinnedMods(); !reflect.DeepEqual(got, want) {
		t.Errorf("PinnedMods = %v; want %v", got, want)
	}
	if got := (ServerMods{Mods: []string{"A", `\B`}}).PinnedMods(); len(got) != 0 {
		t.Errorf("PinnedMods(none) = %v; want empty", got)
	}
}

func TestRewriteMod(t *testing.T) {
	sm := ServerMods{Mods: []string{"A", `\ToadTraits`, "B"}}
	if got := sm.RewriteMod(`\ToadTraits`, `\1299328280/ToadTraits`); !reflect.DeepEqual(got.Mods, []string{"A", `\1299328280/ToadTraits`, "B"}) {
		t.Errorf("RewriteMod = %v; want the entry rewritten in place", got.Mods)
	}
	if got := sm.RewriteMod("Nope", `\X`); !reflect.DeepEqual(got.Mods, sm.Mods) {
		t.Errorf("RewriteMod(absent) = %v; want unchanged", got.Mods)
	}
}

func TestEnabledBesides(t *testing.T) {
	sm := ServerMods{Mods: []string{`\Wallpapers`, `\WallpapersB42`, `100\Pinned`}}
	if !sm.EnabledBesides("WallpapersB42", `\Wallpapers`) {
		t.Error("WallpapersB42 is enabled by another entry")
	}
	if sm.EnabledBesides("WallpapersB42", `\WallpapersB42`) {
		t.Error("the excepted entry itself doesn't count")
	}
	if sm.EnabledBesides("Pinned", "") {
		t.Error("a pinned entry never loads, so it doesn't count")
	}
}
