package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"

	"github.com/spf13/cobra"

	"github.com/bombfork/updater/internal/packager/actions"
	"github.com/bombfork/updater/internal/packager/golang"
	"github.com/bombfork/updater/internal/workflow"
)

// actionTags lists the tags of an action repository. Tests replace it.
var actionTags = func(ctx context.Context, repo string) ([]actions.Tag, error) {
	return actions.New(packagerToken()).Tags(ctx, repo)
}

// updaterAction is the repository of the action the workflow runs.
const updaterAction = "bombfork/updater"

// notifierAction is the repository of the action that announces a run.
const notifierAction = "bombfork/notifier"

// secretName is what GitHub accepts as the name of a secret. The name is
// written into the workflow, inside an expression.
var secretName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// miseConfigs are the places a repository keeps its mise configuration.
var miseConfigs = []string{"mise.toml", ".mise.toml", ".config/mise.toml", "mise/config.toml"}

func newGenerateCommand() *cobra.Command {
	var options workflow.Options
	var force bool
	var discordWebhookSecret string
	cmd := &cobra.Command{
		Use:   "generate",
		Short: "Write the workflow that runs updater in the repository",
		Long: `Write the workflow that runs updater in the repository.

Create ` + workflow.Path + ` with a weekly schedule, a manual trigger with
a dry-run input, and a run each time a dependency update lands on the default
branch, which rebuilds the other updater pull requests.

The workflow sets up mise when the repository has a mise configuration, Go
when it only has Go modules, and pins every action to a commit, the updater
action to this version of updater.

The file is a starting point that belongs to the repository: edit it, add
steps after the action. updater then keeps its pinned actions up to date
like those of any other workflow. An existing file is only replaced with
--force.

The GitHub App credentials are read from two variables and a secret of the
repository or of its organization, whose names can be set with flags.

The pull requests updater opens are assigned to the accounts listed in one
more variable, UPDATER_ASSIGNEES unless --assignees-var names another. No
one is assigned while that variable is not set.

With --discord-webhook-secret, the workflow also announces on Discord the
pull requests a run opened and the failure of a run, with the latest release
of bombfork/notifier. The secret named holds the URL of the Discord webhook.
The announcements come after updater: a secret that is not set does not keep
the pull requests from being opened.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := repoRoot(cmd)
			if err != nil {
				return err
			}
			if discordWebhookSecret != "" && !secretName.MatchString(discordWebhookSecret) {
				return fmt.Errorf("--discord-webhook-secret takes the name of a secret, such as DISCORD_WEBHOOK, not %q", discordWebhookSecret)
			}
			path := filepath.Join(root, filepath.FromSlash(workflow.Path))
			if _, err := os.Stat(path); err == nil && !force {
				return fmt.Errorf("%s already exists: use --force to replace it", workflow.Path)
			} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}

			ctx := cmd.Context()
			if options.Checkout, err = latestMajor(ctx, "actions/checkout"); err != nil {
				return err
			}
			if options.Updater, err = updaterReference(ctx); err != nil {
				return err
			}
			if options.Setup, err = setupFor(ctx, root); err != nil {
				return err
			}
			if discordWebhookSecret != "" {
				ref, err := latestRelease(ctx, notifierAction)
				if err != nil {
					return err
				}
				options.Notifier = &workflow.Notifier{Reference: ref, DiscordWebhookSecret: discordWebhookSecret}
			}

			content, err := workflow.Render(options)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
				return err
			}
			// Workflow files are not secret and keep the usual mode.
			if err := os.WriteFile(path, content, 0o644); err != nil { //nolint:gosec
				return err
			}

			_, err = fmt.Fprintf(cmd.OutOrStdout(),
				"wrote %s, running updater %s\n"+
					"it expects the GitHub App credentials in:\n"+
					"  variable %s\n  variable %s\n  secret   %s\n"+
					"it assigns the pull requests it opens to the logins in, when set:\n"+
					"  variable %s\n",
				workflow.Path, options.Updater.Tag,
				options.AppIDVar, options.AppInstallationIDVar, options.AppPrivateKeySecret,
				options.AssigneesVar)
			if err != nil || options.Notifier == nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(),
				"it announces on Discord with notifier %s, and expects the webhook URL in:\n"+
					"  secret   %s\n",
				options.Notifier.Tag, options.Notifier.DiscordWebhookSecret)
			return err
		},
	}
	flags := cmd.Flags()
	flags.BoolVar(&force, "force", false, "Replace an existing workflow")
	flags.StringVar(&options.Branch, "branch", "main", "Default branch of the repository")
	flags.StringVar(&options.Cron, "cron", "0 1 * * 6", "Schedule of the workflow, in cron syntax")
	flags.StringVar(&options.AppIDVar, "app-id-var", "UPDATER_APP_ID", "Variable holding the GitHub App ID")
	flags.StringVar(&options.AppInstallationIDVar, "app-installation-id-var", "UPDATER_APP_INSTALLATION_ID", "Variable holding the GitHub App installation ID")
	flags.StringVar(&options.AppPrivateKeySecret, "app-private-key-secret", "UPDATER_APP_PRIVATE_KEY", "Secret holding the GitHub App private key")
	flags.StringVar(&options.AssigneesVar, "assignees-var", "UPDATER_ASSIGNEES", "Variable holding the GitHub logins to assign the pull requests opened to, separated by commas")
	flags.StringVar(&discordWebhookSecret, "discord-webhook-secret", "", "Secret holding the URL of a Discord webhook: announce there the pull requests opened and the failures")
	return cmd
}

func latestRelease(ctx context.Context, repo string) (actions.Reference, error) {
	tags, err := actionTags(ctx, repo)
	if err != nil {
		return actions.Reference{}, fmt.Errorf("tags of %s: %w", repo, err)
	}
	return actions.LatestRelease(repo, tags)
}

func latestMajor(ctx context.Context, repo string) (actions.Reference, error) {
	tags, err := actionTags(ctx, repo)
	if err != nil {
		return actions.Reference{}, fmt.Errorf("tags of %s: %w", repo, err)
	}
	return actions.LatestMajor(repo, tags)
}

// updaterReference pins the action to the release of this binary, so that
// the workflow runs the updater that wrote it. A build that is not a release
// has no tag of its own and takes the latest release.
func updaterReference(ctx context.Context) (actions.Reference, error) {
	tags, err := actionTags(ctx, updaterAction)
	if err != nil {
		return actions.Reference{}, fmt.Errorf("tags of %s: %w", updaterAction, err)
	}
	if ref, err := actions.Exact(updaterAction, "v"+Version, tags); err == nil {
		return ref, nil
	}
	return actions.LatestRelease(updaterAction, tags)
}

// setupFor chooses the step that installs the packagers: mise when the
// repository configures it, since it then installs the rest, Go when the
// repository only shows Go modules.
func setupFor(ctx context.Context, root string) (*workflow.Setup, error) {
	for _, name := range miseConfigs {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(name))); err == nil {
			ref, err := latestMajor(ctx, "jdx/mise-action")
			if err != nil {
				return nil, err
			}
			return &workflow.Setup{
				Reference: ref,
				Comment:   "updater drives mise and the tools it installs.",
			}, nil
		}
	}

	plan, _, err := planFor(root)
	if err != nil {
		return nil, err
	}
	instances := append(plan.Disabled, plan.Unknown...)
	for _, target := range plan.Targets {
		instances = append(instances, target.Instance)
	}
	for _, instance := range instances {
		if instance.Packager == golang.Name {
			ref, err := latestMajor(ctx, "actions/setup-go")
			if err != nil {
				return nil, err
			}
			return &workflow.Setup{
				Reference: ref,
				With:      []string{"go-version: stable"},
				Comment:   "updater drives the go command.",
			}, nil
		}
	}
	return nil, nil
}
