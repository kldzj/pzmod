package modinfo

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func writeModInfo(t *testing.T, root, workshopID, modName, content string) {
	t.Helper()
	dir := filepath.Join(root, workshopID, "mods", modName)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mod.info"), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestDiskProviderLookup(t *testing.T) {
	root := t.TempDir()
	writeModInfo(t, root, "111", "CoreLib", "name=CoreLib\nid=CoreLib\n")
	writeModInfo(t, root, "222", "Weapons", "name=Weapons\nrequire=CoreLib,OtherLib\n")

	p := NewProvider(root)
	got := p.Lookup([]string{"Weapons", "CoreLib", "Absent"})

	if len(got) != 2 {
		t.Fatalf("got %d infos; want 2 (%v)", len(got), got)
	}
	if !reflect.DeepEqual(got["Weapons"].Require, []string{"CoreLib", "OtherLib"}) {
		t.Errorf("Weapons require = %v", got["Weapons"].Require)
	}
	// id falls back to name when id= is absent.
	writeModInfo(t, root, "333", "NameOnly", "name=NameOnly\n")
	if mi := NewProvider(root).Lookup([]string{"NameOnly"}); mi["NameOnly"].ID != "NameOnly" {
		t.Errorf("name-only id = %q; want NameOnly", mi["NameOnly"].ID)
	}
}

func TestNopProviderWhenNoRoot(t *testing.T) {
	if got := NewProvider("").Lookup([]string{"x"}); len(got) != 0 {
		t.Errorf("empty-root provider should return nothing, got %v", got)
	}
}

func TestMissingRootIsSafe(t *testing.T) {
	if got := NewProvider("/nonexistent/path/xyz").Lookup([]string{"x"}); len(got) != 0 {
		t.Errorf("missing root should be safe, got %v", got)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

// buildItem lays out one Workshop item with the shapes found in real content
// folders: a B41-only mod, a mod whose ID differs between its B41 file and its
// version folders (as BetterContainers does), a mod whose newest version folder
// has no mod.info (so common/ is used), and one nested under Contents/, a
// layout the game does not read for installed items.
func buildItem(t *testing.T, root, id string) {
	t.Helper()
	item := filepath.Join(root, id)
	writeFile(t, filepath.Join(item, "mods", "Legacy", "mod.info"), "id=LegacyB41\n")
	writeFile(t, filepath.Join(item, "mods", "Versioned", "mod.info"), "id=OldID\n")
	writeFile(t, filepath.Join(item, "mods", "Versioned", "42", "mod.info"), "id=ID42\n")
	writeFile(t, filepath.Join(item, "mods", "Versioned", "42.13", "mod.info"), "id=ID4213\nrequire=\\Legacy, \\CommonOnly;Plain\n")
	writeFile(t, filepath.Join(item, "mods", "Versioned", "41", "mod.info"), "id=Ignored41\n")
	writeFile(t, filepath.Join(item, "mods", "Versioned", "common", "mod.info"), "id=CommonVersioned\n")
	writeFile(t, filepath.Join(item, "mods", "CommonOnly", "common", "mod.info"), "id=CommonOnly\n")
	if err := os.MkdirAll(filepath.Join(item, "mods", "CommonOnly", "42"), 0755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(item, "Contents", "mods", "Nested", "42.0", "mod.info"), "id=Nested\n")
}

// TestModsOfItemFollowsTheGameLoader locks the selection rule Build 42.20.2
// uses (ZomboidFileSystem.getModVersionDirName + ChooseGameInfo.readModInfoAux):
// the newest version-named folder from 42.0 up, then common/, never the root
// file; Build 41 reads only the root file.
func TestModsOfItemFollowsTheGameLoader(t *testing.T) {
	root := t.TempDir()
	buildItem(t, root, "100")
	ids := func(infos []ModInfo) []string {
		var out []string
		for _, mi := range infos {
			out = append(out, mi.ID)
			if mi.ItemID != "100" {
				t.Errorf("%s: ItemID = %q; want 100", mi.ID, mi.ItemID)
			}
		}
		return out
	}
	for _, c := range []struct {
		name   string
		loader Loader
		want   []string
	}{
		{"build 42", B42Loader, []string{"CommonOnly", "ID4213"}},
		{"build 41", B41Loader, []string{"LegacyB41", "OldID"}},
		// Unknown build: Build 42's choice per mod folder, else the Build 41 file.
		{"unknown build", AnyLoader, []string{"CommonOnly", "LegacyB41", "ID4213"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := NewProviderFor(root, c.loader).(ItemSource)
			if got := ids(p.ModsOfItem("100")); !reflect.DeepEqual(got, c.want) {
				t.Errorf("ModsOfItem = %v; want %v", got, c.want)
			}
		})
	}

	// require= values are mod IDs in Mods= form on Build 42 ("\Foo"); they are
	// reduced to the logical ID and split on "," and ";".
	for _, mi := range NewProviderFor(root, B42Loader).(ItemSource).ModsOfItem("100") {
		if mi.ID == "ID4213" && !reflect.DeepEqual(mi.Require, []string{"Legacy", "CommonOnly", "Plain"}) {
			t.Errorf("require = %q; want [Legacy CommonOnly Plain]", mi.Require)
		}
	}

	// Lookup now sees the Build 42 layouts too.
	if got := NewProviderFor(root, B42Loader).Lookup([]string{"ID4213", "Nested", "OldID"}); len(got) != 1 {
		t.Errorf("B42 Lookup = %v; want ID4213 only", got)
	}

	// Absent items, empty roots and missing roots are all safe.
	if got := NewProviderFor(root, B42Loader).(ItemSource).ModsOfItem("999"); len(got) != 0 {
		t.Errorf("absent item = %v; want nothing", got)
	}
	if got := NewProvider("").(ItemSource).ModsOfItem("100"); len(got) != 0 {
		t.Errorf("empty root = %v; want nothing", got)
	}
	if got := NewProvider("/nonexistent/xyz").(ItemSource).ModsOfItem("100"); len(got) != 0 {
		t.Errorf("missing root = %v; want nothing", got)
	}
}

func TestVersionFolder(t *testing.T) {
	for name, want := range map[string][2]int{"42": {42, 0}, "42.0": {42, 0}, "42.13": {42, 13}, "42.13.1": {42, 13}} {
		if got, ok := versionFolder(name); !ok || got != want {
			t.Errorf("versionFolder(%q) = %v, %v; want %v", name, got, ok, want)
		}
	}
	for _, name := range []string{"41", "41.78", "common", "media", "", "42.x"} {
		if _, ok := versionFolder(name); ok {
			t.Errorf("versionFolder(%q) accepted; want rejected", name)
		}
	}
}

// TestModInfoEdgeCases locks numeric version order (42.13 beats 42.9), symlinked
// item folders (content on another disk or in a container), IDs in the
// workshop/name form some Build 42 mods declare, and HasItem.
func TestModInfoEdgeCases(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "1", "mods", "M", "42.9", "mod.info"), "id=Old9\n")
	writeFile(t, filepath.Join(root, "1", "mods", "M", "42.13", "mod.info"), "id=New13\n")
	writeFile(t, filepath.Join(root, "2", "mods", "T", "42", "mod.info"), "id=1299328280/ToadTraits\n")
	elsewhere := t.TempDir()
	writeFile(t, filepath.Join(elsewhere, "mods", "L", "42", "mod.info"), "id=Linked\n")
	if err := os.Symlink(elsewhere, filepath.Join(root, "3")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	p := NewProviderFor(root, B42Loader).(ItemSource)
	for item, want := range map[string]string{"1": "New13", "2": "1299328280/ToadTraits", "3": "Linked"} {
		got := p.ModsOfItem(item)
		if len(got) != 1 || got[0].ID != want {
			t.Errorf("item %s: %+v; want %s", item, got, want)
		}
	}
	if !p.HasItem("3") || p.HasItem("4") || p.HasItem("../1") {
		t.Error("HasItem: want true for a linked item, false for absent and path-like IDs")
	}
	if got := CountItems(root, []string{"1", "2", "3", "4"}); got != 3 {
		t.Errorf("CountItems = %d; want 3", got)
	}
}

// TestFoldersOfItem locks the per-folder view the page is matched against:
// both builds' files and every ID any mod.info in the folder declares.
func TestFoldersOfItem(t *testing.T) {
	root := t.TempDir()
	buildItem(t, root, "100")
	folders := NewProviderFor(root, B42Loader).(ItemSource).FoldersOfItem("100")
	byName := map[string]ModFolder{}
	for _, f := range folders {
		byName[f.Name] = f
	}
	v := byName["Versioned"]
	if v.B41 == nil || v.B41.ID != "OldID" || v.B42 == nil || v.B42.ID != "ID4213" {
		t.Fatalf("Versioned = %+v; want B41 OldID, B42 ID4213", v)
	}
	if want := []string{"OldID", "Ignored41", "ID42", "ID4213", "CommonVersioned"}; !reflect.DeepEqual(v.Declared, want) {
		t.Errorf("Declared = %v; want %v", v.Declared, want)
	}
	// ID42 only appears in a version folder older than the one Build 42 reads.
	if v.B42Version != "42.13" || !reflect.DeepEqual(v.Older, []string{"ID42"}) {
		t.Errorf("B42Version = %q, Older = %v; want 42.13 and [ID42]", v.B42Version, v.Older)
	}
	if got := v.For(AnyLoader); got == nil || got.ID != "ID4213" {
		t.Errorf("For(AnyLoader) = %+v; want the Build 42 file", got)
	}
	if l := byName["Legacy"]; l.B42 != nil || l.For(AnyLoader) == nil || l.For(AnyLoader).ID != "LegacyB41" {
		t.Errorf("Legacy = %+v; want only a Build 41 file, used for an unknown build", l)
	}
	if _, ok := byName["Nested"]; ok {
		t.Errorf("folders = %v; the game doesn't read Contents/mods for installed items", folders)
	}
}
