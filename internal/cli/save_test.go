package cli

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/kldzj/pzmod/pkg/serverconfig"
	"github.com/kldzj/pzmod/pkg/steam"
	"github.com/kldzj/pzmod/pkg/store"
)

// writesDuringFetch is a Steam fake that changes the config file while the
// command waits for the Workshop, the window in which a second pzmod command,
// an editor or the game server can save it.
type writesDuringFetch struct {
	steam.API
	path, body string
}

func (w writesDuringFetch) GetDetails(ctx context.Context, ids []string) ([]steam.WorkshopItem, []string, error) {
	if err := os.WriteFile(w.path, []byte(w.body), 0644); err != nil {
		return nil, nil, err
	}
	return w.API.GetDetails(ctx, ids)
}

// TestModsAddKeepsConcurrentEdit: a change to another key while the command
// ran is kept (it used to be overwritten with the command's stale copy).
func TestModsAddKeepsConcurrentEdit(t *testing.T) {
	st := testStore(t)
	_ = st.SetGlobalKey("0123456789abcdef0123456789abcdef")
	ini := writeINI(t, "PublicName=Old\nWorkshopItems=\nMods=\n")
	useFakeSteam(t, writesDuringFetch{API: cannedFake(), path: ini, body: "PublicName=New\nWorkshopItems=\nMods=\n"})

	if _, err := run(t, st, "mods", "add", "100", "--file", ini); err != nil {
		t.Fatal(err)
	}
	cfg, _ := serverconfig.Load(ini)
	if cfg.Name() != "New" || !contains(cfg.Mods(), "CoreLib") {
		t.Errorf("want both edits: name %q, mods %v", cfg.Name(), cfg.Mods())
	}
}

// TestModsAddRefusesConflictingEdit: the same lists changed while the command
// ran (two pzmod commands in parallel): the second writes nothing, takes no
// backup and says to run it again, instead of silently dropping the first.
func TestModsAddRefusesConflictingEdit(t *testing.T) {
	st := testStore(t)
	_ = st.SetGlobalKey("0123456789abcdef0123456789abcdef")
	ini := writeINI(t, "WorkshopItems=\nMods=\n")
	other := "WorkshopItems=999\nMods=OtherMod\n"
	useFakeSteam(t, writesDuringFetch{API: cannedFake(), path: ini, body: other})

	_, err := run(t, st, "mods", "add", "100", "--file", ini)
	if !errors.Is(err, serverconfig.ErrChangedOnDisk) || !strings.Contains(err.Error(), "run the command again") {
		t.Fatalf("err = %v; want a changed-on-disk error that says to rerun", err)
	}
	if got, _ := os.ReadFile(ini); string(got) != other {
		t.Errorf("file = %q; the other writer's edit must survive", got)
	}
	if b, _ := st.Backups(store.EphemeralProfileID(ini)); len(b) != 0 {
		t.Errorf("a refused save left %d backup(s)", len(b))
	}
}

// TestModsAddMissingKeysHint: when settings vanished from the file, rerunning
// would accept that, so the error says so and points at the backups.
func TestModsAddMissingKeysHint(t *testing.T) {
	st := testStore(t)
	_ = st.SetGlobalKey("0123456789abcdef0123456789abcdef")
	ini := writeINI(t, "PublicName=x\nPVP=true\nWorkshopItems=\nMods=\n")
	useFakeSteam(t, writesDuringFetch{API: cannedFake(), path: ini, body: "PublicName=x\n"})
	_, err := run(t, st, "mods", "add", "100", "--file", ini)
	if err == nil || !strings.Contains(err.Error(), "no longer in it") || !strings.Contains(err.Error(), "pzmod backup restore") {
		t.Fatalf("err = %v", err)
	}
}
