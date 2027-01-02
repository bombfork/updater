// Package packager defines what updater needs from a dependency manager and
// the data it exchanges with one.
package packager

import (
	"context"
	"path"
	"sort"
	"time"
)

// Instance is one place where a packager manages dependencies: a Go module, a
// Cargo workspace. It is the unit updater works on.
type Instance struct {
	// Packager is the name of the packager that owns the instance.
	Packager string
	// Dir is the instance directory relative to the repository root, with
	// forward slashes. The repository root itself is ".".
	Dir string
}

// Scope is the commit scope that names the instance: the packager alone for
// an instance at the repository root, "<packager>/<dir>" otherwise.
func (i Instance) Scope() string {
	if i.Dir == "" || i.Dir == "." {
		return i.Packager
	}
	return path.Join(i.Packager, i.Dir)
}

// Dependency is one dependency of an instance at a given version.
type Dependency struct {
	Name    string
	Version string
	// Indirect is true for a dependency the instance does not require
	// itself.
	Indirect bool
	// Platform is true for the language or toolchain version the instance
	// requires, as opposed to a package: the go line of a go.mod file. A
	// change there affects everyone who uses the instance.
	Platform bool
	// CI is true for a dependency that only the CI of the repository uses,
	// such as an action pinned in its workflows. Nothing the repository
	// ships depends on it.
	CI bool
}

// Snapshot is the dependency set of an instance at one point in time.
type Snapshot []Dependency

// Change is the difference for one dependency between two snapshots.
type Change struct {
	Name string
	// From is empty when the dependency was added.
	From string
	// To is empty when the dependency was removed.
	To       string
	Indirect bool
	Platform bool
	CI       bool
}

// Packager drives one dependency manager. Paths are absolute: root is the
// repository root and an instance lives in root joined with its Dir.
type Packager interface {
	// Name identifies the packager in commit scopes and configuration.
	Name() string
	// Detect lists the instances of the packager under root.
	Detect(root string) ([]Instance, error)
	// Snapshot reports the current dependencies of an instance.
	Snapshot(ctx context.Context, root string, instance Instance) (Snapshot, error)
	// UpdateCompatible moves the dependencies of an instance to the newest
	// versions that stay in the compatible range. The dependencies named in
	// pins, as they are named in a snapshot, are left at their version.
	UpdateCompatible(ctx context.Context, root string, instance Instance, pins []string) error
	// PostUpdate runs what the packager needs after an update for the
	// instance to be consistent again.
	PostUpdate(ctx context.Context, root string, instance Instance) error
}

// AgeGate is implemented by packagers that can hold back the versions
// released too recently. It is meant for every packager; one that does not
// implement it yet refuses the setting.
//
// What it asks of a packager is the same for all of them:
//   - work as if nothing had been released in the last age: a version too
//     young is passed over for the newest one old enough, in compatible
//     updates and in major ones, and a major is listed once it has a version
//     old enough;
//   - never take a dependency back to an older version;
//   - fail when the age of a version it could move to cannot be told.
type AgeGate interface {
	// WithMinimumAge returns the packager set to move only to versions
	// released at least age ago. The dependencies whose name, as reported
	// in snapshots, matches one of the exempt patterns are not held back.
	// Patterns are in the syntax of path.Match.
	WithMinimumAge(age time.Duration, exempt []string) Packager
}

// Diff lists what changed between two snapshots of the same instance:
// platform requirements first, then dependencies, each sorted by name.
// Dependencies whose version did not change are left out, even if they moved
// between direct and indirect.
func Diff(before, after Snapshot) []Change {
	old := make(map[string]Dependency, len(before))
	for _, d := range before {
		old[d.Name] = d
	}

	var changes []Change
	seen := make(map[string]bool, len(after))
	for _, d := range after {
		seen[d.Name] = true
		prev, existed := old[d.Name]
		switch {
		case !existed:
			changes = append(changes, Change{Name: d.Name, To: d.Version, Indirect: d.Indirect, Platform: d.Platform, CI: d.CI})
		case prev.Version != d.Version:
			changes = append(changes, Change{Name: d.Name, From: prev.Version, To: d.Version, Indirect: d.Indirect, Platform: d.Platform, CI: d.CI})
		}
	}
	for _, d := range before {
		if !seen[d.Name] {
			changes = append(changes, Change{Name: d.Name, From: d.Version, Indirect: d.Indirect, Platform: d.Platform, CI: d.CI})
		}
	}

	sort.Slice(changes, func(i, j int) bool {
		if changes[i].Platform != changes[j].Platform {
			return changes[i].Platform
		}
		return changes[i].Name < changes[j].Name
	})
	return changes
}
