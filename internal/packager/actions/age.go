package actions

import (
	"context"
	"fmt"
	"path"
	"strings"
	"time"

	"golang.org/x/mod/semver"

	"github.com/bombfork/updater/internal/packager"
)

// WithMinimumAge implements packager.AgeGate. The returned packager only
// moves to tags released at least age ago, except for the actions whose name
// matches one of the exempt patterns.
func (p *Packager) WithMinimumAge(age time.Duration, exempt []string) packager.Packager {
	return &Packager{
		Tags:       p.Tags,
		Releases:   p.Releases,
		CommitDate: p.CommitDate,
		Now:        p.Now,
		minimumAge: age,
		exempt:     exempt,
	}
}

// isExempt reports whether the minimum age does not apply to an action. A
// pattern is matched against the action as written and against its
// repository, so that "owner/*" covers the actions in a subdirectory too.
func (p *Packager) isExempt(current pin) bool {
	for _, pattern := range p.exempt {
		for _, name := range []string{current.action, current.repo} {
			// Patterns are checked when the configuration is read.
			if matched, _ := path.Match(pattern, name); matched {
				return true
			}
		}
	}
	return false
}

// settled returns the tags current may move to: tags as they would be if
// nothing had been released in the last minimumAge.
//
// A version released too recently is left out, so that the newest one that
// is old enough gets chosen. A moving tag such as v6 that was moved too
// recently points at the newest version of its line that is old enough,
// which is where it pointed before.
//
// Only the tags current could move to are looked at: asking when a tag was
// released can take a request.
func (p *Packager) settled(ctx context.Context, tags []Tag, current pin) ([]Tag, error) {
	if p.minimumAge <= 0 || p.isExempt(current) {
		return tags, nil
	}
	now := time.Now()
	if p.Now != nil {
		now = p.Now()
	}

	young := make([]bool, len(tags))
	for i, t := range tags {
		if !isCandidate(t, current) {
			continue
		}
		released, err := p.released(ctx, current.repo, tags, t)
		if err != nil {
			return nil, fmt.Errorf("age of %s %s: %w", current.repo, t.Name, err)
		}
		young[i] = now.Sub(released) < p.minimumAge
	}

	var kept []Tag
	for i, t := range tags {
		switch {
		case !young[i]:
			kept = append(kept, t)
		case isMoving(t.Name):
			if sha, found := previousCommit(tags, young, t, current); found {
				kept = append(kept, Tag{Name: t.Name, SHA: sha})
			}
		}
	}
	return kept, nil
}

// previousCommit returns the commit of the newest version of the line of a
// moving tag that is old enough. It reports false when there is none, and
// when that version is older than the one current is pinned to: a pin never
// goes back.
func previousCommit(tags []Tag, young []bool, moving Tag, current pin) (string, bool) {
	line := canonical(moving.Name)
	inLine := func(v string) bool {
		if semver.Major(v) != semver.Major(line) {
			return false
		}
		// v6.1 only covers the v6.1.x versions.
		return !strings.Contains(moving.Name, ".") || semver.MajorMinor(v) == semver.MajorMinor(line)
	}

	best, bestSHA, pinned := "", "", ""
	for i, t := range tags {
		v := canonical(t.Name)
		if v == "" || isMoving(t.Name) || !inLine(v) {
			continue
		}
		if t.SHA == current.sha && (pinned == "" || semver.Compare(v, pinned) > 0) {
			pinned = v
		}
		if !young[i] && (best == "" || semver.Compare(v, best) > 0) {
			best, bestSHA = v, t.SHA
		}
	}
	if best == "" || (pinned != "" && semver.Compare(best, pinned) < 0) {
		return "", false
	}
	return bestSHA, true
}

// isCandidate reports whether current could move to t: a newer version, or
// a moving tag of its major or a later one that points at another commit.
func isCandidate(t Tag, current pin) bool {
	v, from := canonical(t.Name), canonical(current.tag)
	if v == "" {
		return false
	}
	if isMoving(t.Name) {
		return t.SHA != current.sha && semver.Compare(semver.Major(v), semver.Major(from)) >= 0
	}
	// A reference to a moving tag that is not pinned yet can end up on any
	// version of its line, the first one included.
	if current.sha == "" && isMoving(current.tag) {
		return semver.Compare(v, from) >= 0
	}
	return semver.Compare(v, from) > 0
}

// released returns when the commit of t was released: the latest publication
// among the releases of the tags that point at that commit. A moving tag such
// as v6 has no release of its own, and points at the commit of the version
// it was last moved for.
//
// Without any release, the date of the commit stands in. It is the weaker
// source: it is written by whoever made the commit, and a commit is often
// tagged some time after it was made.
func (p *Packager) released(ctx context.Context, repo string, tags []Tag, t Tag) (time.Time, error) {
	if p.dates == nil {
		p.dates = map[string]map[string]time.Time{}
		p.commits = map[string]time.Time{}
	}
	releases, known := p.dates[repo]
	if !known {
		list, err := p.Releases(ctx, repo)
		if err != nil {
			return time.Time{}, err
		}
		releases = list
		p.dates[repo] = releases
	}

	var latest time.Time
	for _, other := range tags {
		if other.SHA != t.SHA {
			continue
		}
		if published, found := releases[other.Name]; found && published.After(latest) {
			latest = published
		}
	}
	if !latest.IsZero() {
		return latest, nil
	}

	key := repo + "@" + t.SHA
	if date, known := p.commits[key]; known {
		return date, nil
	}
	date, err := p.CommitDate(ctx, repo, t.SHA)
	if err != nil {
		return time.Time{}, err
	}
	p.commits[key] = date
	return date, nil
}
