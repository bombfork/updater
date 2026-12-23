package rolling

import (
	"context"
	"sort"
	"strings"

	"github.com/bombfork/updater/internal/config"
	"github.com/bombfork/updater/internal/github"
	"github.com/bombfork/updater/internal/packager"
)

// ConfigurationBranch is the branch of the pull request about updater's own
// configuration.
const ConfigurationBranch = "updater/configuration"

// self stands for updater in the outcome of its own pull request.
var self = packager.Instance{Packager: "updater", Dir: "."}

// Configuration maintains the pull request that adds to the configuration
// the instances updater detects and the file does not list. content is the
// configuration file as it is on the base commit. Without such instances the
// pull request is closed.
//
// In the outcome each added instance is a change.
func Configuration(ctx context.Context, sync *Sync, content []byte, unknown []packager.Instance) (InstanceOutcome, error) {
	out := InstanceOutcome{Instance: self}
	proposal := Proposal{Branch: ConfigurationBranch}

	if len(unknown) > 0 {
		scopes := make([]string, 0, len(unknown))
		for _, instance := range unknown {
			scopes = append(scopes, instance.Scope())
		}
		sort.Strings(scopes)

		updated, err := config.Add(content, scopes)
		if err != nil {
			return out, err
		}
		for _, scope := range scopes {
			out.Changes = append(out.Changes, packager.Change{Name: scope, To: "managed"})
		}
		out.Message = configurationMessage(scopes)
		proposal.Message = out.Message
		proposal.Files = []github.FileChange{{Path: config.Path, Content: updated}}
	}

	var err error
	out.Outcome, err = sync.Apply(ctx, proposal)
	return out, err
}

// configurationMessage is the commit message that adds instances to the
// configuration. It is not a dependency update: nothing the repository ships
// changes.
func configurationMessage(scopes []string) string {
	var b strings.Builder
	b.WriteString("chore(updater): manage new packager instances\n\n")
	b.WriteString("updater found these instances in the repository. They are not updated\n")
	b.WriteString("until they are listed in " + config.Path + ":\n\n")
	for _, scope := range scopes {
		b.WriteString("- " + scope + "\n")
	}
	return b.String()
}
