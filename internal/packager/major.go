package packager

import "context"

// Major is a newer major version available for a dependency.
type Major struct {
	// Dependency names what is updated, without its version: a Go module
	// path without its /vN suffix, an action. It is the name used in the
	// commit subject, in the branch and in the configuration.
	Dependency string
	// From and To are the current major and the newest one, as the packager
	// writes them: "v86" and "v87".
	From string
	To   string
}

// MajorUpdater is implemented by packagers that can move a dependency to a
// newer major. A major is outside the compatible range: it is proposed on
// its own, one dependency at a time.
type MajorUpdater interface {
	// Majors lists the dependencies the instance requires itself for which
	// a newer major exists.
	Majors(ctx context.Context, root string, instance Instance) ([]Major, error)
	// UpdateMajor moves one dependency to its newest major, including what
	// has to change outside the packager's files for the new version to be
	// used at all, such as import paths in Go.
	UpdateMajor(ctx context.Context, root string, instance Instance, major Major) error
}
