package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kldzj/pzmod/pkg/serverconfig"
	"github.com/kldzj/pzmod/pkg/steam"
	"github.com/kldzj/pzmod/pkg/steam/steamtest"
	"github.com/kldzj/pzmod/pkg/store"
)

func testStore(t *testing.T) *store.Store {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	s, err := store.New(store.WithRoot(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// run executes one command with a fresh root (clean flag state) against st.
func run(t *testing.T, st *store.Store, args ...string) (string, error) {
	t.Helper()
	root := NewRootCommand(st, "test")
	buf := &bytes.Buffer{}
	root.SetOut(buf)
	root.SetErr(buf)
	root.SetArgs(args)
	err := root.Execute()
	return buf.String(), err
}

func useFakeSteam(t *testing.T, f steam.API) {
	t.Helper()
	old := steamFactory
	steamFactory = func(string) steam.API { return f }
	t.Cleanup(func() { steamFactory = old })
}

func writeINI(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "server.ini")
	if err := os.WriteFile(p, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestGetSetRoundTrip(t *testing.T) {
	st := testStore(t)
	ini := writeINI(t, "PublicName=old\nMaxPlayers=16\n")

	out, err := run(t, st, "get", "name", "--file", ini)
	if err != nil || strings.TrimSpace(out) != "old" {
		t.Fatalf("get name = %q, %v; want old", out, err)
	}

	if _, err := run(t, st, "set", "name", "new name", "--file", ini); err != nil {
		t.Fatal(err)
	}
	out, _ = run(t, st, "get", "name", "--file", ini)
	if strings.TrimSpace(out) != "new name" {
		t.Errorf("after set, get name = %q; want 'new name'", out)
	}

	// Byte fidelity: only the PublicName line changed.
	data, _ := os.ReadFile(ini)
	if string(data) != "PublicName=new name\nMaxPlayers=16\n" {
		t.Errorf("file content = %q", data)
	}
}

func TestGetList(t *testing.T) {
	st := testStore(t)
	out, _ := run(t, st, "get", "list")
	for _, want := range []string{"name", "desc", "public", "password", "slots"} {
		if !strings.Contains(out, want) {
			t.Errorf("get list missing %q in %q", want, out)
		}
	}
}

func TestProfileLifecycle(t *testing.T) {
	st := testStore(t)
	ini := writeINI(t, "PublicName=x\n")

	if _, err := run(t, st, "profile", "add", "--name", "Alpha", "--file", ini, "--build", "b42"); err != nil {
		t.Fatal(err)
	}
	out, _ := run(t, st, "profile", "list")
	if !strings.Contains(out, "alpha") || !strings.Contains(out, "[B42]") {
		t.Errorf("profile list = %q", out)
	}
	// Default profile resolves without --file.
	out, _ = run(t, st, "get", "name")
	if strings.TrimSpace(out) != "x" {
		t.Errorf("default-profile get = %q; want x", out)
	}
}

func cannedFake() *steamtest.Fake {
	mk := func(id, title string, mods, children []string, ft uint8) steam.WorkshopItem {
		desc := ""
		for _, m := range mods {
			desc += "Mod ID: " + m + "\n"
		}
		var ch []steam.WorkshopItemChild
		for _, c := range children {
			ch = append(ch, steam.WorkshopItemChild{PublishedFileID: c})
		}
		return steam.WorkshopItem{Result: 1, FileType: ft, PublishedFileID: id, Title: title, Description: desc, Children: ch}
	}
	return steamtest.New(
		mk("100", "Core Library", []string{"CoreLib"}, nil, steam.FileTypeMod),
		mk("200", "Weapons", []string{"Weapons"}, []string{"100"}, steam.FileTypeMod),
	)
}

func TestValidateExitsNonZeroOnError(t *testing.T) {
	st := testStore(t)
	_ = st.SetGlobalKey("0123456789abcdef0123456789abcdef")
	useFakeSteam(t, cannedFake())
	// 200 requires 100, which is not installed -> missing-dependency error.
	ini := writeINI(t, "WorkshopItems=200\nMods=Weapons\n")

	out, err := run(t, st, "validate", "--file", ini)
	if err == nil {
		t.Errorf("validate should exit non-zero on errors; out=%q", out)
	}
	if !strings.Contains(out, "missing dependency") {
		t.Errorf("validate output missing dependency text: %q", out)
	}
}

func TestModsAddResolveDeps(t *testing.T) {
	st := testStore(t)
	_ = st.SetGlobalKey("0123456789abcdef0123456789abcdef")
	useFakeSteam(t, cannedFake())
	ini := writeINI(t, "WorkshopItems=\nMods=\n")

	if _, err := run(t, st, "mods", "add", "200", "--resolve-deps", "--file", ini); err != nil {
		t.Fatal(err)
	}
	cfg, _ := serverconfig.Load(ini)
	items := cfg.WorkshopItems()
	if len(items) != 2 || !contains(items, "100") || !contains(items, "200") {
		t.Errorf("WorkshopItems = %v; want 100 and 200 (dep resolved)", items)
	}
	if mods := cfg.Mods(); !contains(mods, "CoreLib") || !contains(mods, "Weapons") {
		t.Errorf("Mods = %v; want CoreLib and Weapons", mods)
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

func TestModsAddDryRunDoesNotWrite(t *testing.T) {
	st := testStore(t)
	_ = st.SetGlobalKey("0123456789abcdef0123456789abcdef")
	useFakeSteam(t, cannedFake())
	const original = "WorkshopItems=\nMods=\n"
	ini := writeINI(t, original)

	out, err := run(t, st, "mods", "add", "200", "--resolve-deps", "--dry-run", "--file", ini, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got resolveJSON
	if uerr := json.Unmarshal([]byte(out), &got); uerr != nil {
		t.Fatalf("unmarshal %q: %v", out, uerr)
	}
	if !got.DryRun {
		t.Errorf("dryRun = false; want true")
	}
	if !contains(got.AddWorkshopItems, "100") || !contains(got.AddWorkshopItems, "200") {
		t.Errorf("addWorkshopItems = %v; want 100 and 200", got.AddWorkshopItems)
	}
	data, _ := os.ReadFile(ini)
	if string(data) != original {
		t.Errorf("file changed under --dry-run: %q", data)
	}
}

func TestSetDryRunDoesNotWrite(t *testing.T) {
	st := testStore(t)
	ini := writeINI(t, "PublicName=old\nMaxPlayers=16\n")

	out, err := run(t, st, "set", "name", "new", "--dry-run", "--file", ini, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got setPreviewJSON
	if uerr := json.Unmarshal([]byte(out), &got); uerr != nil {
		t.Fatalf("unmarshal %q: %v", out, uerr)
	}
	if got.Old != "old" || got.New != "new" || !got.DryRun {
		t.Errorf("preview = %+v", got)
	}
	data, _ := os.ReadFile(ini)
	if string(data) != "PublicName=old\nMaxPlayers=16\n" {
		t.Errorf("file changed under --dry-run: %q", data)
	}
}

func TestDoctorClean(t *testing.T) {
	st := testStore(t)
	_ = st.SetGlobalKey("0123456789abcdef0123456789abcdef")
	useFakeSteam(t, cannedFake())
	// 100 is installed with its mod id; no missing deps -> clean.
	ini := writeINI(t, "WorkshopItems=100\nMods=CoreLib\n")

	out, err := run(t, st, "doctor", "--file", ini, "--json")
	if err != nil {
		t.Fatalf("doctor should pass on a clean config; err=%v out=%q", err, out)
	}
	var got doctorJSON
	if uerr := json.Unmarshal([]byte(out), &got); uerr != nil {
		t.Fatalf("unmarshal %q: %v", out, uerr)
	}
	if !got.OK {
		t.Errorf("ok = false; want true. checks=%+v", got.Checks)
	}
}

func TestDoctorValidationError(t *testing.T) {
	st := testStore(t)
	_ = st.SetGlobalKey("0123456789abcdef0123456789abcdef")
	useFakeSteam(t, cannedFake())
	// 200 requires 100, which is not installed -> validation error.
	ini := writeINI(t, "WorkshopItems=200\nMods=Weapons\n")

	out, err := run(t, st, "doctor", "--file", ini, "--json")
	if err == nil {
		t.Errorf("doctor should exit non-zero on a validation error; out=%q", out)
	}
	var got doctorJSON
	if uerr := json.Unmarshal([]byte(out), &got); uerr != nil {
		t.Fatalf("unmarshal %q: %v", out, uerr)
	}
	if got.OK {
		t.Errorf("ok = true; want false")
	}
}

func TestDoctorOfflineSkipsValidation(t *testing.T) {
	st := testStore(t)
	_ = st.SetGlobalKey("0123456789abcdef0123456789abcdef")
	useFakeSteam(t, cannedFake())
	ini := writeINI(t, "WorkshopItems=200\nMods=Weapons\n")

	out, err := run(t, st, "doctor", "--file", ini, "--offline", "--json")
	if err != nil {
		t.Errorf("offline doctor should not fail on validation; err=%v", err)
	}
	if !strings.Contains(out, "\"validation\"") || !strings.Contains(out, "\"skip\"") {
		t.Errorf("expected validation skip in %q", out)
	}
}

func TestDoctorBadFile(t *testing.T) {
	st := testStore(t)
	out, err := run(t, st, "doctor", "--file", "/no/such/server.ini", "--json")
	if err == nil {
		t.Errorf("doctor should exit non-zero when the config cannot load; out=%q", out)
	}
}

func TestModsRemoveDryRunDoesNotWrite(t *testing.T) {
	st := testStore(t)
	_ = st.SetGlobalKey("0123456789abcdef0123456789abcdef") // item removal looks up the item's mods
	useFakeSteam(t, cannedFake())
	ini := writeINI(t, "WorkshopItems=100;200\nMods=CoreLib;Weapons\n")

	out, err := run(t, st, "mods", "remove", "100", "CoreLib", "--dry-run", "--file", ini, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got removePreviewJSON
	if uerr := json.Unmarshal([]byte(out), &got); uerr != nil {
		t.Fatalf("unmarshal %q: %v", out, uerr)
	}
	if !got.DryRun || !contains(got.RemovedItems, "100") || !contains(got.RemovedMods, "CoreLib") {
		t.Errorf("preview = %+v", got)
	}
	data, _ := os.ReadFile(ini)
	if string(data) != "WorkshopItems=100;200\nMods=CoreLib;Weapons\n" {
		t.Errorf("file changed under --dry-run: %q", data)
	}
}

func TestCompleteProfiles(t *testing.T) {
	st := testStore(t)
	ini := writeINI(t, "PublicName=x\n")
	if _, err := run(t, st, "profile", "add", "--name", "Alpha", "--file", ini); err != nil {
		t.Fatal(err)
	}
	got, _ := completeProfiles(st)(nil, nil, "")
	if !contains(got, "alpha") {
		t.Errorf("profiles completion = %v; want alpha", got)
	}
}

func TestCompleteInstalledIDs(t *testing.T) {
	st := testStore(t)
	ini := writeINI(t, "WorkshopItems=100;200\nMods=CoreLib\nMap=Springfield\n")
	cmd := newModsRemoveCmd(st)
	if err := cmd.Flags().Set("file", ini); err != nil {
		t.Fatal(err)
	}
	got, _ := cmd.ValidArgsFunction(cmd, nil, "")
	for _, want := range []string{"100", "200", "CoreLib", "Springfield"} {
		if !contains(got, want) {
			t.Errorf("installed completion missing %q in %v", want, got)
		}
	}
}

func TestCompleteConfigKeys(t *testing.T) {
	got, _ := completeConfigKeys(nil, nil, "")
	if !contains(got, "name") {
		t.Errorf("config keys completion = %v; want name", got)
	}
}

// TestModsUnpin rewrites workshop-pinned Mods= entries (which Build 42.20 reads
// as "workshopid" and never loads) in place, in the profile build's form.
func TestModsUnpin(t *testing.T) {
	st := testStore(t)
	ini := writeINI(t, "WorkshopItems=100100;200\nMods=A;100100\\CoolMod;\\B\nMap=\n")
	if _, err := st.AddProfile(store.Profile{Name: "b42", IniPath: ini, Build: "b42"}); err != nil {
		t.Fatal(err)
	}

	out, err := run(t, st, "mods", "unpin", "--profile", "b42", "--no-backup", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got unpinJSON
	if uerr := json.Unmarshal([]byte(out), &got); uerr != nil {
		t.Fatalf("unmarshal %q: %v", out, uerr)
	}
	if got.DryRun || len(got.Changes) != 1 || got.Changes[0].From != `100100\CoolMod` || got.Changes[0].To != `\CoolMod` {
		t.Errorf("unpin = %+v; want one change 100100\\CoolMod -> \\CoolMod", got)
	}
	data, _ := os.ReadFile(ini)
	if want := "WorkshopItems=100100;200\nMods=A;\\CoolMod;\\B\nMap=\n"; string(data) != want {
		t.Errorf("file = %q; want %q", data, want)
	}
}

func TestModsUnpinDryRunDoesNotWrite(t *testing.T) {
	st := testStore(t)
	body := "Mods=100100\\CoolMod\n"
	ini := writeINI(t, body)

	out, err := run(t, st, "mods", "unpin", "--dry-run", "--file", ini, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got unpinJSON
	if uerr := json.Unmarshal([]byte(out), &got); uerr != nil {
		t.Fatalf("unmarshal %q: %v", out, uerr)
	}
	// An ad-hoc --file has no build set, so the plain ID is proposed: it loads
	// on Build 41 and on Build 42.20 and later.
	if !got.DryRun || len(got.Changes) != 1 || got.Changes[0].To != "CoolMod" {
		t.Errorf("preview = %+v; want one change to CoolMod", got)
	}
	if data, _ := os.ReadFile(ini); string(data) != body {
		t.Errorf("file changed under --dry-run: %q", data)
	}
}

func TestValidateHintsUnpin(t *testing.T) {
	st := testStore(t)
	_ = st.SetGlobalKey("0123456789abcdef0123456789abcdef")
	useFakeSteam(t, cannedFake())
	ini := writeINI(t, "WorkshopItems=100\nMods=100\\CoreLib\n")

	out, err := run(t, st, "validate", "--file", ini)
	if err == nil {
		t.Errorf("a pinned entry does not load, so validate should exit non-zero; out=%q", out)
	}
	// The hint repeats the target, so running it as printed fixes this file and
	// not the default profile.
	if !strings.Contains(out, "pzmod mods unpin --file "+shellArg(ini)) {
		t.Errorf("validate should point at `pzmod mods unpin --file %s`: %q", ini, out)
	}
}

// TestModsUnpinText locks the human-readable output: one line per entry, the
// dry run says what would happen, and a real run says it saved and whether a
// backup was taken.
func TestModsUnpinText(t *testing.T) {
	st := testStore(t)
	body := "Mods=A;100\\X;\\X;200\\Y\n"
	ini := writeINI(t, body)

	out, err := run(t, st, "mods", "unpin", "--file", ini, "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`100\X would be dropped (X is already enabled)`,
		`200\Y -> Y`,
		"would rewrite 1 entry and drop 1 duplicate (dry run, nothing written)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("dry run output missing %q:\n%s", want, out)
		}
	}
	if data, _ := os.ReadFile(ini); string(data) != body {
		t.Errorf("file changed under --dry-run: %q", data)
	}

	out, err = run(t, st, "mods", "unpin", "--file", ini, "--no-backup")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`100\X dropped (X is already enabled)`, "rewrote 1 entry and dropped 1 duplicate", "saved (no backup)"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	// Only Mods= changes: no keys are added to the file.
	if data, _ := os.ReadFile(ini); string(data) != "Mods=A;\\X;Y\n" {
		t.Errorf("file = %q; want only Mods= rewritten", data)
	}

	// Nothing left to do.
	out, err = run(t, st, "mods", "unpin", "--file", ini)
	if err != nil || !strings.Contains(out, "no pinned entries") {
		t.Errorf("second run: err=%v out=%q; want 'no pinned entries'", err, out)
	}
}

// TestModsUnpinBackupAndB41 locks that a backup is taken by default, and that a
// Build 41 profile gets the plain mod ID.
func TestModsUnpinBackupAndB41(t *testing.T) {
	st := testStore(t)
	ini := writeINI(t, "Mods=100\\X;200\\Y\n")
	p, err := st.AddProfile(store.Profile{Name: "old", IniPath: ini, Build: "b41"})
	if err != nil {
		t.Fatal(err)
	}
	// How a Build 41 server treats a pin is unverified, so B41 copy says what
	// the entry is rather than claiming it won't load.
	if out, err := run(t, st, "mods", "list", "--profile", "old"); err != nil || !strings.Contains(out, "pinned to a Workshop ID") || strings.Contains(out, "won't load") {
		t.Errorf("B41 mods list = %q (%v); want 'pinned to a Workshop ID' and no load claim", out, err)
	}
	out, err := run(t, st, "mods", "unpin", "--profile", "old")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "rewrote 2 entries") || !strings.Contains(out, "saved (backup taken)") {
		t.Errorf("output = %q; want 'rewrote 2 entries' and 'saved (backup taken)'", out)
	}
	if data, _ := os.ReadFile(ini); string(data) != "Mods=X;Y\n" {
		t.Errorf("file = %q; want plain IDs for Build 41", data)
	}
	backups, err := st.Backups(p.ID)
	if err != nil || len(backups) != 1 {
		t.Fatalf("backups = %v, %v; want exactly one", backups, err)
	}
}

// TestDoctorPinnedOffline locks that doctor reports pinned entries without the
// Steam API: the check is purely local, and `mods unpin` fixes it offline too.
func TestDoctorPinnedOffline(t *testing.T) {
	st := testStore(t)
	ini := writeINI(t, "WorkshopItems=100\nMods=100\\CoreLib;\\Other\n")

	out, err := run(t, st, "doctor", "--file", ini, "--offline", "--json")
	if err == nil {
		t.Errorf("doctor should exit non-zero when an entry cannot load; out=%q", out)
	}
	var got doctorJSON
	if uerr := json.Unmarshal([]byte(out), &got); uerr != nil {
		t.Fatalf("unmarshal %q: %v", out, uerr)
	}
	var mods *doctorCheckJSON // the "mod-entries" check
	for i := range got.Checks {
		if got.Checks[i].Name == "mod-entries" {
			mods = &got.Checks[i]
		}
	}
	if mods == nil || mods.Status != "error" || !strings.Contains(mods.Detail, "pzmod mods unpin --file "+shellArg(ini)) {
		t.Fatalf("mods check = %+v; want an error pointing at `pzmod mods unpin --file %s`", mods, ini)
	}
	if got.OK {
		t.Error("ok = true; want false")
	}

	// A clean config passes the check.
	clean := writeINI(t, "WorkshopItems=100\nMods=\\CoreLib\n")
	if out, err := run(t, st, "doctor", "--file", clean, "--offline"); err != nil {
		t.Errorf("doctor on a clean config: err=%v out=%q", err, out)
	}
}

// TestModsListMarksPinned locks that the text listing flags entries that never
// load, the same way the TUI load-order screen does.
func TestModsListMarksPinned(t *testing.T) {
	st := testStore(t)
	ini := writeINI(t, "Mods=\\A;100\\B\n")
	out, err := run(t, st, "mods", "list", "--file", ini)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(out, "\n")
	if len(lines) < 3 || strings.Contains(lines[1], "pinned") || !strings.Contains(lines[2], `100\B  pinned, won't load`) {
		t.Errorf("mods list output:\n%s\nwant only 100\\B marked as pinned", out)
	}
	// One hint, aimed at the same target, so running it as printed fixes this file.
	if strings.Count(out, "mods unpin") != 1 || !strings.Contains(out, "hint: run `pzmod mods unpin --file "+shellArg(ini)+"` to rewrite the pinned entry") {
		t.Errorf("mods list should end with one targeted unpin hint:\n%s", out)
	}
}

func TestShellArgFor(t *testing.T) {
	cases := []struct{ goos, in, want string }{
		{"linux", "/srv/pz/servertest.ini", "/srv/pz/servertest.ini"},
		{"linux", "/srv/my server/servertest.ini", "'/srv/my server/servertest.ini'"},
		{"linux", "/srv/bob's/x.ini", `'/srv/bob'\''s/x.ini'`},
		{"linux", `C:\pz\x.ini`, `'C:\pz\x.ini'`},
		{"windows", `C:\pz\x.ini`, `C:\pz\x.ini`},
		{"windows", `C:\Program Files\pz\x.ini`, `"C:\Program Files\pz\x.ini"`},
		{"windows", `C:\Users\bob's\x.ini`, `"C:\Users\bob's\x.ini"`},
	}
	for _, c := range cases {
		if got := shellArgFor(c.goos, c.in); got != c.want {
			t.Errorf("shellArgFor(%s, %q) = %s; want %s", c.goos, c.in, got, c.want)
		}
	}
}

// TestModsAddB42WritesDeclaredPinUnpinned is the released bug end to end: on a
// Build 42 profile, a Workshop page that declares its mod ID pinned
// ("100100\CoolMod") must be written as "\CoolMod", and re-adding an item
// whose entry is already pinned rewrites it in place and says so.
func TestModsAddB42WritesDeclaredPinUnpinned(t *testing.T) {
	st := testStore(t)
	_ = st.SetGlobalKey("0123456789abcdef0123456789abcdef")
	useFakeSteam(t, steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100100",
			Title: "Cool Mod", Description: "Workshop ID: 100100\nMod ID: 100100\\CoolMod\n"},
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "200200",
			Title: "Other Mod", Description: "Mod ID: Other\n"},
	))
	ini := writeINI(t, "WorkshopItems=200200\nMods=First;200200\\Other;Last\nMap=\n")
	if _, err := st.AddProfile(store.Profile{Name: "b42", IniPath: ini, Build: "b42"}); err != nil {
		t.Fatal(err)
	}

	out, err := run(t, st, "mods", "add", "100100", "200200", "--profile", "b42", "--no-backup")
	if err != nil {
		t.Fatalf("mods add: %v\n%s", err, out)
	}
	if !strings.Contains(out, "fixed 1 pinned Mods= entry") {
		t.Errorf("output should report the repair:\n%s", out)
	}
	data, _ := os.ReadFile(ini)
	if want := "WorkshopItems=200200;100100\nMods=First;\\Other;Last;\\CoolMod\nMap=\n"; string(data) != want {
		t.Errorf("file = %q; want %q", data, want)
	}
}

func TestModsUnpinJSONNoChanges(t *testing.T) {
	st := testStore(t)
	body := "Mods=\\A;B\n"
	ini := writeINI(t, body)
	out, err := run(t, st, "mods", "unpin", "--file", ini, "--json")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out) != "{\n  \"changes\": [],\n  \"dryRun\": false\n}" {
		t.Errorf("unpin --json with nothing to do = %q", out)
	}
	if data, _ := os.ReadFile(ini); string(data) != body {
		t.Errorf("file changed with nothing to unpin: %q", data)
	}
}

// TestModsJSONReportsPins locks the machine-readable side: mods list --json
// lists pinned entries, and mods add --json says which ones it repaired.
func TestModsJSONReportsPins(t *testing.T) {
	st := testStore(t)
	_ = st.SetGlobalKey("0123456789abcdef0123456789abcdef")
	useFakeSteam(t, steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "200200",
			Title: "Other Mod", Description: "Mod ID: Other\n"},
	))
	ini := writeINI(t, "WorkshopItems=200200\nMods=A;200200\\Other\n")

	out, err := run(t, st, "mods", "list", "--file", ini, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var list modsListJSON
	if uerr := json.Unmarshal([]byte(out), &list); uerr != nil || !reflect.DeepEqual(list.Pinned, []string{`200200\Other`}) {
		t.Fatalf("mods list --json pinned = %v (%v); want [200200\\Other]", list.Pinned, uerr)
	}

	// The text output counts the repair once, not also as a new mod.
	out, err = run(t, st, "mods", "add", "200200", "--file", ini, "--dry-run", "--resolve-deps")
	if err != nil || !strings.Contains(out, "+0 mods") || !strings.Contains(out, "would fix 1 pinned Mods= entry") {
		t.Errorf("resolve text output = %q (%v); want +0 mods and one repair line", out, err)
	}

	for _, extra := range [][]string{nil, {"--resolve-deps"}} {
		args := append([]string{"mods", "add", "200200", "--file", ini, "--dry-run", "--json"}, extra...)
		out, err = run(t, st, args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		var got struct {
			Repaired []string  `json:"repaired"`
			AddMods  *[]string `json:"addMods"` // only with --resolve-deps
		}
		if uerr := json.Unmarshal([]byte(out), &got); uerr != nil || !reflect.DeepEqual(got.Repaired, []string{`200200\Other`}) {
			t.Errorf("%v: repaired = %v (%v); want [200200\\Other]\n%s", extra, got.Repaired, uerr, out)
		}
		if got.AddMods != nil && len(*got.AddMods) != 0 {
			t.Errorf("%v: addMods = %v; a repair is listed under repaired only", extra, *got.AddMods)
		}
	}
}

// TestModsUnpinNotesUninstalledItem locks the cue for a pin left behind by an
// item that was removed: the rewrite alone will not make that mod load.
func TestModsUnpinNotesUninstalledItem(t *testing.T) {
	st := testStore(t)
	ini := writeINI(t, "WorkshopItems=100\nMods=100\\A;999\\Ghost\n")
	out, err := run(t, st, "mods", "unpin", "--file", ini, "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `999\Ghost -> Ghost (Workshop item 999 is not installed)`) || strings.Contains(out, "item 100 is not installed") {
		t.Errorf("unpin output:\n%s\nwant a not-installed note on 999\\Ghost only", out)
	}
}

// TestModsAddResolveCleansDeadTwinPin locks the CLI resolver path for a dead
// pin whose mod already loads from another entry: it is dropped and reported.
func TestModsAddResolveCleansDeadTwinPin(t *testing.T) {
	st := testStore(t)
	_ = st.SetGlobalKey("0123456789abcdef0123456789abcdef")
	useFakeSteam(t, steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100",
			Title: "Core Library", Description: "Mod ID: CoreLib\n"},
	))
	ini := writeINI(t, "WorkshopItems=100\nMods=100\\CoreLib;A;\\CoreLib\n")
	out, err := run(t, st, "mods", "add", "100", "--resolve-deps", "--file", ini, "--no-backup")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "+0 mods") || !strings.Contains(out, "fixed 1 pinned Mods= entry") {
		t.Errorf("output = %q; want +0 mods and one fix line", out)
	}
	if data, _ := os.ReadFile(ini); string(data) != "WorkshopItems=100\nMods=A;\\CoreLib\n" {
		t.Errorf("file = %q; want the dead pin dropped and nothing else changed", data)
	}
}

// writeContentDir lays out a Build 42 Workshop content folder holding item's mods.
func writeContentDir(t *testing.T, item string, ids ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, id := range ids {
		dir := filepath.Join(root, item, "mods", id, "42")
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "mod.info"), []byte("id="+id+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func footerlessFake() steam.API {
	return steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "3453580134",
			Title: "Right Click To Wear", Description: "Right click on any wearable item to equip it.\n"},
	)
}

// TestValidateReadsModInfoWithWorkshopPath is #41 from the CLI: with
// --workshop-path the mod ID comes from mod.info, so a correctly configured
// server validates clean; without it, validate says how to point pzmod there.
func TestValidateReadsModInfoWithWorkshopPath(t *testing.T) {
	st := testStore(t)
	_ = st.SetGlobalKey("0123456789abcdef0123456789abcdef")
	useFakeSteam(t, footerlessFake())
	ini := writeINI(t, "WorkshopItems=3453580134\nMods=\\DELRAN_CLICK_TO_WEAR\n")
	content := writeContentDir(t, "3453580134", "DELRAN_CLICK_TO_WEAR")

	out, err := run(t, st, "validate", "--file", ini)
	if err != nil {
		t.Fatalf("warnings only, so validate should pass: %v\n%s", err, out)
	}
	if !strings.Contains(out, "declares no Mod ID on its Workshop page") ||
		!strings.Contains(out, "hint: point pzmod at the server's Workshop content folder") ||
		!strings.Contains(out, "--file "+shellArg(ini)+" --workshop-path <folder>") {
		t.Errorf("without a content folder, validate should explain and hint:\n%s", out)
	}

	out, err = run(t, st, "validate", "--file", ini, "--workshop-path", content)
	if err != nil || !strings.Contains(out, "no problems found") {
		t.Errorf("with the content folder the config is clean; err=%v\n%s", err, out)
	}

	// A profile whose saved folder isn't there gets one hint, not two.
	p, err := st.AddProfile(store.Profile{Name: "fresh", IniPath: ini, Build: "b42", WorkshopContentPath: filepath.Join(content, "not-yet")})
	if err != nil {
		t.Fatal(err)
	}
	out, err = run(t, st, "validate", "--profile", p.ID)
	if err != nil {
		t.Fatalf("validate: %v\n%s", err, out)
	}
	if strings.Count(out, "hint:") != 1 || !strings.Contains(out, "once it's there") {
		t.Errorf("a missing saved folder should give one hint:\n%s", out)
	}
}

func TestProfileEdit(t *testing.T) {
	st := testStore(t)
	ini := writeINI(t, "Mods=\n")
	p, err := st.AddProfile(store.Profile{Name: "srv", IniPath: ini, Build: "b42"})
	if err != nil {
		t.Fatal(err)
	}
	content := t.TempDir()

	if out, err := run(t, st, "profile", "edit", p.ID, "--workshop-path", content); err != nil || !strings.Contains(out, "updated profile "+p.ID) {
		t.Fatalf("edit: %v\n%s", err, out)
	}
	got, _ := st.Profile(p.ID)
	if got.WorkshopContentPath != content || got.Build != "b42" || got.Name != "srv" || got.IniPath != ini {
		t.Errorf("profile = %+v; want only the Workshop path changed", got)
	}

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--build", "b43"}, "unknown build"},
		{[]string{"--name", " "}, "--name cannot be empty"},
		{nil, "nothing to change"},
	} {
		if _, err := run(t, st, append([]string{"profile", "edit", p.ID}, c.args...)...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("edit %v: err = %v; want %q", c.args, err, c.want)
		}
	}

	// A fresh server creates its content folder on its first download, so
	// a folder that isn't there yet is kept, with a note.
	missing := filepath.Join(content, "missing")
	if out, err := run(t, st, "profile", "edit", p.ID, "--workshop-path", missing); err != nil || !strings.Contains(out, "doesn't exist yet") {
		t.Errorf("edit to a folder not created yet: err=%v out=%q; want it kept with a note", err, out)
	}
	if got, _ := st.Profile(p.ID); got.WorkshopContentPath != missing {
		t.Errorf("stored folder = %q; want %q", got.WorkshopContentPath, missing)
	}
	if _, err := run(t, st, "profile", "edit", p.ID, "--workshop-path", ini); err == nil || !strings.Contains(err.Error(), "is a file, not a folder") {
		t.Errorf("a file as --workshop-path: err = %v; want it rejected", err)
	}
	if _, err := run(t, st, "profile", "add", "--name", "x", "--file", ini, "--workshop-path", ini); err == nil || !strings.Contains(err.Error(), "is a file, not a folder") {
		t.Errorf("profile add with a file as --workshop-path: err = %v; want it rejected", err)
	}

	if _, err := run(t, st, "profile", "edit", p.ID, "--workshop-path", "", "--build", ""); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.Profile(p.ID); got.WorkshopContentPath != "" || got.Build != "" {
		t.Errorf("clearing: profile = %+v; want no Workshop path and no build", got)
	}
}

func TestDoctorWorkshopContent(t *testing.T) {
	st := testStore(t)
	ini := writeINI(t, "WorkshopItems=3453580134\nMods=\\DELRAN_CLICK_TO_WEAR\n")
	content := writeContentDir(t, "3453580134", "DELRAN_CLICK_TO_WEAR")
	check := func(args ...string) doctorCheckJSON {
		t.Helper()
		out, _ := run(t, st, append([]string{"doctor", "--file", ini, "--offline", "--json"}, args...)...)
		var got doctorJSON
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("unmarshal %q: %v", out, err)
		}
		for _, c := range got.Checks {
			if c.Name == "workshop-content" {
				return c
			}
		}
		t.Fatalf("no workshop-content check in %+v", got.Checks)
		return doctorCheckJSON{}
	}
	if c := check("--workshop-path", content); c.Status != "ok" || !strings.Contains(c.Detail, "1 of 1 installed items") {
		t.Errorf("set and populated = %+v", c)
	}
	if c := check("--workshop-path", t.TempDir()); c.Status != "warn" || !strings.Contains(c.Detail, "none of the 1 installed items") {
		t.Errorf("set but wrong folder = %+v", c)
	}
	// A mistyped --workshop-path is an error up front, not a folder that
	// makes every item look "not downloaded".
	out, err := run(t, st, "doctor", "--file", ini, "--offline", "--workshop-path", filepath.Join(content, "missing"))
	if err == nil || !strings.Contains(out, "no Workshop content folder at") {
		t.Errorf("mistyped --workshop-path: err=%v out=%q; want it rejected", err, out)
	}

	// A profile's saved folder that has since gone away (an unmounted disk)
	// is reported by the check itself.
	gone := t.TempDir()
	p, perr := st.AddProfile(store.Profile{Name: "gone", IniPath: ini, Build: "b42", WorkshopContentPath: gone})
	if perr != nil {
		t.Fatal(perr)
	}
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	out, _ = run(t, st, "doctor", "--profile", p.ID, "--offline", "--json")
	var got doctorJSON
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("unmarshal %q: %v", out, err)
	}
	found := false
	for _, c := range got.Checks {
		if c.Name == "workshop-content" && c.Status == "warn" && strings.Contains(c.Detail, "isn't there (yet)") {
			found = true
		}
	}
	if !found {
		t.Errorf("checks = %+v; want a workshop-content warning that the folder isn't there", got.Checks)
	}

	if _, err := run(t, st, "validate", "--file", ini, "--workshop-path", filepath.Join(content, "missing")); err == nil || !strings.Contains(err.Error(), "no Workshop content folder at") {
		t.Errorf("validate with a mistyped --workshop-path: err = %v; want it rejected", err)
	}
	if _, err := run(t, st, "--workshop-path", content); err == nil || !strings.Contains(err.Error(), "needs --file or --profile") {
		t.Errorf("bare pzmod --workshop-path: err = %v; want it rejected", err)
	}
}

// TestModsShowReportsModInfo locks the JSON agents rely on: where the IDs came
// from, and which extras are not added by default.
func TestModsShowReportsModInfo(t *testing.T) {
	st := testStore(t)
	_ = st.SetGlobalKey("0123456789abcdef0123456789abcdef")
	useFakeSteam(t, steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100",
			Title: "With extras", Description: "Mod ID: Main\n"},
	))
	content := writeContentDir(t, "100", "Main", "Main_test")
	out, err := run(t, st, "mods", "show", "100", "--workshop-path", content, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got modShowResultJSON
	if uerr := json.Unmarshal([]byte(out), &got); uerr != nil || len(got.Items) != 1 {
		t.Fatalf("unmarshal %q: %v", out, uerr)
	}
	it := got.Items[0]
	if !reflect.DeepEqual(it.ModIDs, []string{"Main"}) || it.ModIDsFrom != "mod.info" || !reflect.DeepEqual(it.OptionalIDs, []string{"Main_test"}) {
		t.Errorf("mods show = %+v; want Main from mod.info, Main_test optional", it)
	}
}

// TestModsAddUsesModInfo locks the default (shallow) add path: optional extras
// stay off, and with no build set a mod folder contributes one ID (its Build 42
// choice) rather than both builds' IDs, only one of which can be real.
func TestModsAddUsesModInfo(t *testing.T) {
	st := testStore(t)
	_ = st.SetGlobalKey("0123456789abcdef0123456789abcdef")
	useFakeSteam(t, steamtest.New(
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "100",
			Title: "With extras", Description: "Mod ID: Main\n"},
		steam.WorkshopItem{Result: 1, FileType: steam.FileTypeMod, PublishedFileID: "200",
			Title: "Renamed for B42", Description: "Prose only.\n"},
	))
	content := writeContentDir(t, "100", "Main", "Main_test")
	versioned := filepath.Join(content, "200", "mods", "Renamed")
	if err := os.MkdirAll(filepath.Join(versioned, "42"), 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(versioned, "mod.info"), []byte("id=OldName\n"), 0644)
	_ = os.WriteFile(filepath.Join(versioned, "42", "mod.info"), []byte("id=NewName\n"), 0644)

	ini := writeINI(t, "WorkshopItems=\nMods=\nMap=\n")
	out, err := run(t, st, "mods", "add", "100", "200", "--file", ini, "--workshop-path", content, "--no-backup")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "Renamed for B42 has different mod IDs per game build: added NewName, OldName left off") ||
		!strings.Contains(out, "pzmod profile add --name <name> --file "+shellArg(ini)+" --build <b41|b42>") {
		t.Errorf("mods add should say it picked one build's ID:\n%s", out)
	}
	if data, _ := os.ReadFile(ini); string(data) != "WorkshopItems=100;200\nMods=Main;NewName\nMap=\n" {
		t.Errorf("file = %q; want Main and NewName only", data)
	}
	if !strings.Contains(out, "mods: Main, NewName") {
		t.Errorf("mods add should name the mod IDs it wrote:\n%s", out)
	}
	// A dry run shows the same note; adding again notes nothing new.
	ini2 := writeINI(t, "WorkshopItems=\nMods=\nMap=\n")
	if out, _ := run(t, st, "mods", "add", "200", "--file", ini2, "--workshop-path", content, "--dry-run"); !strings.Contains(out, "would add NewName, OldName left off") {
		t.Errorf("dry run should note the per-build pick:\n%s", out)
	}
	if out, err := run(t, st, "mods", "add", "200", "--file", ini, "--workshop-path", content, "--no-backup"); err != nil || strings.Contains(out, "different mod IDs per game build") {
		t.Errorf("re-adding an enabled item should succeed and note nothing: err=%v\n%s", err, out)
	}

	// JSON lists them too; an ID already enabled is not listed again.
	ini = writeINI(t, "WorkshopItems=\nMods=Main\nMap=\n")
	out, err = run(t, st, "mods", "add", "100", "200", "--file", ini, "--workshop-path", content, "--no-backup", "--json")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var got shallowAddJSON
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("unmarshal %q: %v", out, err)
	}
	if !reflect.DeepEqual(got.AddMods, []string{"NewName"}) || got.AddMaps == nil {
		t.Errorf("addMods = %v, addMaps = %v; want [NewName] and []", got.AddMods, got.AddMaps)
	}
}
