package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/bombfork/updater/internal/packager"
)

func newDetectCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "detect",
		Short: "List the packager instances found in the repository",
		Long: `List the packager instances found in the repository.

An instance is one place where a packager manages dependencies, such as a Go
module. Each line shows the commit scope of an instance, its directory, and
how the configuration treats it: managed, disabled, or not in the
configuration. Without configuration file every instance is managed.`,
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
			line := func(instance packager.Instance, status string) error {
				_, err := fmt.Fprintf(out, "%s\t%s\t%s\n", instance.Scope(), instance.Dir, status)
				return err
			}
			for _, target := range plan.Targets {
				if err := line(target.Instance, "managed"); err != nil {
					return err
				}
			}
			for _, instance := range plan.Disabled {
				if err := line(instance, "disabled"); err != nil {
					return err
				}
			}
			for _, instance := range plan.Unknown {
				if err := line(instance, "not in the configuration"); err != nil {
					return err
				}
			}
			if len(plan.Targets)+len(plan.Disabled)+len(plan.Unknown) == 0 {
				_, err := fmt.Fprintln(out, "no packager instance found")
				return err
			}
			return nil
		},
	}
}
