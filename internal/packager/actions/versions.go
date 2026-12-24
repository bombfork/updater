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

// commitOf returns the commit a tag points at, and false when tags does not
// hold it.
func commitOf(tags []Tag, name string) (string, bool) {
	for _, t := range tags {
		if t.Name == name {
			return t.SHA, true
		}
	}
	return "", false
}

// resolve returns what current should become given the tags of its
// repository. It reports false when the tags hold nothing usable, in which
// case the pin is left alone.
//
// The result is always pinned to a commit: a reference written with a tag
// alone, such as @v6, becomes the commit that tag points at.
func resolve(tags []Tag, current pin) (pin, bool) {
	target := current

	if isMoving(current.tag) {
		sha, found := commitOf(tags, current.tag)
		if !found {
			return current, false
		}
		target.sha = sha
		return target, true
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
	if best == "" {
		return current, false
	}
	// Never go back: the pinned version may be newer than every tag found.
	if semver.Compare(canonical(best), canonical(current.tag)) <= 0 {
		if current.sha == "" {
			if sha, found := commitOf(tags, current.tag); found {
				target.sha = sha
			}
		}
		return target, true
	}
	target.tag, target.sha = best, bestSHA
	return target, true
}
