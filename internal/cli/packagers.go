package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/bombfork/updater/internal/config"
	"github.com/bombfork/updater/internal/packager"
	"github.com/bombfork/updater/internal/packager/actions"
	"github.com/bombfork/updater/internal/packager/cargo"
	"github.com/bombfork/updater/internal/packager/generated"
	"github.com/bombfork/updater/internal/packager/golang"
	"github.com/bombfork/updater/internal/packager/mise"
	"github.com/bombfork/updater/internal/update"
)

// packagers returns the packagers updater knows. Tests replace it.
var packagers = func() []packager.Packager {
	return []packager.Packager{
		golang.New(), cargo.New(), mise.New(), actions.New(packagerToken()),
		generated.New(generated.Releaser, packagerToken()),
	}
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

// planFor loads the configuration of the repository at root and sorts the
// instances detected there. It also returns the content of the
// configuration file, nil when the repository has none.
func planFor(root string) (update.Plan, []byte, error) {
	content, err := config.Read(root)
	if err != nil {
		return update.Plan{}, nil, err
	}
	var cfg *config.Config
	if content != nil {
		if cfg, err = config.Parse(content); err != nil {
			return update.Plan{}, nil, err
		}
	}
	plan, err := update.NewPlan(root, packagers(), cfg)
	return plan, content, err
}

// reportSkipped prints one line per instance the configuration keeps
// updater away from.
func reportSkipped(out io.Writer, plan update.Plan) error {
	for _, instance := range plan.Disabled {
		if _, err := fmt.Fprintf(out, "==> %s: disabled in %s\n", instance.Scope(), config.Path); err != nil {
			return err
		}
	}
	for _, instance := range plan.Unknown {
		if _, err := fmt.Fprintf(out, "==> %s: not in %s, left alone\n", instance.Scope(), config.Path); err != nil {
			return err
		}
	}
	return nil
}

// repoRoot returns the absolute path given by the repo-root flag.
func repoRoot(cmd *cobra.Command) (string, error) {
	root, err := cmd.Flags().GetString(RepoRootFlag)
	if err != nil {
		return "", err
	}
	return filepath.Abs(root)
}
