// Package mise is the packager for the tools mise installs. An instance is a
// directory holding a mise.lock file: without a lock file the versions of
// tools are not written anywhere in the repository, so there is nothing to
// update.
package mise

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/bombfork/updater/internal/packager"
)

// Name is the packager name used in commit scopes and configuration.
const Name = "mise"

// lockFile is the name mise gives its lock file, whatever the name of the
// configuration file next to it.
const lockFile = "mise.lock"

// Packager drives the mise command.
type Packager struct {
	Runner packager.Runner
}

// New returns a mise packager that runs the mise command found in PATH.
func New() *Packager {
	return &Packager{Runner: packager.ExecRunner{}}
}

// Name implements packager.Packager.
func (*Packager) Name() string { return Name }

// skippedDirs hold files that belong to dependencies or to tests.
var skippedDirs = map[string]bool{
	"vendor":       true,
	"testdata":     true,
	"node_modules": true,
}

// Detect implements packager.Packager. It finds every mise.lock under root.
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
		dir, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		instances = append(instances, packager.Instance{Packager: Name, Dir: filepath.ToSlash(dir)})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("detect mise lock files: %w", err)
	}
	sort.Slice(instances, func(i, j int) bool { return instances[i].Dir < instances[j].Dir })
	return instances, nil
}

// lock is the part of a mise.lock file that a snapshot needs. A tool has one
// entry per version requested for it.
type lock struct {
	Tools map[string][]struct {
		Version    string   `toml:"version"`
		Specifiers []string `toml:"specifiers"`
	} `toml:"tools"`
}

// Snapshot implements packager.Packager by reading mise.lock. mise has no
// command that prints the locked versions: what it lists is what is
// installed on the machine, which is not what the repository asks for.
func (*Packager) Snapshot(_ context.Context, root string, instance packager.Instance) (packager.Snapshot, error) {
	parsed, err := readLock(root, instance)
	if err != nil {
		return nil, err
	}

	var snapshot packager.Snapshot
	for tool, entries := range parsed.Tools {
		for _, entry := range entries {
			name := tool
			// Several versions of one tool are told apart by what was
			// asked for.
			if len(entries) > 1 {
				name = fmt.Sprintf("%s (%s)", tool, strings.Join(entry.Specifiers, ", "))
			}
			snapshot = append(snapshot, packager.Dependency{Name: name, Version: entry.Version})
		}
	}
	sort.Slice(snapshot, func(i, j int) bool { return snapshot[i].Name < snapshot[j].Name })
	return snapshot, nil
}

// readLock parses the lock file of an instance.
func readLock(root string, instance packager.Instance) (lock, error) {
	var parsed lock
	path := filepath.Join(dirOf(root, instance), lockFile)
	// The path is the one Detect found.
	content, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		return parsed, fmt.Errorf("read the lock file of %s: %w", instance.Scope(), err)
	}
	if err := toml.Unmarshal(content, &parsed); err != nil {
		return parsed, fmt.Errorf("parse the lock file of %s: %w", instance.Scope(), err)
	}
	return parsed, nil
}

// UpdateCompatible implements packager.Packager. `mise lock --bump` resolves
// again what mise.toml asks for ("latest", "1.7") and keeps exact versions;
// it never changes mise.toml and installs nothing.
//
// With pins, the command is given the tools to bump, which are all the locked
// tools but the pinned ones.
func (p *Packager) UpdateCompatible(ctx context.Context, root string, instance packager.Instance, pins []string) error {
	args := []string{"lock", "--bump"}
	if len(pins) > 0 {
		parsed, err := readLock(root, instance)
		if err != nil {
			return err
		}
		pinned := map[string]bool{}
		for _, name := range pins {
			pinned[name] = true
		}
		var tools []string
		for tool := range parsed.Tools {
			if !pinned[tool] {
				tools = append(tools, tool)
			}
		}
		if len(tools) == 0 {
			return nil
		}
		sort.Strings(tools)
		args = append(args, tools...)
	}
	if _, err := p.Runner.Run(ctx, dirOf(root, instance), "mise", args...); err != nil {
		return fmt.Errorf("update %s: %w", instance.Scope(), err)
	}
	return nil
}

// PostUpdate implements packager.Packager. Nothing depends on the lock file.
func (*Packager) PostUpdate(context.Context, string, packager.Instance) error {
	return nil
}

func dirOf(root string, instance packager.Instance) string {
	return filepath.Join(root, filepath.FromSlash(instance.Dir))
}
