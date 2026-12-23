package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/bombfork/updater/internal/update"
)

func newUpdateCommand() *cobra.Command {
	var major string
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Apply dependency updates to the working tree",
		Long: `Apply dependency updates to the working tree.

For each packager instance found in the repository, run the packager's own
update within the compatible range, then print the commit message describing
what changed.

With --major, move that one dependency to its newest major instead, in every
instance that has it: "updater majors" lists the candidates.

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
			out := cmd.OutOrStdout()
			if major != "" {
				return updateMajor(cmd.Context(), out, root, plan, major)
			}

			results, runErr := update.Compatible(cmd.Context(), root, plan.Targets)

			// Instances updated before a failure are still reported: their
			// files have changed.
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
	cmd.Flags().StringVar(&major, "major", "", "Move this dependency to its newest major instead of applying compatible updates")
	return cmd
}

// updateMajor applies the major update of one dependency in every target
// that has it.
func updateMajor(ctx context.Context, out io.Writer, root string, plan update.Plan, dependency string) error {
	found := false
	for _, target := range plan.Targets {
		majors, err := update.Majors(ctx, root, target)
		if err != nil {
			return err
		}
		for _, major := range majors {
			if major.Dependency != dependency {
				continue
			}
			found = true
			result, err := update.Major(ctx, root, target, major)
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintf(out, "==> %s: major %s %s -> %s\n\n%s\n",
				target.Instance.Scope(), major.Dependency, major.From, major.To, result.Message); err != nil {
				return err
			}
		}
	}
	if !found {
		return fmt.Errorf("no major update available for %s: see \"updater majors\"", dependency)
	}
	return nil
}
