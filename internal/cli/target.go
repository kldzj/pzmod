package cli

import (
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/kldzj/pzmod/internal/filelock"
	"github.com/kldzj/pzmod/pkg/build"
	"github.com/kldzj/pzmod/internal/pathutil"
	"github.com/kldzj/pzmod/pkg/serverconfig"
	"github.com/kldzj/pzmod/pkg/service"
	"github.com/kldzj/pzmod/pkg/steam"
	"github.com/kldzj/pzmod/pkg/store"
	"github.com/spf13/cobra"
)

// errNoKey is returned by commands that need the Steam API but have no key.
var errNoKey = errors.New("no Steam API key set - run `pzmod api-key <key>`")

// steamFactory builds the Steam API client from a key. It is a package var so
// tests can substitute a fake.
var steamFactory = func(key string) steam.API { return steam.New(key) }

// target identifies which server config a command operates on, resolved from
// --file, --profile, or the default profile.
type target struct {
	profile store.Profile // for ad-hoc --file this is a synthetic profile
	adHoc   bool          // true when resolved from --file rather than a stored profile
}

func (t target) iniPath() string    { return t.profile.IniPath }
func (t target) profileID() string  { return t.profile.ID }
func (t target) build() build.Build { return build.Parse(t.profile.Build) }

// addTargetFlags adds the --file/--profile selector flags to a command.
func addTargetFlags(cmd *cobra.Command) {
	cmd.Flags().StringP("file", "f", "", "path to a servertest.ini (ad-hoc, no profile)")
	cmd.Flags().StringP("profile", "p", "", "named profile to operate on")
	cmd.MarkFlagFilename("file", "ini")
}

// addWorkshopFlag adds --workshop-path to a command that reads items' mod IDs:
// it points pzmod at the server's Workshop content folder for this run (needed
// with --file, and overriding a profile's own setting).
func addWorkshopFlag(cmd *cobra.Command) {
	cmd.Flags().String("workshop-path", "", "server's Workshop content folder (.../steamapps/workshop/content/108600), to read mod IDs from mod.info")
	cmd.MarkFlagDirname("workshop-path")
}

// resolveTarget picks the target from flags, falling back to the default
// profile, and applies --workshop-path when given.
func resolveTarget(cmd *cobra.Command, st *store.Store) (target, error) {
	t, err := resolveTargetProfile(cmd, st)
	if err != nil {
		return t, err
	}
	if f := cmd.Flags().Lookup("workshop-path"); f != nil && f.Value.String() != "" {
		wp, err := workshopPathFlag(f.Value.String())
		if err != nil {
			return t, err
		}
		t.profile.WorkshopContentPath = wp
	}
	return t, nil
}

// workshopPathFlag expands a --workshop-path value and checks that the folder
// exists, so a typo is an error rather than every item reading as "not
// downloaded".
func workshopPathFlag(v string) (string, error) {
	wp := pathutil.Expand(v)
	if wp != "" && !pathutil.DirExists(wp) {
		return "", fmt.Errorf("no Workshop content folder at %s", wp)
	}
	return wp, nil
}

// storedWorkshopPath expands a --workshop-path value a profile will keep. A
// fresh server creates its content folder on its first mod download, so a
// folder that isn't there yet is kept, with a note on stderr (validate and
// doctor keep reporting it until it exists, so a typo still shows).
func storedWorkshopPath(cmd *cobra.Command, v string) (string, error) {
	wp := pathutil.Expand(v)
	if pathutil.FileExists(wp) {
		return "", fmt.Errorf("--workshop-path is a file, not a folder: %s", pathutil.Abbreviate(wp))
	}
	if wp != "" && !pathutil.DirExists(wp) {
		cmd.PrintErrf("%s %s doesn't exist yet; pzmod reads mod.info from it once the server has downloaded mods there\n",
			styleWarn.Render("note:"), pathutil.Abbreviate(wp))
	}
	return wp, nil
}

func resolveTargetProfile(cmd *cobra.Command, st *store.Store) (target, error) {
	file, _ := cmd.Flags().GetString("file")
	profileName, _ := cmd.Flags().GetString("profile")

	switch {
	case file != "":
		abs := pathutil.Expand(file)
		return target{
			adHoc:   true,
			profile: store.Profile{ID: store.EphemeralProfileID(abs), Name: filepath.Base(abs), IniPath: abs},
		}, nil
	case profileName != "":
		p, err := st.Profile(profileName)
		if err != nil {
			return target{}, err
		}
		return target{profile: p}, nil
	default:
		p, err := st.DefaultProfile()
		if err != nil {
			return target{}, errors.New("no --file or --profile given and no default profile is set")
		}
		return target{profile: p}, nil
	}
}

// lockWait is how long a command that changes the config waits for another
// pzmod command changing the same file to finish.
const lockWait = 2 * time.Minute

// lockForEdit takes pzmod's lock on the target's servertest.ini, for a command
// that changes it or its backups: call it before reading the config and
// release when done. pzmod commands run at the same time on one file then take
// turns instead of overwriting each other. Dry runs and read-only commands
// don't take it. When the lock can't be taken at all, a note says so and the
// command goes ahead (the config's merge-on-save still applies).
func (t target) lockForEdit(cmd *cobra.Command, st *store.Store) (release func(), err error) {
	return lockPath(cmd, st, t.iniPath())
}

// lockPath is lockForEdit for any config file pzmod is about to write.
func lockPath(cmd *cobra.Command, st *store.Store, path string) (release func(), err error) {
	release, err = filelock.LockConfig(cmd.Context(), st.Root(), path, lockWait)
	switch {
	case errors.Is(err, filelock.ErrBusy):
		return nil, fmt.Errorf("%w (%s); try again when it has finished", err, path)
	case errors.Is(err, filelock.ErrUnavailable):
		cmd.PrintErrf("note: %v; going ahead without it\n", err)
		return func() {}, nil
	}
	return release, err
}

// config loads the target's servertest.ini.
func (t target) config() (*serverconfig.Config, error) {
	return serverconfig.Load(t.iniPath())
}

// services builds a Services aggregate for the target. The steam client is
// constructed with the resolved key (which may be empty for offline commands).
func (t target) services(st *store.Store) *service.Services {
	key, _ := st.APIKey(t.profileID())
	svc := service.New(steamFactory(key), st)
	svc.ContentPath, svc.Build = t.profile.WorkshopContentPath, t.build()
	return svc
}

// servicesWithSteam is like services but errors when no API key is configured,
// for commands that must reach the Steam API.
func (t target) servicesWithSteam(st *store.Store) (*service.Services, error) {
	if !st.HasAPIKey(t.profileID()) {
		return nil, errNoKey
	}
	return t.services(st), nil
}
