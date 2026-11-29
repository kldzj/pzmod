package serverconfig

import "testing"

func TestSummarize(t *testing.T) {
	old := FromBytes("x.ini", []byte("PublicName=A\nMods=x\nWorkshopItems=1\nMap=Muldraugh, KY\n"))
	neu := FromBytes("x.ini", []byte("PublicName=B\nMods=lib;x\nWorkshopItems=1;2\nMap=Muldraugh, KY\n"))

	s := Summarize(old, neu)
	if s.Mods.Added != 1 {
		t.Fatalf("Mods.Added=%d want 1", s.Mods.Added)
	}
	if s.WorkshopItems.Added != 1 {
		t.Fatalf("WorkshopItems.Added=%d want 1", s.WorkshopItems.Added)
	}
	found := false
	for _, f := range s.ChangedFields {
		if f == "Server name" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected 'Server name' in ChangedFields, got %v", s.ChangedFields)
	}
	if s.Empty() {
		t.Fatal("summary should not be empty")
	}
}

// TestSummarizeUnpinIsRewrite locks that rewriting pinned Mods= entries reads as
// rewrites in the save summary, not as the same mods added and removed.
func TestSummarizeUnpinIsRewrite(t *testing.T) {
	old := FromBytes("x.ini", []byte("Mods=100\\A;\\B;200\\C\n"))
	neu := FromBytes("x.ini", []byte("Mods=\\A;\\B;\\C\n"))
	s := Summarize(old, neu)
	if s.Mods.Rewritten != 2 || s.Mods.Added != 0 || s.Mods.Removed != 0 || s.Mods.Reordered {
		t.Fatalf("Mods = %+v; want 2 rewritten, nothing else", s.Mods)
	}
	if s.Empty() {
		t.Fatal("a rewrite-only change must not be an empty summary")
	}
}

// TestApplyServerModsTouchesOnlyChangedLists locks byte-exactness for edits:
// lists that did not change keep their exact bytes (separators included), and
// keys the file lacks are not added just because an edit happened.
func TestApplyServerModsTouchesOnlyChangedLists(t *testing.T) {
	body := "WorkshopItems=100,200\nMods=100\\X , Y\n"
	c := FromBytes("x.ini", []byte(body))

	c.ApplyServerMods(c.ServerMods()) // a no-op edit
	if got := string(c.Bytes()); got != body {
		t.Fatalf("no-op apply changed the file: %q; want %q", got, body)
	}

	sm := c.ServerMods()
	sm.Mods = []string{`\X`, "Y"}
	c.ApplyServerMods(sm)
	if got, want := string(c.Bytes()), "WorkshopItems=100,200\nMods=\\X;Y\n"; got != want {
		t.Fatalf("Bytes = %q; want %q (only Mods= rewritten, no Map= added)", got, want)
	}
}

// TestApplyServerModsLeavesTwinsAlone locks that an edit to another list never
// rewrites Mods=, even when it holds entries SetMods would collapse (the same
// mod in two forms, as v3.0 and v3.1 configs can), and that a no-op apply does
// not mark the config as changed.
func TestApplyServerModsLeavesTwinsAlone(t *testing.T) {
	body := "Mods=X;\\X;100\\Y;\\100\\Y\nMap=\n"
	c := FromBytes("x.ini", []byte(body))
	c.ApplyServerMods(c.ServerMods())
	if c.HasUnsavedChanges() {
		t.Fatal("a no-op apply marked the config as changed")
	}
	sm := c.ServerMods()
	sm.Maps = []string{"Riverside, KY"}
	c.ApplyServerMods(sm)
	if got, want := string(c.Bytes()), "Mods=X;\\X;100\\Y;\\100\\Y\nMap=Riverside, KY\n"; got != want {
		t.Fatalf("Bytes = %q; want %q (Mods= untouched)", got, want)
	}
}
