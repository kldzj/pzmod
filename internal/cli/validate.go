package cli

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/kldzj/pzmod/internal/pathutil"
	"github.com/kldzj/pzmod/pkg/domain"
	"github.com/kldzj/pzmod/pkg/store"
	"github.com/spf13/cobra"
)

func newValidateCmd(st *store.Store) *cobra.Command {
	cmd := &cobra.Command{
		Use:           "validate",
		Short:         "Validate mods and dependencies (exits non-zero on errors)",
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, args []string) error {
			t, err := resolveTarget(cmd, st)
			if err != nil {
				return err
			}
			svc, err := t.servicesWithSteam(st)
			if err != nil {
				return err
			}
			cfg, err := t.config()
			if err != nil {
				return err
			}

			report, err := svc.Validate(cmd.Context(), cfg.ServerMods(), t.build())
			if err != nil {
				return err
			}

			findings := report.Sorted()

			if jsonEnabled(cmd) {
				out := validateJSON{Findings: make([]findingJSON, 0, len(findings)), OK: !report.HasErrors()}
				for _, f := range findings {
					out.Findings = append(out.Findings, findingJSON{
						Severity:    f.Severity.String(),
						Code:        f.Code,
						Subject:     f.Subject,
						Message:     f.Message,
						Replacement: f.Replacement,
					})
				}
				out.Summary.Errors = report.Count(domain.SeverityError)
				out.Summary.Warnings = report.Count(domain.SeverityWarning)
				out.Summary.Info = report.Count(domain.SeverityInfo)
				if err := emitJSON(cmd, out); err != nil {
					return err
				}
				if report.HasErrors() {
					return fmt.Errorf("validation failed with %d error(s)", report.Count(domain.SeverityError))
				}
				return nil
			}

			if len(findings) == 0 {
				cmd.Println(styleOK.Render("OK") + " no problems found")
				return nil
			}
			for _, f := range findings {
				cmd.Printf("%s %s\n", severityTag(f.Severity), f.Message)
			}
			cmd.Printf("\n%d error(s), %d warning(s), %d info\n",
				report.Count(domain.SeverityError),
				report.Count(domain.SeverityWarning),
				report.Count(domain.SeverityInfo))
			for _, f := range findings {
				if f.Code == domain.CodePinnedModRef {
					cmd.Println("hint: run `" + unpinHint(cmd, t) + "` to rewrite the pinned Mods= entries")
					break
				}
			}
			folderHinted := false
			for _, f := range findings {
				if f.Code == domain.CodeContentFolder {
					cmd.Println("hint: pzmod reads mod.info from " + pathutil.Abbreviate(f.Subject) + " once it's there; to use another folder: `" + workshopHint(cmd, t, "<folder>") + "`")
					folderHinted = true
					break
				}
			}
			if !folderHinted && !pathutil.DirExists(t.profile.WorkshopContentPath) { // unset (a missing saved folder got the hint above)
				for _, f := range findings {
					if f.Code == domain.CodeNoModID {
						cmd.Println("hint: point pzmod at the server's Workshop content folder to read mod IDs from mod.info: `" +
							workshopHint(cmd, t, "<folder>") + "`")
						break
					}
				}
			}

			if report.HasErrors() {
				return fmt.Errorf("validation failed with %d error(s)", report.Count(domain.SeverityError))
			}
			return nil
		},
	}
	addTargetFlags(cmd)
	addWorkshopFlag(cmd)
	return cmd
}

// workshopHint is the command that sets the Workshop content folder for the
// target: a profile edit for a stored profile, the --workshop-path flag for an
// ad-hoc --file (it has no profile to store it in).
func workshopHint(cmd *cobra.Command, t target, folder string) string {
	if folder != "<folder>" {
		folder = shellArg(folder)
	}
	if t.adHoc {
		return cmd.CommandPath() + " --file " + shellArg(t.iniPath()) + " --workshop-path " + folder
	}
	return "pzmod profile edit " + shellArg(t.profileID()) + " --workshop-path " + folder
}

// unpinHint is the `mods unpin` command line for the same target validate ran
// against, so running it as printed never hits the default profile instead.
func unpinHint(cmd *cobra.Command, t target) string {
	hint := "pzmod mods unpin"
	if t.adHoc {
		return hint + " --file " + shellArg(t.iniPath())
	}
	if p, _ := cmd.Flags().GetString("profile"); p != "" {
		return hint + " --profile " + shellArg(p)
	}
	return hint
}

// shellArg quotes s so the printed command can be pasted into the user's shell
// as is: single quotes for a POSIX shell, double quotes on Windows (cmd.exe
// takes single quotes literally; PowerShell accepts both). s is left bare when
// it holds only characters that never need quoting there.
func shellArg(s string) string { return shellArgFor(runtime.GOOS, s) }

func shellArgFor(goos, s string) string {
	const safe = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_./:@%+=-"
	if goos == "windows" {
		if s != "" && strings.Trim(s, safe+`\`) == "" {
			return s
		}
		return `"` + s + `"` // Windows paths cannot contain a double quote
	}
	if s != "" && strings.Trim(s, safe) == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
