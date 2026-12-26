package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"slices"
	"strings"

	"github.com/bombfork/gh-token-go/ghtoken"
	"github.com/spf13/cobra"

	"github.com/bombfork/updater/internal/github"
	"github.com/bombfork/updater/internal/gitrepo"
	"github.com/bombfork/updater/internal/rolling"
)

// runWorktree is the local clone as the run command uses it.
type runWorktree interface {
	rolling.Worktree
	Clean(ctx context.Context) (bool, error)
}

// runEnv is the outside world of the run command.
type runEnv struct {
	Worktree runWorktree
	Sync     *rolling.Sync
}

// newRunEnv connects to the local clone and to GitHub. Tests replace it.
var newRunEnv = func(ctx context.Context, root string, dryRun bool) (*runEnv, error) {
	repo := gitrepo.New(root)
	owner, name, err := repo.Slug(ctx)
	if err != nil {
		return nil, fmt.Errorf("find the GitHub repository: %w", err)
	}
	token, err := githubToken(dryRun)
	if err != nil {
		return nil, err
	}
	host, err := github.NewRepo(owner, name, token)
	if err != nil {
		return nil, err
	}
	base, err := host.DefaultBranch(ctx)
	if err != nil {
		return nil, err
	}
	head, err := repo.Head(ctx)
	if err != nil {
		return nil, err
	}
	return &runEnv{
		Worktree: repo,
		Sync:     &rolling.Sync{Host: host, Base: base, BaseSHA: head, DryRun: dryRun},
	}, nil
}

// appCredentials are the environment variables of a GitHub App, as read by
// gh-token-go.
var appCredentials = []string{"GH_TKN_APP_ID", "GH_TKN_APP_INST_ID", "GH_TKN_APP_PRIVATE_KEY"}

// githubToken resolves the token to talk to GitHub with. Writing requires a
// GitHub App: only its installation token gets commits signed by GitHub. A
// dry run only reads and accepts any token.
func githubToken(dryRun bool) (string, error) {
	if !dryRun {
		for _, name := range appCredentials {
			if os.Getenv(name) == "" {
				return "", fmt.Errorf("%s is not set: updater commits as a GitHub App, which needs %v; use --dry-run to preview with a personal token", name, appCredentials)
			}
		}
	}
	// gh-token-go reports its progress through the standard logger, which
	// would end up in the middle of updater's own output.
	previous := log.Writer()
	log.SetOutput(io.Discard)
	defer log.SetOutput(previous)

	provider, err := ghtoken.NewGhTokenProviderDefault()
	if err != nil {
		return "", fmt.Errorf("resolve GitHub credentials (GitHub App variables, or GH_TOKEN for a dry run): %w", err)
	}
	token, err := provider.GetToken()
	if err != nil {
		return "", fmt.Errorf("get a GitHub token: %w", err)
	}
	return token, nil
}

func newRunCommand() *cobra.Command {
	var dryRun bool
	var assignees []string
	cmd := &cobra.Command{
		Use:   "run",
		Short: "Update dependencies and maintain the pull requests",
		Long: `Update dependencies and maintain the pull requests.

For each packager instance found in the repository, apply the compatible
updates and keep one pull request up to date on the branch
updater/<scope>/compatible. Then, for each dependency that has a newer major,
keep one pull request on updater/<scope>/major/<dependency>. A pull request
is:

  - opened when there are updates and no pull request yet,
  - rebuilt on the checked out commit when the updates or that commit changed,
  - closed, and its branch removed, when nothing is left to update,
  - left alone when its branch has commits from someone else.

Commits are created through the GitHub API as a GitHub App, which GitHub
signs. The credentials come from GH_TKN_APP_ID, GH_TKN_APP_INST_ID and
GH_TKN_APP_PRIVATE_KEY.

With --assignees, a pull request is assigned to the given accounts when it
is opened, and only then: who is assigned afterwards is left to the
repository. An account GitHub does not assign, for lack of access to the
repository, is reported and does not fail the run.

The working tree must be clean. It is used to apply the updates and is put
back to the checked out commit afterwards.

With --dry-run nothing is written to GitHub and any token allowed to read
the repository is enough (GH_TOKEN, for instance from "gh auth token").`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := repoRoot(cmd)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			env, err := newRunEnv(ctx, root, dryRun)
			if err != nil {
				return err
			}
			env.Sync.Assignees = logins(assignees)
			clean, err := env.Worktree.Clean(ctx)
			if err != nil {
				return err
			}
			if !clean {
				return errors.New("the working tree is not clean: commit or remove your changes first, updater resets it")
			}

			out := cmd.OutOrStdout()
			if dryRun {
				if _, err := fmt.Fprintln(out, "dry run: nothing is written to GitHub"); err != nil {
					return err
				}
			}
			plan, configuration, err := planFor(root)
			if err != nil {
				return err
			}
			// Once, before anything is written, and in a dry run too: a
			// branch in the way fails every instance the same way.
			if err := rolling.CheckBranchNames(ctx, env.Sync.Host, plan.Targets); err != nil {
				return err
			}
			if err := reportSkipped(out, plan); err != nil {
				return err
			}
			outcomes, runErr := rolling.Compatible(ctx, root, plan.Targets, env.Worktree, env.Sync)
			// A repository without configuration file has nothing to add
			// instances to: everything detected is managed.
			if runErr == nil && configuration != nil {
				var own rolling.InstanceOutcome
				own, runErr = rolling.Configuration(ctx, env.Sync, configuration, plan.Unknown)
				if own.Action != rolling.None {
					outcomes = append(outcomes, own)
				}
			}
			// Last: a major that cannot be applied fails the run, after
			// everything else has been proposed.
			if runErr == nil {
				var majors []rolling.InstanceOutcome
				majors, runErr = rolling.Majors(ctx, root, plan.Targets, env.Worktree, env.Sync)
				outcomes = append(outcomes, majors...)
			}
			for _, outcome := range outcomes {
				text := describe(outcome, dryRun)
				// A dry run is the only place to read the message before it is
				// committed.
				if dryRun && (outcome.Action == rolling.Created || outcome.Action == rolling.Updated) {
					text += "\n\n" + outcome.Message
				}
				if _, err := fmt.Fprintln(out, text); err != nil {
					return err
				}
			}
			if runErr == nil && len(outcomes)+len(plan.Disabled)+len(plan.Unknown) == 0 {
				if _, err := fmt.Fprintln(out, "no packager instance found"); err != nil {
					return err
				}
			}
			// GitHub Actions shows what is appended to this file on the page
			// of the run.
			if path := os.Getenv("GITHUB_STEP_SUMMARY"); path != "" {
				if err := appendTo(path, summary(outcomes, dryRun, runErr)); err != nil {
					return errors.Join(runErr, fmt.Errorf("write the job summary: %w", err))
				}
			}
			// What is appended to this file becomes the outputs of the step.
			if path := os.Getenv("GITHUB_OUTPUT"); path != "" {
				text, err := stepOutputs(outcomes)
				if err == nil {
					err = appendTo(path, text)
				}
				if err != nil {
					return errors.Join(runErr, fmt.Errorf("write the step outputs: %w", err))
				}
			}
			return runErr
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Show what would be done without writing to GitHub")
	cmd.Flags().StringSliceVar(&assignees, "assignees", nil, "GitHub logins to assign the pull requests opened to, separated by commas")
	return cmd
}

// logins cleans a list of GitHub logins as people write them: with spaces
// around, a leading @, or empty when it comes from a variable that is not
// set.
func logins(values []string) []string {
	var out []string
	for _, value := range values {
		for _, login := range strings.Fields(value) {
			if login = strings.TrimPrefix(login, "@"); login != "" && !slices.Contains(out, login) {
				out = append(out, login)
			}
		}
	}
	return out
}

// describe is the line reported for one instance, or for one major update of
// an instance.
func describe(o rolling.InstanceOutcome, dryRun bool) string {
	scope := o.Instance.Scope()
	pr := "pull request"
	if o.Number != 0 {
		pr = fmt.Sprintf("pull request #%d", o.Number)
	}
	did := func(done, would string) string {
		if dryRun {
			return would
		}
		return done
	}
	// what is proposed: a number of changes, or one major.
	what := fmt.Sprintf("%s: %d changed", scope, len(o.Changes))
	if o.Major != nil {
		what = fmt.Sprintf("%s: major %s %s -> %s", scope, o.Major.Dependency, o.Major.From, o.Major.To)
	}

	var line string
	switch o.Action {
	case rolling.Created:
		line = fmt.Sprintf("%s, %s %s", what, pr, did("opened", "would be opened"))
	case rolling.Updated:
		line = fmt.Sprintf("%s, %s %s", what, pr, did("updated", "would be updated"))
	case rolling.Unchanged:
		line = fmt.Sprintf("%s, %s already up to date", what, pr)
	case rolling.Closed:
		line = fmt.Sprintf("%s: up to date, %s %s", scope, pr, did("closed", "would be closed"))
		// A major that is merged, pinned or refused since: only its branch
		// tells which one.
		if strings.Contains(o.Branch, "/major/") {
			line = fmt.Sprintf("%s: %s is no longer proposed, %s %s", scope, o.Branch, pr, did("closed", "would be closed"))
		}
	case rolling.LeftAlone:
		line = fmt.Sprintf("%s: %s left alone, its branch has commits from someone else", scope, pr)
		if o.Major != nil {
			line = fmt.Sprintf("%s, %s left alone, its branch has commits from someone else", what, pr)
		}
	case rolling.Failed:
		line = fmt.Sprintf("%s could not be applied: %s", what, o.Failure)
	default:
		line = scope + ": up to date"
		if o.Major != nil {
			line = what + ", nothing to change"
		}
	}
	if o.URL != "" {
		line += "\n    " + o.URL
	}
	if o.Warning != "" {
		line += "\n    warning: " + o.Warning
	}
	return "==> " + line
}
