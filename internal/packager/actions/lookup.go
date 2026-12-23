package actions

import (
	"fmt"

	"golang.org/x/mod/semver"
)

// Reference is a reference to an action pinned to a commit, with the tag
// the commit stands for: what goes in `uses: <Action>@<SHA> # <Tag>`.
type Reference struct {
	Action string
	SHA    string
	Tag    string
}

// LatestMajor returns a reference to the newest moving major tag of an
// action repository, such as v6.
func LatestMajor(repo string, tags []Tag) (Reference, error) {
	var best Tag
	for _, t := range tags {
		v := canonical(t.Name)
		// A major tag has no dot: v6, not v6.1 or v6.0.0.
		if v == "" || t.Name != semver.Major(v) {
			continue
		}
		if best.Name == "" || semver.Compare(v, canonical(best.Name)) > 0 {
			best = t
		}
	}
	if best.Name == "" {
		return Reference{}, fmt.Errorf("%s has no major tag such as v1", repo)
	}
	return Reference{Action: repo, SHA: best.SHA, Tag: best.Name}, nil
}

// LatestRelease returns a reference to the newest full version of an action
// repository, such as v1.2.3.
func LatestRelease(repo string, tags []Tag) (Reference, error) {
	var best Tag
	for _, t := range tags {
		v := canonical(t.Name)
		if v == "" || isMoving(t.Name) {
			continue
		}
		if best.Name == "" || semver.Compare(v, canonical(best.Name)) > 0 {
			best = t
		}
	}
	if best.Name == "" {
		return Reference{}, fmt.Errorf("%s has no release tag such as v1.2.3", repo)
	}
	return Reference{Action: repo, SHA: best.SHA, Tag: best.Name}, nil
}

// Exact returns a reference to the given tag of an action repository.
func Exact(repo, tag string, tags []Tag) (Reference, error) {
	for _, t := range tags {
		if t.Name == tag {
			return Reference{Action: repo, SHA: t.SHA, Tag: t.Name}, nil
		}
	}
	return Reference{}, fmt.Errorf("%s has no tag %s", repo, tag)
}
