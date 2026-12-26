package cli

import (
	"github.com/spf13/cobra"
)

// Version is set at build time via -ldflags "-X github.com/bombfork/updater/internal/cli.Version=...".
var Version = "0.12.0"

// RepoRootFlag is the name of the persistent flag that points at the
// repository root the updater operates on. Subcommands read it via
// cmd.Flags().GetString(RepoRootFlag).
const RepoRootFlag = "repo-root"

func NewRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:   "updater",
		Short: "Automate dependency updates for a project",
		Long: `Automate dependency updates for a project.

bombfork updater — https://github.com/bombfork/updater`,
		Version:       Version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetVersionTemplate("{{.Name}} version {{.Version}}\nThanks for using bombfork updater — https://github.com/bombfork/updater\n")

	root.PersistentFlags().String(RepoRootFlag, ".", "Path to the repository root the updater operates on")

	root.AddCommand(newInitCommand(), newGenerateCommand(), newDetectCommand(), newMajorsCommand(), newUpdateCommand(), newRunCommand())

	return root
}
