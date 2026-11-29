package cli

import (
	"fmt"
	"strings"

	"github.com/kldzj/pzmod/internal/pathutil"
	"github.com/kldzj/pzmod/pkg/build"
	"github.com/kldzj/pzmod/pkg/store"
	"github.com/spf13/cobra"
)

func newProfileCmd(st *store.Store) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "profile",
		Short: "Manage server profiles",
	}
	cmd.AddCommand(
		newProfileListCmd(st),
		newProfileAddCmd(st),
		newProfileEditCmd(st),
		newProfileRemoveCmd(st),
		newProfileUseCmd(st),
		newProfileShowCmd(st),
	)
	return cmd
}

func newProfileListCmd(st *store.Store) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List profiles",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			profiles, err := st.Profiles()
			if err != nil {
				return err
			}
			def, _ := st.DefaultProfile()
			if jsonEnabled(cmd) {
				out := profileListJSON{Profiles: make([]profileJSON, 0, len(profiles)), DefaultID: def.ID}
				for _, p := range profiles {
					out.Profiles = append(out.Profiles, profileJSON{Profile: p, Default: p.ID == def.ID})
				}
				return emitJSON(cmd, out)
			}
			if len(profiles) == 0 {
				cmd.Println(styleMuted.Render("no profiles yet - add one with `pzmod profile add`"))
				return nil
			}
			for _, p := range profiles {
				marker := "  "
				if p.ID == def.ID {
					marker = styleOK.Render("* ")
				}
				cmd.Printf("%s%s  %s  %s\n", marker, p.ID, styleMuted.Render(pathutil.Abbreviate(p.IniPath)), buildBadge(p.Build))
			}
			return nil
		},
	}
}

func newProfileAddCmd(st *store.Store) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "add",
		Short: "Add a profile",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			name, _ := cmd.Flags().GetString("name")
			file, _ := cmd.Flags().GetString("file")
			buildStr, _ := cmd.Flags().GetString("build")
			workshop, _ := cmd.Flags().GetString("workshop-path")
			if name == "" || file == "" {
				return fmt.Errorf("--name and --file are required")
			}
			file = pathutil.Expand(file)
			if !pathutil.FileExists(file) {
				return fmt.Errorf("config file not found: %s", file)
			}
			workshop, err := storedWorkshopPath(cmd, workshop)
			if err != nil {
				return err
			}
			p, err := st.AddProfile(store.Profile{
				Name:                name,
				IniPath:             file,
				Build:               buildStr,
				WorkshopContentPath: workshop,
			})
			if err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return emitJSON(cmd, p)
			}
			cmd.Println(styleOK.Render("added profile"), p.ID)
			return nil
		},
	}
	cmd.Flags().String("name", "", "display name")
	cmd.Flags().StringP("file", "f", "", "path to servertest.ini")
	cmd.Flags().String("build", "", "game build: b41 or b42")
	cmd.Flags().String("workshop-path", "", "server's Workshop content folder (.../steamapps/workshop/content/108600), to read mod IDs from mod.info")
	return cmd
}

func newProfileEditCmd(st *store.Store) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "edit [id]",
		Short: "Change a profile's name, config file, build or Workshop content folder",
		Long: "Change a profile (the default one when no id is given). Only the flags you pass\n" +
			"change; pass --workshop-path \"\" to clear the Workshop content folder.\n\n" +
			"The Workshop content folder is where the server downloads mods\n" +
			"(.../steamapps/workshop/content/108600). With it set, pzmod reads each mod's ID\n" +
			"from its mod.info, which the game itself loads, instead of trusting the Workshop page.",
		Example: "  pzmod profile edit my-server --workshop-path ~/pzserver/steamapps/workshop/content/108600\n" +
			"  pzmod profile edit --build b42",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var p store.Profile
			var err error
			if len(args) == 1 {
				p, err = st.Profile(args[0])
			} else {
				p, err = st.DefaultProfile()
			}
			if err != nil {
				return err
			}
			changed := false
			if cmd.Flags().Changed("name") {
				name, _ := cmd.Flags().GetString("name")
				if strings.TrimSpace(name) == "" {
					return fmt.Errorf("--name cannot be empty")
				}
				p.Name, changed = name, true
			}
			if cmd.Flags().Changed("file") {
				file, _ := cmd.Flags().GetString("file")
				file = pathutil.Expand(file)
				if !pathutil.FileExists(file) {
					return fmt.Errorf("config file not found: %s", file)
				}
				p.IniPath, changed = file, true
			}
			if cmd.Flags().Changed("build") {
				b, _ := cmd.Flags().GetString("build")
				if b != "" && build.Parse(b) == build.Unknown {
					return fmt.Errorf("unknown build %q (use b41, b42, or \"\" for unspecified)", b)
				}
				p.Build, changed = string(build.Parse(b)), true
			}
			if cmd.Flags().Changed("workshop-path") {
				v, _ := cmd.Flags().GetString("workshop-path")
				wp, werr := storedWorkshopPath(cmd, v)
				if werr != nil {
					return werr
				}
				p.WorkshopContentPath, changed = wp, true
			}
			if !changed {
				return fmt.Errorf("nothing to change: pass --name, --file, --build or --workshop-path")
			}
			if err := st.UpdateProfile(p); err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				def, _ := st.DefaultProfile()
				return emitJSON(cmd, profileJSON{Profile: p, Default: p.ID == def.ID})
			}
			cmd.Println(styleOK.Render("updated profile"), p.ID)
			return nil
		},
	}
	cmd.Flags().String("name", "", "display name")
	cmd.Flags().StringP("file", "f", "", "path to servertest.ini")
	cmd.Flags().String("build", "", "game build: b41, b42, or \"\" for unspecified")
	cmd.Flags().String("workshop-path", "", "server's Workshop content folder (\"\" clears it)")
	cmd.MarkFlagFilename("file", "ini")
	cmd.MarkFlagDirname("workshop-path")
	cmd.ValidArgsFunction = completeProfiles(st)
	return cmd
}

func newProfileRemoveCmd(st *store.Store) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "remove <id>",
		Short: "Remove a profile",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.RemoveProfile(args[0]); err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return emitJSON(cmd, map[string]string{"removed": args[0]})
			}
			cmd.Println(styleOK.Render("removed profile"), args[0])
			return nil
		},
	}
	cmd.ValidArgsFunction = completeProfiles(st)
	return cmd
}

func newProfileUseCmd(st *store.Store) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "use <id>",
		Short: "Set the default profile",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.SetDefaultProfile(args[0]); err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return emitJSON(cmd, map[string]string{"defaultId": args[0]})
			}
			cmd.Println(styleOK.Render("default profile is now"), args[0])
			return nil
		},
	}
	cmd.ValidArgsFunction = completeProfiles(st)
	return cmd
}

func newProfileShowCmd(st *store.Store) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "show [id]",
		Short: "Show profile details",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var p store.Profile
			var err error
			if len(args) == 1 {
				p, err = st.Profile(args[0])
			} else {
				p, err = st.DefaultProfile()
			}
			if err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				def, _ := st.DefaultProfile()
				return emitJSON(cmd, profileJSON{Profile: p, Default: p.ID == def.ID})
			}
			cmd.Printf("ID:            %s\n", p.ID)
			cmd.Printf("Name:          %s\n", p.Name)
			cmd.Printf("Config:        %s\n", pathutil.Abbreviate(p.IniPath))
			cmd.Printf("Build:         %s\n", buildBadge(p.Build))
			if p.WorkshopContentPath != "" {
				cmd.Printf("Workshop path: %s\n", pathutil.Abbreviate(p.WorkshopContentPath))
			}
			return nil
		},
	}
	cmd.ValidArgsFunction = completeProfiles(st)
	return cmd
}

func buildBadge(b string) string {
	switch b {
	case "b41":
		return styleInfo.Render("[B41]")
	case "b42":
		return styleWarn.Render("[B42]")
	default:
		return styleMuted.Render("[build?]")
	}
}
