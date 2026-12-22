// Package update applies dependency updates to a repository working tree and
// reports what changed.
package update

import (
	"context"

	"github.com/bombfork/updater/internal/commit"
	"github.com/bombfork/updater/internal/packager"
)

// Result is the outcome of updating one instance.
type Result struct {
	Instance packager.Instance
	// Changes is empty when the instance was already up to date.
	Changes []packager.Change
	// Message is the commit message for Changes, empty without changes.
	Message string
}

// Compatible applies the compatible updates of every instance of the given
// packagers under root, in the working tree, and returns one result per
// instance. It stops at the first failure.
func Compatible(ctx context.Context, root string, packagers []packager.Packager) ([]Result, error) {
	var results []Result
	for _, p := range packagers {
		instances, err := p.Detect(root)
		if err != nil {
			return results, err
		}
		for _, instance := range instances {
			result, err := Instance(ctx, root, p, instance)
			if err != nil {
				return results, err
			}
			results = append(results, result)
		}
	}
	return results, nil
}

// Instance applies the compatible updates of one instance in the working tree.
func Instance(ctx context.Context, root string, p packager.Packager, instance packager.Instance) (Result, error) {
	result := Result{Instance: instance}

	before, err := p.Snapshot(ctx, root, instance)
	if err != nil {
		return result, err
	}
	if err := p.UpdateCompatible(ctx, root, instance); err != nil {
		return result, err
	}
	if err := p.PostUpdate(ctx, root, instance); err != nil {
		return result, err
	}
	// Taken after the post-update command: an update that it reverted must
	// not be reported.
	after, err := p.Snapshot(ctx, root, instance)
	if err != nil {
		return result, err
	}

	result.Changes = packager.Diff(before, after)
	if len(result.Changes) > 0 {
		result.Message = commit.CompatibleMessage(instance, result.Changes)
	}
	return result, nil
}
