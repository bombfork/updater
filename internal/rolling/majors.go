package rolling

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/bombfork/updater/internal/config"
	"github.com/bombfork/updater/internal/packager"
	"github.com/bombfork/updater/internal/update"
)

// majorPrefix is what the branches of the major pull requests of an instance
// start with.
func majorPrefix(instance packager.Instance) string {
	return "updater/" + instance.Scope() + "/major/"
}

// MajorBranch is the branch of the pull request that moves a dependency of an
// instance to a newer major. The slashes of the dependency are replaced:
// example.com/a and example.com/a/b could not both be branches otherwise.
func MajorBranch(instance packager.Instance, major packager.Major) string {
	return majorPrefix(instance) + strings.ReplaceAll(major.Dependency, "/", "-")
}

// majorNotes is what the description of a major pull request says beyond the
// changes.
func majorNotes(instance packager.Instance, major packager.Major) string {
	return fmt.Sprintf(
		"This is a major update, from %s to %s. updater did what can be done mechanically. "+
			"The rest may need changes by hand: the checks of this pull request tell.\n\n"+
			"If this pull request is closed without being merged, updater opens it again on its next run. "+
			"To refuse majors of this dependency for good, add it to `%s`:\n\n"+
			"```yaml\ninstances:\n  %s:\n    no_major:\n      - %s\n```",
		major.From, major.To, config.Path, instance.Scope(), major.Dependency)
}

// Majors maintains the major pull requests of every target: one per
// dependency that has a newer major, and none left for those that no longer
// do.
//
// A major that cannot be applied gets no pull request, which would hide it:
// it is an error. The other majors are still processed first, so the error
// comes with every outcome.
func Majors(ctx context.Context, root string, targets []update.Target, worktree Worktree, sync *Sync) ([]InstanceOutcome, error) {
	var outcomes []InstanceOutcome
	var failed []string
	for _, target := range targets {
		if _, ok := target.Packager.(packager.MajorUpdater); !ok {
			continue
		}
		majors, err := update.Majors(ctx, root, target)
		if err != nil {
			return outcomes, err
		}

		wanted := map[string]bool{}
		for _, major := range majors {
			wanted[MajorBranch(target.Instance, major)] = true
			outcome, err := majorInstance(ctx, root, target, major, worktree, sync)
			if err != nil {
				return outcomes, err
			}
			outcomes = append(outcomes, outcome)
			if outcome.Action == Failed {
				failed = append(failed, fmt.Sprintf("%s in %s: %s", major.Dependency, target.Instance.Scope(), outcome.Failure))
			}
		}

		// Pull requests of majors that are merged, pinned or refused since.
		existing, err := sync.Host.Branches(ctx, majorPrefix(target.Instance))
		if err != nil {
			return outcomes, err
		}
		for _, branch := range existing {
			if wanted[branch] {
				continue
			}
			outcome, err := sync.Apply(ctx, Proposal{Branch: branch})
			if err != nil {
				return outcomes, err
			}
			if outcome.Action != None {
				outcomes = append(outcomes, InstanceOutcome{Instance: target.Instance, Outcome: outcome})
			}
		}
	}
	if len(failed) > 0 {
		return outcomes, fmt.Errorf("%d major update(s) could not be applied and have no pull request:\n  %s",
			len(failed), strings.Join(failed, "\n  "))
	}
	return outcomes, nil
}

func majorInstance(ctx context.Context, root string, target update.Target, major packager.Major, worktree Worktree, sync *Sync) (out InstanceOutcome, err error) {
	out.Instance = target.Instance
	out.Major = &major
	out.Branch = MajorBranch(target.Instance, major)

	// Whatever happens, the next update must start from HEAD.
	defer func() {
		err = errors.Join(err, worktree.Restore(ctx))
	}()

	result, err := update.Major(ctx, root, target, major)
	if err != nil {
		// A major can be impossible to apply, when the new version dropped
		// a package the repository imports for instance. The caller turns
		// it into an error once the other majors are done.
		out.Action, out.Failure = Failed, err.Error()
		return out, nil
	}
	out.Changes, out.Message = result.Changes, result.Message

	proposal := Proposal{Branch: out.Branch}
	if len(result.Changes) > 0 {
		proposal.Message = result.Message
		proposal.Notes = majorNotes(target.Instance, major)
		if proposal.Files, err = worktree.Changes(ctx); err != nil {
			return out, err
		}
	}

	out.Outcome, err = sync.Apply(ctx, proposal)
	return out, err
}
