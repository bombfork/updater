package rolling

import (
	"context"
	"errors"

	"github.com/bombfork/updater/internal/github"
	"github.com/bombfork/updater/internal/packager"
	"github.com/bombfork/updater/internal/update"
)

// Worktree is the local clone updates are applied in. *gitrepo.Repo
// implements it.
type Worktree interface {
	// Changes returns what the working tree changes compared to HEAD.
	Changes(ctx context.Context) ([]github.FileChange, error)
	// Restore puts the working tree back to HEAD.
	Restore(ctx context.Context) error
}

// InstanceOutcome is the outcome of one packager instance.
type InstanceOutcome struct {
	Instance packager.Instance
	Changes  []packager.Change
	// Message is the commit message proposed for Changes.
	Message string
	Outcome
}

// Compatible maintains the compatible pull request of every instance of the
// given packagers. Each instance is updated on its own from HEAD: the
// working tree is restored after each one and is left as it was found.
func Compatible(ctx context.Context, root string, packagers []packager.Packager, worktree Worktree, sync *Sync) ([]InstanceOutcome, error) {
	var outcomes []InstanceOutcome
	for _, p := range packagers {
		instances, err := p.Detect(root)
		if err != nil {
			return outcomes, err
		}
		for _, instance := range instances {
			outcome, err := compatibleInstance(ctx, root, p, instance, worktree, sync)
			if err != nil {
				return outcomes, err
			}
			outcomes = append(outcomes, outcome)
		}
	}
	return outcomes, nil
}

func compatibleInstance(ctx context.Context, root string, p packager.Packager, instance packager.Instance, worktree Worktree, sync *Sync) (out InstanceOutcome, err error) {
	out.Instance = instance
	out.Branch = CompatibleBranch(instance)

	// Whatever happens, the next instance must start from HEAD.
	defer func() {
		err = errors.Join(err, worktree.Restore(ctx))
	}()

	result, err := update.Instance(ctx, root, p, instance)
	if err != nil {
		return out, err
	}
	out.Changes, out.Message = result.Changes, result.Message

	proposal := Proposal{Branch: out.Branch}
	if len(result.Changes) > 0 {
		proposal.Message = result.Message
		if proposal.Files, err = worktree.Changes(ctx); err != nil {
			return out, err
		}
	}

	out.Outcome, err = sync.Apply(ctx, proposal)
	return out, err
}
