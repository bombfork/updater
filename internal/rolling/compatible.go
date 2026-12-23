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
	// Major is set for the outcome of a major update.
	Major *packager.Major
	// Failure says why the update could not be applied, when Action is
	// Failed.
	Failure string
	Outcome
}

// Compatible maintains the compatible pull request of every target. Each
// instance is updated on its own from HEAD: the working tree is restored
// after each one and is left as it was found.
func Compatible(ctx context.Context, root string, targets []update.Target, worktree Worktree, sync *Sync) ([]InstanceOutcome, error) {
	var outcomes []InstanceOutcome
	for _, target := range targets {
		outcome, err := compatibleInstance(ctx, root, target, worktree, sync)
		if err != nil {
			return outcomes, err
		}
		outcomes = append(outcomes, outcome)
	}
	return outcomes, nil
}

func compatibleInstance(ctx context.Context, root string, target update.Target, worktree Worktree, sync *Sync) (out InstanceOutcome, err error) {
	out.Instance = target.Instance
	out.Branch = CompatibleBranch(target.Instance)

	// Whatever happens, the next instance must start from HEAD.
	defer func() {
		err = errors.Join(err, worktree.Restore(ctx))
	}()

	result, err := update.Instance(ctx, root, target)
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
