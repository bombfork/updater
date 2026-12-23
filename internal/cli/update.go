package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/bombfork/updater/internal/update"
)

func newUpdateCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "update",
		Short: "Apply compatible dependency updates to the working tree",
		Long: `Apply compatible dependency updates to the working tree.

For each packager instance found in the repository, run the packager's own
update within the compatible range, then print the commit message describing
what changed.

The files of the working tree are modified. Nothing is committed and no pull
request is opened.`,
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
			results, runErr := update.Compatible(cmd.Context(), root, plan.Targets)

			// Instances updated before a failure are still reported: their
			// files have changed.
			out := cmd.OutOrStdout()
			if err := reportSkipped(out, plan); err != nil {
				return err
			}
			for _, result := range results {
				scope := result.Instance.Scope()
				if len(result.Changes) == 0 {
					if _, err := fmt.Fprintf(out, "==> %s: up to date\n", scope); err != nil {
						return err
					}
					continue
				}
				if _, err := fmt.Fprintf(out, "==> %s: %d changed\n\n%s\n", scope, len(result.Changes), result.Message); err != nil {
					return err
				}
			}
			if runErr == nil && len(results)+len(plan.Disabled)+len(plan.Unknown) == 0 {
				if _, err := fmt.Fprintln(out, "no packager instance found"); err != nil {
					return err
				}
			}
			return runErr
		},
	}
}
