package cli

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/kldzj/pzmod/pkg/serverconfig"
	"github.com/kldzj/pzmod/pkg/steam"
	"github.com/kldzj/pzmod/pkg/steam/steamtest"
	"github.com/kldzj/pzmod/pkg/store"
)

// removeFake: 100 ships CoreLib, 200 ships Weapons + WeaponsExtra and a map,
// 300 also ships CoreLib (a bundled copy).
func removeFake() *steamtest.Fake {
	item := func(id, desc string) steam.WorkshopItem {
		return steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: id, Title: "Item " + id, Description: desc}
	}
	return steamtest.New(
		item("100", "Mod ID: CoreLib\n"),
		item("200", "Mod ID: Weapons\nMod ID: WeaponsExtra\nMap Folder: WeaponsRange\n"),
		item("300", "Mod ID: CoreLib\nMod ID: Bundle\n"),
	)
}

// keyed is a store with an API key, talking to removeFake.
func keyed(t *testing.T) *store.Store {
	t.Helper()
	st := testStore(t)
	_ = st.SetGlobalKey("0123456789abcdef0123456789abcdef")
	useFakeSteam(t, removeFake())
	return st
}

// TestModsRemoveItemTakesItsMods: removing a Workshop item used to drop only
// its WorkshopItems entry, leaving its mods in Mods= and its map in Map=.
func TestModsRemoveItemTakesItsMods(t *testing.T) {
	st := keyed(t)
	ini := writeINI(t, "WorkshopItems=100;200\nMods=CoreLib;Weapons;WeaponsExtra;Manual\nMap=WeaponsRange;Muldraugh, KY\n")
	out, err := run(t, st, "mods", "remove", "200", "--file", ini)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := serverconfig.Load(ini)
	if got := cfg.WorkshopItems(); !slices.Equal(got, []string{"100"}) {
		t.Errorf("WorkshopItems = %v", got)
	}
	if got := cfg.Mods(); !slices.Equal(got, []string{"CoreLib", "Manual"}) {
		t.Errorf("Mods = %v; want 200's mods gone, others kept", got)
	}
	if got := cfg.Maps(); !slices.Equal(got, []string{"Muldraugh, KY"}) {
		t.Errorf("Maps = %v; want 200's map gone", got)
	}
	if !strings.Contains(out, "removed 2 mod(s), 1 item(s), 1 map(s)") {
		t.Errorf("output = %q; want a summary of what was removed", out)
	}
}

// TestModsRemoveKeepsSharedMods: a mod another installed item also ships stays,
// until the last item that ships it goes.
func TestModsRemoveKeepsSharedMods(t *testing.T) {
	st := keyed(t)
	ini := writeINI(t, "WorkshopItems=100;300\nMods=CoreLib;Bundle\n")
	if _, err := run(t, st, "mods", "remove", "100", "--file", ini); err != nil {
		t.Fatal(err)
	}
	cfg, _ := serverconfig.Load(ini)
	if got := cfg.Mods(); !slices.Equal(got, []string{"CoreLib", "Bundle"}) {
		t.Errorf("Mods = %v; CoreLib is still shipped by 300", got)
	}

	ini2 := writeINI(t, "WorkshopItems=100;300\nMods=CoreLib;Bundle\n")
	if _, err := run(t, st, "mods", "remove", "100", "300", "--file", ini2); err != nil {
		t.Fatal(err)
	}
	cfg2, _ := serverconfig.Load(ini2)
	if got := cfg2.Mods(); len(got) != 0 {
		t.Errorf("Mods = %v; removing both items removes CoreLib too", got)
	}
}

// TestModsRemoveItemNeedsLookup: without the Workshop there is no way to know
// an item's mods, so nothing is written; --item-only removes just the entry,
// and mod IDs and maps never need the Workshop.
func TestModsRemoveItemNeedsLookup(t *testing.T) {
	st := testStore(t) // no API key
	body := "WorkshopItems=100;200\nMods=CoreLib;Weapons\nMap=WeaponsRange\n"
	ini := writeINI(t, body)

	_, err := run(t, st, "mods", "remove", "200", "--file", ini)
	if err == nil || !strings.Contains(err.Error(), "--item-only") {
		t.Fatalf("err = %v; want an error that names --item-only", err)
	}
	if got, _ := os.ReadFile(ini); string(got) != body {
		t.Errorf("file changed: %q", got)
	}

	if _, err := run(t, st, "mods", "remove", "Weapons", "WeaponsRange", "--file", ini); err != nil {
		t.Fatalf("mod and map IDs must not need the Workshop: %v", err)
	}
	if _, err := run(t, st, "mods", "remove", "100", "--item-only", "--file", ini); err != nil {
		t.Fatal(err)
	}
	cfg, _ := serverconfig.Load(ini)
	if !slices.Equal(cfg.WorkshopItems(), []string{"200"}) || !slices.Equal(cfg.Mods(), []string{"CoreLib"}) || len(cfg.Maps()) != 0 {
		t.Errorf("got items %v mods %v maps %v", cfg.WorkshopItems(), cfg.Mods(), cfg.Maps())
	}
}

// TestModsRemoveDryRunUsesThePlan: the preview lists the item's mods and maps,
// and the real run's JSON reports the same lists.
func TestModsRemoveDryRunUsesThePlan(t *testing.T) {
	st := keyed(t)
	body := "WorkshopItems=100;200\nMods=CoreLib;Weapons;WeaponsExtra\nMap=WeaponsRange\n"
	ini := writeINI(t, body)

	out, err := run(t, st, "mods", "remove", "200", "--dry-run", "--json", "--file", ini)
	if err != nil {
		t.Fatal(err)
	}
	var prev removePreviewJSON
	if err := json.Unmarshal([]byte(out), &prev); err != nil {
		t.Fatalf("%q: %v", out, err)
	}
	if !prev.DryRun || !slices.Equal(prev.RemovedMods, []string{"Weapons", "WeaponsExtra"}) ||
		!slices.Equal(prev.RemovedItems, []string{"200"}) || !slices.Equal(prev.RemovedMaps, []string{"WeaponsRange"}) {
		t.Errorf("preview = %+v", prev)
	}
	if got, _ := os.ReadFile(ini); string(got) != body {
		t.Errorf("file changed under --dry-run: %q", got)
	}

	out, err = run(t, st, "mods", "remove", "200", "--json", "--file", ini)
	if err != nil {
		t.Fatal(err)
	}
	var done struct {
		Removed     []string `json:"removed"`
		RemovedMods []string `json:"removedMods"`
	}
	if err := json.Unmarshal([]byte(out), &done); err != nil {
		t.Fatalf("%q: %v", out, err)
	}
	if !slices.Equal(done.Removed, []string{"200"}) || !slices.Equal(done.RemovedMods, prev.RemovedMods) {
		t.Errorf("result = %+v; want the previewed lists", done)
	}
}

// TestModsRemoveEdgeCases covers the plan's corners: Build 42 and pinned
// entries, a shared mod named explicitly, --item-only, a failed lookup with a
// key, and installed items the Workshop no longer has.
func TestModsRemoveEdgeCases(t *testing.T) {
	t.Run("b42 and pinned entries", func(t *testing.T) {
		st := keyed(t)
		ini := writeINI(t, "WorkshopItems=100;200\nMods=\\CoreLib;200\\Weapons;\\WeaponsExtra\n")
		if _, err := run(t, st, "mods", "remove", "200", "--file", ini); err != nil {
			t.Fatal(err)
		}
		cfg, _ := serverconfig.Load(ini)
		if got := cfg.Mods(); !slices.Equal(got, []string{`\CoreLib`}) {
			t.Errorf("Mods = %v; want both forms of 200's mods gone", got)
		}
	})
	t.Run("shared mod named explicitly", func(t *testing.T) {
		st := keyed(t)
		ini := writeINI(t, "WorkshopItems=100;300\nMods=CoreLib;Bundle\n")
		if _, err := run(t, st, "mods", "remove", "100", "CoreLib", "--file", ini); err != nil {
			t.Fatal(err)
		}
		cfg, _ := serverconfig.Load(ini)
		if got := cfg.Mods(); !slices.Equal(got, []string{"Bundle"}) {
			t.Errorf("Mods = %v; an explicitly named mod goes even when shared", got)
		}
	})
	t.Run("item-only keeps the old behaviour", func(t *testing.T) {
		st := keyed(t)
		ini := writeINI(t, "WorkshopItems=100;200\nMods=CoreLib;Weapons\nMap=WeaponsRange\n")
		out, err := run(t, st, "mods", "remove", "200", "--item-only", "--dry-run", "--json", "--file", ini)
		if err != nil {
			t.Fatal(err)
		}
		var prev removePreviewJSON
		if err := json.Unmarshal([]byte(out), &prev); err != nil {
			t.Fatal(err)
		}
		if len(prev.RemovedMods) != 0 || len(prev.RemovedMaps) != 0 || !slices.Equal(prev.RemovedItems, []string{"200"}) {
			t.Errorf("preview = %+v; want just the item", prev)
		}
	})
	t.Run("lookup fails with a key", func(t *testing.T) {
		st := testStore(t)
		_ = st.SetGlobalKey("0123456789abcdef0123456789abcdef")
		f := removeFake()
		f.DetailsErr = errors.New("could not reach the Steam Workshop API: connection refused")
		useFakeSteam(t, f)
		body := "WorkshopItems=100;200\nMods=CoreLib;Weapons\n"
		ini := writeINI(t, body)
		_, err := run(t, st, "mods", "remove", "200", "--file", ini)
		if err == nil || !strings.Contains(err.Error(), "nothing was written") || !strings.Contains(err.Error(), "connection refused") {
			t.Fatalf("err = %v", err)
		}
		if got, _ := os.ReadFile(ini); string(got) != body {
			t.Errorf("file changed: %q", got)
		}
	})
	t.Run("gone item note only when something goes", func(t *testing.T) {
		st := keyed(t)
		// 100 ships CoreLib, but it isn't enabled: nothing the gone item 999
		// might need is removed, so no note.
		ini := writeINI(t, "WorkshopItems=100;999\nMods=Lost\n")
		out, err := run(t, st, "mods", "remove", "100", "--file", ini)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out, "999") {
			t.Errorf("output = %q; want no note when no mod or map goes", out)
		}
		// A map only the gone item might also ship gets the note too.
		ini = writeINI(t, "WorkshopItems=200;999\nMods=\nMap=WeaponsRange\n")
		out, err = run(t, st, "mods", "remove", "200", "--file", ini)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "installed item 999 is no longer on the Workshop") {
			t.Errorf("output = %q; want the note when a map goes", out)
		}
	})
	t.Run("items gone from the Workshop", func(t *testing.T) {
		st := keyed(t)
		// 999 is installed but unknown to the Workshop: it may ship CoreLib.
		ini := writeINI(t, "WorkshopItems=100;999\nMods=CoreLib;Lost\n")
		out, err := run(t, st, "mods", "remove", "100", "--file", ini)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "installed item 999 is no longer on the Workshop") {
			t.Errorf("output = %q; want a note about 999", out)
		}
		out, err = run(t, st, "mods", "remove", "999", "--file", ini)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "item 999 is no longer on the Workshop") {
			t.Errorf("output = %q; want a note that 999's mods stay", out)
		}
		cfg, _ := serverconfig.Load(ini)
		if len(cfg.WorkshopItems()) != 0 || !slices.Equal(cfg.Mods(), []string{"Lost"}) {
			t.Errorf("items %v mods %v", cfg.WorkshopItems(), cfg.Mods())
		}
	})
}
