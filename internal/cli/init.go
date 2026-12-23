package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/bombfork/updater/internal/config"
)

func newInitCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "init",
		Short: "Write the configuration file for the instances found",
		Long: `Write the configuration file for the instances found.

Create ` + config.Path + ` listing every packager instance found in the
repository. When the file exists, add the instances it does not list yet and
keep the rest, comments included.

With a configuration file, updater only updates the instances the file lists.
Without one it updates every instance it finds.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := repoRoot(cmd)
			if err != nil {
				return err
			}
			plan, existing, err := planFor(root)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()

			var scopes []string
			var content []byte
			if existing == nil {
				// Without file every instance is a target.
				for _, target := range plan.Targets {
					scopes = append(scopes, target.Instance.Scope())
				}
				content, err = config.Generate(scopes)
			} else {
				for _, instance := range plan.Unknown {
					scopes = append(scopes, instance.Scope())
				}
				if len(scopes) == 0 {
					_, err := fmt.Fprintf(out, "%s already lists every instance found\n", config.Path)
					return err
				}
				content, err = config.Add(existing, scopes)
			}
			if err != nil {
				return err
			}

			path := filepath.Join(root, filepath.FromSlash(config.Path))
			if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
				return err
			}
			// The configuration is not secret and is read by other tools.
			if err := os.WriteFile(path, content, 0o644); err != nil { //nolint:gosec
				return err
			}

			verb := "created"
			if existing != nil {
				verb = "updated"
			}
			if _, err := fmt.Fprintf(out, "%s %s\n", verb, config.Path); err != nil {
				return err
			}
			for _, scope := range scopes {
				if _, err := fmt.Fprintf(out, "  %s\n", scope); err != nil {
					return err
				}
			}
			return nil
		},
	}
}
