package actions

import (
	"context"
	"fmt"
	"sort"

	"golang.org/x/mod/semver"

	"github.com/bombfork/updater/internal/packager"
)

// newestMajor returns the highest major among the release tags, as "v7".
func newestMajor(tags []Tag) string {
	best := ""
	for _, t := range tags {
		v := canonical(t.Name)
		if v == "" {
			continue
		}
		if major := semver.Major(v); best == "" || semver.Compare(major, best) > 0 {
			best = major
		}
	}
	return best
}

// Majors implements packager.MajorUpdater. An action has a major to propose
// when one of its pins is on an older major than the newest tag.
func (p *Packager) Majors(ctx context.Context, root string, instance packager.Instance) ([]packager.Major, error) {
	found, err := files(root)
	if err != nil {
		return nil, fmt.Errorf("majors of %s: %w", instance.Scope(), err)
	}

	// oldest[action] is the oldest major the action is pinned to.
	oldest := map[string]string{}
	repos := map[string]string{}
	pins := map[string]pin{}
	for _, lines := range found {
		for _, line := range lines {
			current, _, ok := parsePin(line)
			if !ok {
				continue
			}
			major := semver.Major(canonical(current.tag))
			if known, seen := oldest[current.action]; !seen || semver.Compare(major, known) < 0 {
				oldest[current.action] = major
			}
			repos[current.action] = current.repo
			pins[current.action] = pin{action: current.action, repo: current.repo}
		}
	}

	var majors []packager.Major
	tags := map[string][]Tag{}
	for action, from := range oldest {
		repo := repos[action]
		if _, known := tags[repo]; !known {
			list, err := p.Tags(ctx, repo)
			if err != nil {
				return nil, fmt.Errorf("majors of %s: tags of %s: %w", instance.Scope(), repo, err)
			}
			tags[repo] = list
		}
		// A major is proposed once it has something old enough to move to.
		reference := pins[action]
		reference.tag = from
		usable, err := p.settled(ctx, tags[repo], reference)
		if err != nil {
			return nil, fmt.Errorf("majors of %s: %w", instance.Scope(), err)
		}
		if to := newestMajor(usable); to != "" && semver.Compare(to, from) > 0 {
			majors = append(majors, packager.Major{Dependency: action, From: from, To: to})
		}
	}
	sort.Slice(majors, func(i, j int) bool { return majors[i].Dependency < majors[j].Dependency })
	return majors, nil
}

// UpdateMajor implements packager.MajorUpdater. Every pin of the action on an
// older major moves to the new one, pinned to a commit, and keeps the form of
// its version: a pin on a moving tag such as v6 goes to v7 when that tag
// exists, any other to the newest version of the new major.
func (p *Packager) UpdateMajor(ctx context.Context, root string, instance packager.Instance, major packager.Major) error {
	return p.apply(ctx, root, instance,
		func(current pin) bool {
			return current.action == major.Dependency &&
				semver.Compare(semver.Major(canonical(current.tag)), major.To) < 0
		},
		func(tags []Tag, current pin) (pin, bool) { return resolveMajor(tags, current, major.To) })
}

// resolveMajor returns what current becomes on the given major.
func resolveMajor(tags []Tag, current pin, major string) (pin, bool) {
	target := current

	// A pin written as a bare major follows the bare major tag.
	if current.tag == semver.Major(canonical(current.tag)) {
		for _, t := range tags {
			if canonical(t.Name) != "" && t.Name == major {
				target.tag, target.sha = t.Name, t.SHA
				return target, true
			}
		}
	}

	best, bestSHA := "", ""
	for _, t := range tags {
		v := canonical(t.Name)
		if v == "" || isMoving(t.Name) || semver.Major(v) != major {
			continue
		}
		if best == "" || semver.Compare(v, canonical(best)) > 0 {
			best, bestSHA = t.Name, t.SHA
		}
	}
	if best == "" {
		return current, false
	}
	target.tag, target.sha = best, bestSHA
	return target, true
}
