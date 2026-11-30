package serverconfig

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// loadFile writes body to a temp servertest.ini and loads it.
func loadFile(t *testing.T, body string) (*Config, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "servertest.ini")
	if err := os.WriteFile(path, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return c, path
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestSaveKeepsChangesMadeOnDisk: something else (the game server rewrites the
// file on every start, an editor, another pzmod command) changed other keys
// after the config was loaded. Saving used to write the stale copy over them.
func TestSaveKeepsChangesMadeOnDisk(t *testing.T) {
	c, path := loadFile(t, "PublicName=Old\nMods=a\nPVP=true\n")
	writeFile(t, path, "# rewritten by the server\nPublicName=New\nMods=a\nPVP=false\n")

	c.SetMods([]string{"a", "b"})
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	want := "# rewritten by the server\nPublicName=New\nMods=a;b\nPVP=false\n"
	if got := readFile(t, path); got != want {
		t.Errorf("file =\n%s\nwant\n%s", got, want)
	}
	if c.Name() != "New" || c.HasUnsavedChanges() {
		t.Errorf("config should now match the file: name %q, dirty %v", c.Name(), c.HasUnsavedChanges())
	}
	// The merged write is the new baseline: saving again is a plain write.
	if err := c.Save(); err != nil || readFile(t, path) != want {
		t.Errorf("second save: err %v, file changed", err)
	}
}

// TestSaveRefusesConflictingChanges: a key changed both on disk and here, to
// different values, is not guessed at: nothing is written.
func TestSaveRefusesConflictingChanges(t *testing.T) {
	c, path := loadFile(t, "PublicName=Old\nMods=a\nWorkshopItems=1\n")
	external := "PublicName=Theirs\nMods=a;c\nWorkshopItems=1;3\n"
	writeFile(t, path, external)

	c.SetMods([]string{"a", "b"})
	c.SetName("Mine")
	err := c.Save()
	if !errors.Is(err, ErrChangedOnDisk) {
		t.Fatalf("err = %v; want ErrChangedOnDisk", err)
	}
	var ce *ChangedOnDiskError
	if !errors.As(err, &ce) || !slices.Equal(ce.Keys, []string{KeyName, KeyMods}) {
		t.Fatalf("conflicting keys = %+v; want PublicName, Mods in file order", ce)
	}
	if readFile(t, path) != external {
		t.Error("a refused save must not touch the file")
	}
	if !c.HasUnsavedChanges() || c.Name() != "Mine" {
		t.Error("a refused save must keep the unsaved edits")
	}

	// Overriding resolves the named keys to this config's value and keeps the
	// disk's other changes.
	if err := c.SaveOverriding(KeyMods); !errors.Is(err, ErrChangedOnDisk) {
		t.Fatalf("override of Mods only: err = %v; want PublicName still refused", err)
	}
	if err := c.SaveOverriding(KeyName, KeyMods); err != nil {
		t.Fatal(err)
	}
	if got, want := readFile(t, path), "PublicName=Mine\nMods=a;b\nWorkshopItems=1;3\n"; got != want {
		t.Errorf("file =\n%s\nwant\n%s", got, want)
	}
}

// TestSaveSameChangeOnBothSides: the same edit made in both places is not a
// conflict.
func TestSaveSameChangeOnBothSides(t *testing.T) {
	c, path := loadFile(t, "Mods=a\n")
	writeFile(t, path, "Mods=a;b\nPVP=false\n")
	c.SetMods([]string{"a", "b"})
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != "Mods=a;b\nPVP=false\n" {
		t.Errorf("file = %q", got)
	}
}

// TestSaveUnchangedFileIsByteExact: the usual case still writes exactly this
// config's bytes.
func TestSaveUnchangedFileIsByteExact(t *testing.T) {
	body := "PublicName=x \r\nMods=a ; b # mine\r\n\r\n"
	c, path := loadFile(t, body)
	c.SetName("y")
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	if got, want := readFile(t, path), string(c.Bytes()); got != want {
		t.Errorf("file = %q; want %q", got, want)
	}
}

// TestSaveRecreatesDeletedFile keeps the old behaviour when the file is gone.
func TestSaveRecreatesDeletedFile(t *testing.T) {
	c, path := loadFile(t, "Mods=a\n")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	c.SetMods([]string{"b"})
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != "Mods=b\n" {
		t.Errorf("file = %q", got)
	}
}

// TestMergeOntoPreviewsTheWrite: MergeOnto is the dry run of Save, used to
// show what a save will write; it changes neither the config nor the file.
func TestMergeOntoPreviewsTheWrite(t *testing.T) {
	c, path := loadFile(t, "PublicName=Old\nMods=a\n")
	disk := "PublicName=New\nMods=c\n"
	writeFile(t, path, disk)
	c.SetMods([]string{"a", "b"})

	merged, conflicts := c.MergeOnto([]byte(disk))
	if !slices.Equal(conflicts, []string{KeyMods}) {
		t.Errorf("conflicts = %v; want [Mods]", conflicts)
	}
	if got := string(merged.Bytes()); got != "PublicName=New\nMods=a;b\n" {
		t.Errorf("merged = %q; want this config's Mods over the disk's other keys", got)
	}
	if c.Name() != "Old" || readFile(t, path) != disk {
		t.Error("MergeOnto must not change the config or the file")
	}

	// Unchanged on disk: the preview is this config.
	c2, _ := loadFile(t, "Mods=a\n")
	c2.SetMods([]string{"b"})
	m2, conf2 := c2.MergeOnto([]byte("Mods=a\n"))
	if len(conf2) != 0 || string(m2.Bytes()) != string(c2.Bytes()) {
		t.Errorf("unchanged disk: merged %q conflicts %v", m2.Bytes(), conf2)
	}
}

// TestSaveToOtherPathLeavesBaseline: writing a copy elsewhere is not a save.
func TestSaveToOtherPathLeavesBaseline(t *testing.T) {
	c, _ := loadFile(t, "Mods=a\n")
	c.SetMods([]string{"b"})
	dest := filepath.Join(t.TempDir(), "copy.ini")
	if err := c.SaveTo(dest); err != nil {
		t.Fatal(err)
	}
	if !c.HasUnsavedChanges() || readFile(t, dest) != "Mods=b\n" {
		t.Error("SaveTo another path should write a copy and keep the config dirty")
	}
}

// TestSaveRefusesFileCutShort: keys gone from disk count as changes the save
// would overwrite, so a truncated or emptied file isn't completed with just
// this config's edits.
func TestSaveRefusesFileCutShort(t *testing.T) {
	for name, disk := range map[string]string{"truncated": "PublicName=Old\n", "emptied": ""} {
		t.Run(name, func(t *testing.T) {
			c, path := loadFile(t, "PublicName=Old\nPVP=true\nMaxPlayers=16\nMods=a\n")
			writeFile(t, path, disk)
			c.SetMods([]string{"a", "b"})
			err := c.Save()
			var ce *ChangedOnDiskError
			if !errors.As(err, &ce) || !slices.Contains(ce.Keys, "PVP") || !slices.Contains(ce.Keys, "MaxPlayers") {
				t.Fatalf("err = %v; want PVP and MaxPlayers reported", err)
			}
			if readFile(t, path) != disk {
				t.Error("a refused save must not touch the file")
			}
			// Saving with them resolved writes the whole config back.
			if err := c.SaveOverriding(ce.Keys...); err != nil {
				t.Fatal(err)
			}
			got, _ := Load(path)
			if got.MaxPlayers() != "16" || got.GetOr("PVP", "") != "true" || len(got.Mods()) != 2 {
				t.Errorf("after override: %q", readFile(t, path))
			}
		})
	}
}

// TestFromBytesSaveWritesAsIs: a config built from bytes never read the file,
// so its first save writes those bytes rather than merging into the file.
func TestFromBytesSaveWritesAsIs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "servertest.ini")
	writeFile(t, path, "PublicName=On disk\nPVP=true\n")
	c := FromBytes(path, []byte("PublicName=Template\n"))
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != "PublicName=Template\n" {
		t.Errorf("file = %q; want the template", got)
	}
}

// TestCheckDiskNamesMissingKeys: CheckDisk reports what Save would refuse,
// with the keys gone from the file listed apart from keys changed there.
func TestCheckDiskNamesMissingKeys(t *testing.T) {
	c, path := loadFile(t, "PublicName=Old\nPVP=true\nMods=a\n")
	writeFile(t, path, "PublicName=Theirs\nMods=a\n")
	c.SetName("Mine")
	err := c.CheckDisk()
	var ce *ChangedOnDiskError
	if !errors.As(err, &ce) || !slices.Equal(ce.Keys, []string{KeyName, "PVP"}) || !slices.Equal(ce.Missing, []string{"PVP"}) {
		t.Fatalf("err = %#v", err)
	}
	for _, want := range []string{"PVP that it had is no longer in it", "overwrite changes made there to PublicName", "nothing was written"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message %q lacks %q", err, want)
		}
	}
	if c.CheckDisk(KeyName, "PVP") != nil {
		t.Error("overriding every conflict should pass the check")
	}
	if readFile(t, path) != "PublicName=Theirs\nMods=a\n" {
		t.Error("CheckDisk must not write")
	}
}
