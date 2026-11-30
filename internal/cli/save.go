package cli

import (
	"errors"
	"fmt"

	"github.com/kldzj/pzmod/pkg/serverconfig"
	"github.com/kldzj/pzmod/pkg/service"
	"github.com/spf13/cobra"
)

// saveConfig writes a command's edit to cfg's file, taking the pre-save backup
// first unless --no-backup is set. If the file changed on disk since the
// command read it (an editor, the game server), the changes are merged per
// key; when saving would overwrite some of them, the command fails before
// taking the backup and writes nothing.
func saveConfig(cmd *cobra.Command, svc *service.Services, t target, cfg *serverconfig.Config, note string) error {
	if err := cfg.CheckDisk(); err != nil {
		return rerunHint(err)
	}
	if noBackup, _ := cmd.Flags().GetBool("no-backup"); !noBackup {
		if _, err := svc.SnapshotProfile(t.profile, note, "auto"); err != nil {
			return err
		}
	}
	return rerunHint(cfg.Save())
}

// rerunHint tells the user what to do about a save refused because the file
// changed underneath the command.
func rerunHint(err error) error {
	var ce *serverconfig.ChangedOnDiskError
	switch {
	case errors.As(err, &ce) && len(ce.Missing) > 0:
		return fmt.Errorf("%w. Running the command again accepts the file as it is now; "+
			"if it was cut short, restore a backup first (pzmod backup list, pzmod backup restore <id>)", err)
	case errors.Is(err, serverconfig.ErrChangedOnDisk):
		return fmt.Errorf("%w (run the command again)", err)
	}
	return err
}
