package actions

import (
	"strings"

	"golang.org/x/mod/semver"
)

// canonical returns tag in the form the semver package compares, or "" when
// the tag is not a release version. Action tags come with or without the
// leading v, and with one to three numbers.
func canonical(tag string) string {
	v := tag
	if !strings.HasPrefix(v, "v") {
		v = "v" + v
	}
	if !semver.IsValid(v) || semver.Prerelease(v) != "" || semver.Build(v) != "" {
		return ""
	}
	return v
}

func isVersion(tag string) bool { return canonical(tag) != "" }

// isMoving reports whether tag names a line of releases rather than one
// release: v6 or v6.1, which the maintainers move at each release.
func isMoving(tag string) bool {
	return strings.Count(tag, ".") < 2
}

// resolve returns what current should become given the tags of its
// repository. It reports false when the tags hold nothing usable, in which
// case the pin is left alone.
func resolve(tags []Tag, current pin) (pin, bool) {
	target := current

	if isMoving(current.tag) {
		// A tag reference follows the moving tag by itself.
		if current.sha == "" {
			return current, true
		}
		for _, t := range tags {
			if t.Name == current.tag {
				target.sha = t.SHA
				return target, true
			}
		}
		return current, false
	}

	// The newest full version of the same major. Moving tags are not
	// candidates: v6 would compare as v6.0.0.
	major := semver.Major(canonical(current.tag))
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
	// Never go back: the pinned version may be newer than every tag found.
	if best == "" || semver.Compare(canonical(best), canonical(current.tag)) <= 0 {
		return current, best != ""
	}
	target.tag = best
	if current.sha != "" {
		target.sha = bestSHA
	}
	return target, true
}
