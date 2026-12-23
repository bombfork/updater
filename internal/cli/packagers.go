package cli

import (
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/bombfork/updater/internal/packager"
	"github.com/bombfork/updater/internal/packager/actions"
	"github.com/bombfork/updater/internal/packager/golang"
	"github.com/bombfork/updater/internal/packager/mise"
)

// packagers returns the packagers updater knows. Tests replace it.
var packagers = func() []packager.Packager {
	return []packager.Packager{golang.New(), mise.New(), actions.New(packagerToken())}
}

// packagerToken is the token packagers may use to query GitHub for new
// versions. It is not the identity updater writes with.
func packagerToken() string {
	for _, name := range []string{"GITHUB_TOKEN", "GH_TOKEN"} {
		if token := os.Getenv(name); token != "" {
			return token
		}
	}
	return ""
}

// repoRoot returns the absolute path given by the repo-root flag.
func repoRoot(cmd *cobra.Command) (string, error) {
	root, err := cmd.Flags().GetString(RepoRootFlag)
	if err != nil {
		return "", err
	}
	return filepath.Abs(root)
}
