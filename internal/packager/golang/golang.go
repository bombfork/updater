// Package golang is the packager for Go modules. An instance is one module,
// that is one directory holding a go.mod file.
package golang

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bombfork/updater/internal/packager"
)

// Name is the packager name used in commit scopes and configuration.
const Name = "go"

// Packager drives the go command.
type Packager struct {
	Runner packager.Runner
}

// New returns a Go packager that runs the go command found in PATH.
func New() *Packager {
	return &Packager{Runner: packager.ExecRunner{}}
}

// Name implements packager.Packager.
func (*Packager) Name() string { return Name }

// skippedDirs are directories the go command itself ignores or that hold
// modules belonging to something else.
var skippedDirs = map[string]bool{
	"vendor":       true,
	"testdata":     true,
	"node_modules": true,
}

// Detect implements packager.Packager. It finds every go.mod under root,
// nested modules included.
func (*Packager) Detect(root string) ([]packager.Instance, error) {
	var instances []packager.Instance
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := entry.Name()
		if entry.IsDir() {
			if path == root {
				return nil
			}
			// The go command ignores directories starting with . or _.
			if skippedDirs[name] || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
				return filepath.SkipDir
			}
			return nil
		}
		if name != "go.mod" {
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
		return nil, fmt.Errorf("detect go modules: %w", err)
	}
	sort.Slice(instances, func(i, j int) bool { return instances[i].Dir < instances[j].Dir })
	return instances, nil
}

// listedModule is the part of `go list -m -json` output that a snapshot needs.
type listedModule struct {
	Path     string
	Version  string
	Main     bool
	Indirect bool
}

// modFile is the part of `go mod edit -json` output that updater needs.
type modFile struct {
	Go        string
	Toolchain string
}

// readModFile returns the go and toolchain lines of the go.mod in dir.
func (p *Packager) readModFile(ctx context.Context, dir string) (modFile, error) {
	var file modFile
	out, err := p.Runner.Run(ctx, dir, "go", "mod", "edit", "-json")
	if err != nil {
		return file, err
	}
	if err := json.Unmarshal(out, &file); err != nil {
		return file, fmt.Errorf("parse go mod edit output: %w", err)
	}
	return file, nil
}

// Snapshot implements packager.Packager. The go and toolchain lines of go.mod
// come from `go mod edit -json`, the modules from `go list -m -json all`, the
// module graph as the go command resolves it.
func (p *Packager) Snapshot(ctx context.Context, root string, instance packager.Instance) (packager.Snapshot, error) {
	dir := dirOf(root, instance)

	// An update can raise the go line, which is the minimum Go version of
	// everyone who imports the module.
	file, err := p.readModFile(ctx, dir)
	if err != nil {
		return nil, fmt.Errorf("snapshot %s: %w", instance.Scope(), err)
	}
	var snapshot packager.Snapshot
	if file.Go != "" {
		snapshot = append(snapshot, packager.Dependency{Name: "go", Version: file.Go, Platform: true})
	}
	if file.Toolchain != "" {
		snapshot = append(snapshot, packager.Dependency{Name: "toolchain", Version: file.Toolchain, Platform: true})
	}

	// -mod=mod: with a vendor directory the go command otherwise refuses to
	// list all modules.
	out, err := p.Runner.Run(ctx, dir, "go", "list", "-mod=mod", "-m", "-json", "all")
	if err != nil {
		return nil, fmt.Errorf("snapshot %s: %w", instance.Scope(), err)
	}

	// The output is a stream of JSON objects, not an array.
	decoder := json.NewDecoder(bytes.NewReader(out))
	for {
		var m listedModule
		if err := decoder.Decode(&m); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("snapshot %s: parse go list output: %w", instance.Scope(), err)
		}
		// Modules without a version are the module itself and those
		// replaced by a local directory.
		if m.Main || m.Version == "" {
			continue
		}
		snapshot = append(snapshot, packager.Dependency{Name: m.Path, Version: m.Version, Indirect: m.Indirect})
	}
	return snapshot, nil
}

// UpdateCompatible implements packager.Packager. `go get -u` stays within the
// current major of each module; -t includes what the tests need.
//
// A module that has a toolchain line also gets it moved to the latest Go
// release. That line names the Go used to work on the module and constrains
// nobody who imports it, unlike the go line, which this leaves alone. A
// module without toolchain line does not get one.
//
// The go command cannot hold a module back during `go get -u`. Pins are
// therefore put back afterwards with one `go get` naming each pinned module at
// its previous version, which also takes back whatever needed a newer one.
// Pinning "go" is how a raise of the go line is refused.
func (p *Packager) UpdateCompatible(ctx context.Context, root string, instance packager.Instance, pins []string) error {
	dir := dirOf(root, instance)
	fail := func(err error) error { return fmt.Errorf("update %s: %w", instance.Scope(), err) }

	var held []string
	pinned := map[string]bool{}
	if len(pins) > 0 {
		before, err := p.Snapshot(ctx, root, instance)
		if err != nil {
			return err
		}
		versions := map[string]string{}
		for _, d := range before {
			versions[d.Name] = d.Version
		}
		for _, name := range pins {
			// A pin on something the module does not depend on holds
			// nothing.
			if version, ok := versions[name]; ok {
				pinned[name] = true
				held = append(held, name+"@"+version)
			}
		}
		sort.Strings(held)
	}

	file, err := p.readModFile(ctx, dir)
	if err != nil {
		return fail(err)
	}
	if file.Toolchain != "" && !pinned["toolchain"] {
		if _, err := p.Runner.Run(ctx, dir, "go", "get", "toolchain@latest"); err != nil {
			return fail(err)
		}
	}
	if _, err := p.Runner.Run(ctx, dir, "go", "get", "-u", "-t", "./..."); err != nil {
		return fail(err)
	}
	if len(held) > 0 {
		if _, err := p.Runner.Run(ctx, dir, "go", append([]string{"get"}, held...)...); err != nil {
			return fail(err)
		}
	}
	return nil
}

// PostUpdate implements packager.Packager: tidy the module, and refresh the
// vendor directory of a module that vendors its dependencies.
func (p *Packager) PostUpdate(ctx context.Context, root string, instance packager.Instance) error {
	dir := dirOf(root, instance)
	if _, err := p.Runner.Run(ctx, dir, "go", "mod", "tidy"); err != nil {
		return fmt.Errorf("tidy %s: %w", instance.Scope(), err)
	}
	// vendor/modules.txt is what `go mod vendor` writes.
	if _, err := os.Stat(filepath.Join(dir, "vendor", "modules.txt")); err == nil {
		if _, err := p.Runner.Run(ctx, dir, "go", "mod", "vendor"); err != nil {
			return fmt.Errorf("vendor %s: %w", instance.Scope(), err)
		}
	}
	return nil
}

func dirOf(root string, instance packager.Instance) string {
	return filepath.Join(root, filepath.FromSlash(instance.Dir))
}
