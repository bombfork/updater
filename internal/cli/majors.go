package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/bombfork/updater/internal/update"
)

func newMajorsCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "majors",
		Short: "List the major updates available",
		Long: `List the major updates available.

For each managed instance, list the dependencies it requires itself for which
a newer major exists: the ones "updater run" opens a pull request for. Those
the configuration pins or lists under no_major are left out.

Nothing is changed. Each line shows the instance, the dependency, and the
majors it would move between.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := repoRoot(cmd)
			if err != nil {
				return err
			}
			plan, _, err := planFor(root)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			found := false
			for _, target := range plan.Targets {
				majors, err := update.Majors(cmd.Context(), root, target)
				if err != nil {
					return err
				}
				for _, major := range majors {
					found = true
					if _, err := fmt.Fprintf(out, "%s\t%s\t%s -> %s\n", target.Instance.Scope(), major.Dependency, major.From, major.To); err != nil {
						return err
					}
				}
			}
			if !found {
				_, err := fmt.Fprintln(out, "no major update available")
				return err
			}
			return nil
		},
	}
}
