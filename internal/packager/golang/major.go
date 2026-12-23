package golang

import (
	"context"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"

	"github.com/bombfork/updater/internal/packager"
)

// modulePath is a module path split around its major version. In Go a new
// major is a new path: example.com/mod, example.com/mod/v2, and for gopkg.in
// example.v1, example.v2.
type modulePath struct {
	// base is the path without major version.
	base string
	// major is 1 for a path without version, which covers v0 and v1.
	major int
	// gopkg is true for gopkg.in paths, which write the major as ".vN".
	gopkg bool
}

func splitModulePath(path string) (modulePath, bool) {
	prefix, pathMajor, ok := module.SplitPathVersion(path)
	if !ok {
		return modulePath{}, false
	}
	p := modulePath{base: prefix, major: 1, gopkg: strings.HasPrefix(path, "gopkg.in/")}
	if pathMajor != "" {
		// "/v2" or ".v2".
		n, err := strconv.Atoi(pathMajor[2:])
		if err != nil {
			return modulePath{}, false
		}
		p.major = n
	}
	return p, true
}

// at returns the path of the module at the given major.
func (p modulePath) at(major int) string {
	switch {
	case p.gopkg:
		return p.base + ".v" + strconv.Itoa(major)
	case major < 2:
		return p.base
	default:
		return p.base + "/v" + strconv.Itoa(major)
	}
}

func majorName(major int) string { return "v" + strconv.Itoa(major) }

// goMod is the part of `go mod edit -json` output that lists what the
// module requires.
type goMod struct {
	Require []struct {
		Path     string
		Indirect bool
	}
}

// Majors implements packager.MajorUpdater. For each module that go.mod
// requires directly, it asks for the following major paths until one does not
// exist.
func (p *Packager) Majors(ctx context.Context, root string, instance packager.Instance) ([]packager.Major, error) {
	dir := dirOf(root, instance)
	out, err := p.Runner.Run(ctx, dir, "go", "mod", "edit", "-json")
	if err != nil {
		return nil, fmt.Errorf("majors of %s: %w", instance.Scope(), err)
	}
	var file goMod
	if err := json.Unmarshal(out, &file); err != nil {
		return nil, fmt.Errorf("majors of %s: parse go mod edit output: %w", instance.Scope(), err)
	}

	var majors []packager.Major
	for _, require := range file.Require {
		if require.Indirect {
			continue
		}
		current, ok := splitModulePath(require.Path)
		if !ok {
			continue
		}
		// Every following path that exists is looked at, and the newest
		// one with a release is kept: a major that only has pre-releases
		// is not proposed, and does not hide a released one after it.
		newest := current.major
		for next := current.major + 1; ; next++ {
			version, exists := p.latest(ctx, dir, current.at(next))
			if !exists {
				break
			}
			if released(version) {
				newest = next
			}
		}
		if newest > current.major {
			majors = append(majors, packager.Major{
				Dependency: current.base,
				From:       majorName(current.major),
				To:         majorName(newest),
			})
		}
	}
	sort.Slice(majors, func(i, j int) bool { return majors[i].Dependency < majors[j].Dependency })
	return majors, nil
}

// latest returns the version the go command resolves "latest" to for a
// module path, and false when the path has no version at all. The go command
// fails for a path that does not exist, and also when it cannot reach the
// module proxy: in both cases there is no major to propose.
func (p *Packager) latest(ctx context.Context, dir, path string) (string, bool) {
	out, err := p.Runner.Run(ctx, dir, "go", "list", "-mod=mod", "-m", "-json", path+"@latest")
	if err != nil {
		return "", false
	}
	var listed struct{ Version string }
	if err := json.Unmarshal(out, &listed); err != nil {
		return "", false
	}
	return listed.Version, true
}

// released reports whether a version is a release. For a module path that
// only has pre-releases, "latest" is the newest of them: v6.0.0-beta.2 is
// not something to move a repository to. Pseudo-versions, which stand for a
// commit, are pre-releases too.
func released(version string) bool {
	return semver.IsValid(version) && semver.Prerelease(version) == ""
}

// UpdateMajor implements packager.MajorUpdater. The new major is required
// with `go get`, and the imports of the module are rewritten to its path:
// otherwise `go mod tidy` drops the new version, which nothing uses, and
// keeps the old one.
func (p *Packager) UpdateMajor(ctx context.Context, root string, instance packager.Instance, major packager.Major) error {
	dir := dirOf(root, instance)
	fail := func(err error) error {
		return fmt.Errorf("update %s to %s in %s: %w", major.Dependency, major.To, instance.Scope(), err)
	}

	oldPath, newPath, err := p.majorPaths(ctx, dir, major)
	if err != nil {
		return fail(err)
	}
	if _, err := p.Runner.Run(ctx, dir, "go", "get", newPath+"@latest"); err != nil {
		return fail(err)
	}
	if err := rewriteImports(dir, oldPath, newPath); err != nil {
		return fail(err)
	}
	return nil
}

// majorPaths finds the path go.mod requires for the dependency and the path
// of the major to move to.
func (p *Packager) majorPaths(ctx context.Context, dir string, major packager.Major) (oldPath, newPath string, err error) {
	out, err := p.Runner.Run(ctx, dir, "go", "mod", "edit", "-json")
	if err != nil {
		return "", "", err
	}
	var file goMod
	if err := json.Unmarshal(out, &file); err != nil {
		return "", "", fmt.Errorf("parse go mod edit output: %w", err)
	}
	to, err := strconv.Atoi(strings.TrimPrefix(major.To, "v"))
	if err != nil {
		return "", "", fmt.Errorf("%q is not a major version", major.To)
	}
	for _, require := range file.Require {
		current, ok := splitModulePath(require.Path)
		if ok && current.base == major.Dependency && majorName(current.major) == major.From {
			return require.Path, current.at(to), nil
		}
	}
	return "", "", fmt.Errorf("go.mod does not require %s at %s", major.Dependency, major.From)
}

// rewriteImports replaces, in the Go files of the module in dir, the imports
// of oldPath and of the packages under it by the same under newPath. Nested
// modules are separate instances and are left alone.
func rewriteImports(dir, oldPath, newPath string) error {
	return filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := entry.Name()
		if entry.IsDir() {
			if path == dir {
				return nil
			}
			if skippedDirs[name] || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") {
			return nil
		}
		return rewriteFileImports(path, oldPath, newPath)
	})
}

func rewriteFileImports(path, oldPath, newPath string) error {
	// The path comes from walking the module directory.
	content, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		return err
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, content, parser.ImportsOnly)
	if err != nil {
		// A file that does not parse is not ours to fix.
		return nil
	}

	// Replaced from the end, so that earlier offsets stay valid.
	changed := false
	for i := len(file.Imports) - 1; i >= 0; i-- {
		literal := file.Imports[i].Path
		imported, err := strconv.Unquote(literal.Value)
		if err != nil {
			continue
		}
		var replaced string
		switch {
		case imported == oldPath:
			replaced = newPath
		case strings.HasPrefix(imported, oldPath+"/"):
			replaced = newPath + strings.TrimPrefix(imported, oldPath)
		default:
			continue
		}
		start, end := fset.Position(literal.Pos()).Offset, fset.Position(literal.End()).Offset
		content = append(content[:start], append([]byte(strconv.Quote(replaced)), content[end:]...)...)
		changed = true
	}
	if !changed {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	// The path comes from walking the module directory.
	return os.WriteFile(path, content, info.Mode().Perm()) //nolint:gosec
}
