package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

func newDetectCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "detect",
		Short: "List the packager instances found in the repository",
		Long: `List the packager instances found in the repository.

An instance is one place where a packager manages dependencies, such as a Go
module. Each line shows the commit scope of an instance and its directory.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := repoRoot(cmd)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			found := false
			for _, p := range packagers() {
				instances, err := p.Detect(root)
				if err != nil {
					return err
				}
				for _, instance := range instances {
					found = true
					if _, err := fmt.Fprintf(out, "%s\t%s\n", instance.Scope(), instance.Dir); err != nil {
						return err
					}
				}
			}
			if !found {
				_, err := fmt.Fprintln(out, "no packager instance found")
				return err
			}
			return nil
		},
	}
}
