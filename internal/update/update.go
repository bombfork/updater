// Package update applies dependency updates to a repository working tree and
// reports what changed.
package update

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/bombfork/updater/internal/commit"
	"github.com/bombfork/updater/internal/config"
	"github.com/bombfork/updater/internal/packager"
)

// Target is a packager instance updater manages, with its configuration.
type Target struct {
	Packager packager.Packager
	Instance packager.Instance
	Config   config.Instance
}

// Plan sorts the instances detected in a repository by how the configuration
// treats them.
type Plan struct {
	// Targets are the instances to update.
	Targets []Target
	// Disabled are the instances the configuration turns off.
	Disabled []packager.Instance
	// Unknown are the instances the configuration does not list. They are
	// left alone until it does.
	Unknown []packager.Instance
}

// NewPlan detects the instances of the given packagers under root and applies
// cfg to them. A nil cfg, for a repository without configuration file, makes
// every instance a target.
func NewPlan(root string, packagers []packager.Packager, cfg *config.Config) (Plan, error) {
	var plan Plan
	for _, p := range packagers {
		instances, err := p.Detect(root)
		if err != nil {
			return plan, err
		}
		for _, instance := range instances {
			settings, status := cfg.For(instance.Scope())
			switch status {
			case config.Disabled:
				plan.Disabled = append(plan.Disabled, instance)
			case config.Unknown:
				plan.Unknown = append(plan.Unknown, instance)
			default:
				gated, err := withMinimumAge(p, instance, settings)
				if err != nil {
					return plan, err
				}
				plan.Targets = append(plan.Targets, Target{Packager: gated, Instance: instance, Config: settings})
			}
		}
	}
	return plan, nil
}

// withMinimumAge returns the packager to use for an instance: p itself, or p
// holding young versions back when the configuration sets a minimum age. A
// packager that cannot do that is an error: the setting must not look
// applied when it is not.
func withMinimumAge(p packager.Packager, instance packager.Instance, settings config.Instance) (packager.Packager, error) {
	age := time.Duration(settings.MinimumAge)
	if age <= 0 {
		return p, nil
	}
	gate, ok := p.(packager.AgeGate)
	if !ok {
		return nil, fmt.Errorf("%s: %s: minimum_age is set, and the %s packager cannot tell the age of a version", config.Path, instance.Scope(), p.Name())
	}
	return gate.WithMinimumAge(age, settings.NoMinimumAge), nil
}

// Result is the outcome of updating one instance.
type Result struct {
	Instance packager.Instance
	// Changes is empty when the instance was already up to date.
	Changes []packager.Change
	// Message is the commit message for Changes, empty without changes.
	Message string
}

// Compatible applies the compatible updates of every target, in the working
// tree, and returns one result per target. It stops at the first failure.
func Compatible(ctx context.Context, root string, targets []Target) ([]Result, error) {
	var results []Result
	for _, target := range targets {
		result, err := Instance(ctx, root, target)
		if err != nil {
			return results, err
		}
		results = append(results, result)
	}
	return results, nil
}

// shell runs the post-update commands given in the configuration. Tests
// replace it.
var shell packager.Runner = packager.ExecRunner{}

// Instance applies the compatible updates of one target in the working tree.
func Instance(ctx context.Context, root string, target Target) (Result, error) {
	p, instance := target.Packager, target.Instance
	result := Result{Instance: instance}

	before, err := p.Snapshot(ctx, root, instance)
	if err != nil {
		return result, err
	}
	if err := p.UpdateCompatible(ctx, root, instance, target.Config.Pin); err != nil {
		return result, err
	}
	if err := postUpdate(ctx, root, target); err != nil {
		return result, err
	}
	// Taken after the post-update command: an update that it reverted must
	// not be reported.
	after, err := p.Snapshot(ctx, root, instance)
	if err != nil {
		return result, err
	}

	result.Changes = packager.Diff(before, after)
	if err := checkPins(instance, target.Config.Pin, result.Changes); err != nil {
		return result, err
	}
	if len(result.Changes) > 0 {
		result.Message = commit.CompatibleMessage(instance, result.Changes)
	}
	return result, nil
}

// Majors lists the major updates to propose for a target: those its packager
// finds, without the dependencies the configuration pins or refuses majors
// for. A packager that cannot do major updates has none.
func Majors(ctx context.Context, root string, target Target) ([]packager.Major, error) {
	updater, ok := target.Packager.(packager.MajorUpdater)
	if !ok {
		return nil, nil
	}
	found, err := updater.Majors(ctx, root, target.Instance)
	if err != nil {
		return nil, err
	}
	refused := map[string]bool{}
	for _, name := range target.Config.Pin {
		refused[name] = true
	}
	for _, name := range target.Config.NoMajor {
		refused[name] = true
	}
	var majors []packager.Major
	for _, major := range found {
		if !refused[major.Dependency] {
			majors = append(majors, major)
		}
	}
	return majors, nil
}

// Major moves one dependency of a target to its newest major, in the working
// tree.
func Major(ctx context.Context, root string, target Target, major packager.Major) (Result, error) {
	p, instance := target.Packager, target.Instance
	result := Result{Instance: instance}
	updater, ok := p.(packager.MajorUpdater)
	if !ok {
		return result, fmt.Errorf("%s: the %s packager has no major updates", instance.Scope(), p.Name())
	}

	before, err := p.Snapshot(ctx, root, instance)
	if err != nil {
		return result, err
	}
	if err := updater.UpdateMajor(ctx, root, instance, major); err != nil {
		return result, err
	}
	if err := postUpdate(ctx, root, target); err != nil {
		return result, err
	}
	after, err := p.Snapshot(ctx, root, instance)
	if err != nil {
		return result, err
	}

	result.Changes = packager.Diff(before, after)
	if len(result.Changes) > 0 {
		result.Message = commit.MajorMessage(instance, major, result.Changes)
	}
	return result, nil
}

// postUpdate runs the command of the configuration when there is one, and
// the packager's own otherwise.
func postUpdate(ctx context.Context, root string, target Target) error {
	command := target.Config.PostUpdate
	if command == "" {
		return target.Packager.PostUpdate(ctx, root, target.Instance)
	}
	dir := filepath.Join(root, filepath.FromSlash(target.Instance.Dir))
	if _, err := shell.Run(ctx, dir, "sh", "-c", command); err != nil {
		return fmt.Errorf("post-update command of %s: %w", target.Instance.Scope(), err)
	}
	return nil
}

// checkPins refuses a result in which a pinned dependency moved. A pin that
// a packager fails to honour must not end up in a pull request.
func checkPins(instance packager.Instance, pins []string, changes []packager.Change) error {
	pinned := map[string]bool{}
	for _, name := range pins {
		pinned[name] = true
	}
	var moved []string
	for _, c := range changes {
		if pinned[c.Name] {
			moved = append(moved, c.Name)
		}
	}
	if len(moved) > 0 {
		return fmt.Errorf("%s: the update changed pinned dependencies: %s (something that is not pinned requires their new version: pin it too, or drop the pin)", instance.Scope(), strings.Join(moved, ", "))
	}
	return nil
}
