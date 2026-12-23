// Package cargo is the packager for Rust crates. An instance is a directory
// holding a Cargo.lock file next to its Cargo.toml: a workspace, or a package
// that is not part of one. Without lock file the versions in use are not
// written in the repository, so there is nothing to update.
package cargo

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/mod/semver"

	"github.com/bombfork/updater/internal/packager"
)

// Name is the packager name used in commit scopes and configuration.
const Name = "cargo"

const (
	manifestFile = "Cargo.toml"
	lockFile     = "Cargo.lock"
)

// Packager drives the cargo command.
type Packager struct {
	Runner packager.Runner
	// Latest returns the newest version of a crate published on crates.io.
	// Nil means asking the crates.io index.
	Latest func(ctx context.Context, name string) (string, error)
}

// New returns a Cargo packager that runs the cargo command found in PATH.
func New() *Packager {
	return &Packager{Runner: packager.ExecRunner{}}
}

// Name implements packager.Packager.
func (*Packager) Name() string { return Name }

// skippedDirs hold build output and files that belong to dependencies or to
// tests.
var skippedDirs = map[string]bool{
	"target":       true,
	"vendor":       true,
	"testdata":     true,
	"node_modules": true,
}

// Detect implements packager.Packager. It finds every Cargo.lock that sits
// next to a Cargo.toml: cargo writes one lock file per workspace, at its
// root, so the members of a workspace are not instances of their own.
func (*Packager) Detect(root string) ([]packager.Instance, error) {
	var instances []packager.Instance
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := entry.Name()
		if entry.IsDir() {
			if path != root && (skippedDirs[name] || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if name != lockFile {
			return nil
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(path), manifestFile)); err != nil {
			return nil
		}
		dir, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		instances = append(instances, packager.Instance{Packager: Name, Dir: filepath.ToSlash(dir)})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("detect cargo lock files: %w", err)
	}
	sort.Slice(instances, func(i, j int) bool { return instances[i].Dir < instances[j].Dir })
	return instances, nil
}

// metadata is the part of `cargo metadata` output that a snapshot needs.
type metadata struct {
	Packages []struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Version string `json:"version"`
		// Source is null for the packages of the workspace and for those
		// taken from a local path.
		Source *string `json:"source"`
	} `json:"packages"`
	WorkspaceMembers []string `json:"workspace_members"`
	Resolve          struct {
		Nodes []struct {
			ID           string   `json:"id"`
			Dependencies []string `json:"dependencies"`
		} `json:"nodes"`
	} `json:"resolve"`
}

// crate is a package of the dependency graph.
type crate struct {
	name     string
	version  string
	indirect bool
	// cratesIO is true for a crate taken from crates.io, as opposed to
	// another registry or git.
	cratesIO bool
}

// crates returns the packages the instance takes from a registry or from
// git, as cargo resolves them. A crate is direct when a package of the
// workspace depends on it.
func (p *Packager) crates(ctx context.Context, root string, instance packager.Instance) ([]crate, error) {
	out, err := p.Runner.Run(ctx, dirOf(root, instance), "cargo", "metadata", "--format-version", "1")
	if err != nil {
		return nil, err
	}
	var data metadata
	if err := json.Unmarshal(out, &data); err != nil {
		return nil, fmt.Errorf("parse cargo metadata output: %w", err)
	}

	members := map[string]bool{}
	for _, id := range data.WorkspaceMembers {
		members[id] = true
	}
	direct := map[string]bool{}
	for _, node := range data.Resolve.Nodes {
		if members[node.ID] {
			for _, id := range node.Dependencies {
				direct[id] = true
			}
		}
	}

	var found []crate
	for _, pkg := range data.Packages {
		if members[pkg.ID] || pkg.Source == nil {
			continue
		}
		found = append(found, crate{
			name:     pkg.Name,
			version:  pkg.Version,
			indirect: !direct[pkg.ID],
			cratesIO: strings.Contains(*pkg.Source, "crates.io-index") || strings.Contains(*pkg.Source, "index.crates.io"),
		})
	}
	return found, nil
}

// line is the series of compatible versions a version belongs to, as cargo
// understands it: the major, or for a 0.x version the minor. One graph can
// hold several lines of a crate, never two versions of the same line.
func line(version string) string {
	parts := strings.SplitN(version, ".", 3)
	if len(parts) < 3 {
		return version
	}
	switch {
	case parts[0] != "0":
		return parts[0]
	case parts[1] != "0":
		return "0." + parts[1]
	default:
		return version
	}
}

// Snapshot implements packager.Packager. A crate present at several versions
// is one dependency per version: the newest keeps the name of the crate, the
// others add their line of versions, as in "syn (1)". The newest one is what
// people mean by the crate, and its name does not change when an older
// version comes or goes.
func (p *Packager) Snapshot(ctx context.Context, root string, instance packager.Instance) (packager.Snapshot, error) {
	found, err := p.crates(ctx, root, instance)
	if err != nil {
		return nil, fmt.Errorf("snapshot %s: %w", instance.Scope(), err)
	}
	newest := map[string]string{}
	for _, c := range found {
		if known, seen := newest[c.name]; !seen || semver.Compare("v"+c.version, "v"+known) > 0 {
			newest[c.name] = c.version
		}
	}
	snapshot := make(packager.Snapshot, 0, len(found))
	for _, c := range found {
		name := c.name
		if c.version != newest[c.name] {
			name = fmt.Sprintf("%s (%s)", c.name, line(c.version))
		}
		snapshot = append(snapshot, packager.Dependency{Name: name, Version: c.version, Indirect: c.indirect})
	}
	sort.Slice(snapshot, func(i, j int) bool { return snapshot[i].Name < snapshot[j].Name })
	return snapshot, nil
}

// UpdateCompatible implements packager.Packager. `cargo update` moves the
// lock file to the newest versions the requirements of Cargo.toml accept,
// and leaves Cargo.toml alone.
//
// With pins, cargo is given the crates to update, which are all of them but
// the pinned ones. Updating everything and putting the pinned crates back
// does not work: crates released together require each other at an exact
// version, and the one put back no longer fits the others.
func (p *Packager) UpdateCompatible(ctx context.Context, root string, instance packager.Instance, pins []string) error {
	args := []string{"update"}
	if len(pins) > 0 {
		found, err := p.crates(ctx, root, instance)
		if err != nil {
			return fmt.Errorf("update %s: %w", instance.Scope(), err)
		}
		pinned := map[string]bool{}
		for _, name := range pins {
			pinned[name] = true
		}
		var specs []string
		for _, c := range found {
			if !pinned[c.name] {
				specs = append(specs, c.name+"@"+c.version)
			}
		}
		if len(specs) == 0 {
			return nil
		}
		sort.Strings(specs)
		for _, spec := range specs {
			args = append(args, "--package", spec)
		}
	}
	if _, err := p.Runner.Run(ctx, dirOf(root, instance), "cargo", args...); err != nil {
		return fmt.Errorf("update %s: %w", instance.Scope(), err)
	}
	return nil
}

// PostUpdate implements packager.Packager. Nothing else follows the lock
// file.
func (*Packager) PostUpdate(context.Context, string, packager.Instance) error {
	return nil
}

func dirOf(root string, instance packager.Instance) string {
	return filepath.Join(root, filepath.FromSlash(instance.Dir))
}
