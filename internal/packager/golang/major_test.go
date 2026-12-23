package golang

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bombfork/updater/internal/packager"
)

func TestSplitModulePath(t *testing.T) {
	tests := []struct {
		path string
		want modulePath
		next string
	}{
		{"example.com/mod", modulePath{base: "example.com/mod", major: 1}, "example.com/mod/v2"},
		{"example.com/mod/v86", modulePath{base: "example.com/mod", major: 86}, "example.com/mod/v87"},
		{"gopkg.in/yaml.v2", modulePath{base: "gopkg.in/yaml", major: 2, gopkg: true}, "gopkg.in/yaml.v3"},
	}
	for _, tt := range tests {
		got, ok := splitModulePath(tt.path)
		if !ok || got != tt.want {
			t.Errorf("splitModulePath(%q) = %+v, %v; want %+v", tt.path, got, ok, tt.want)
			continue
		}
		if at := got.at(got.major); at != tt.path {
			t.Errorf("%+v.at(%d) = %q, want %q", got, got.major, at, tt.path)
		}
		if next := got.at(got.major + 1); next != tt.next {
			t.Errorf("%+v.at(%d) = %q, want %q", got, got.major+1, next, tt.next)
		}
	}
}

// existingRunner answers `go list -m path@latest` from the latest version
// of the module paths that exist, and `go mod edit -json` with a fixed
// go.mod.
type existingRunner struct {
	goMod  string
	latest map[string]string
	calls  []string
}

func (r *existingRunner) Run(_ context.Context, _ string, name string, args ...string) ([]byte, error) {
	command := strings.Join(append([]string{name}, args...), " ")
	r.calls = append(r.calls, command)
	if command == "go mod edit -json" {
		return []byte(r.goMod), nil
	}
	if rest, ok := strings.CutPrefix(command, "go list -mod=mod -m -json "); ok {
		if version, ok := r.latest[strings.TrimSuffix(rest, "@latest")]; ok {
			return []byte(`{"Version": "` + version + `"}`), nil
		}
		return nil, errors.New("no matching versions")
	}
	return nil, nil
}

const majorsGoMod = `{
	"Require": [
		{"Path": "example.com/client/v86", "Version": "v86.0.0"},
		{"Path": "example.com/current/v2", "Version": "v2.1.0"},
		{"Path": "example.com/first", "Version": "v1.4.0"},
		{"Path": "gopkg.in/yaml.v2", "Version": "v2.4.0"},
		{"Path": "example.com/transitive", "Version": "v1.0.0", "Indirect": true}
	]
}`

func TestMajors(t *testing.T) {
	runner := &existingRunner{goMod: majorsGoMod, latest: map[string]string{
		"example.com/client/v87": "v87.1.0",
		"example.com/client/v88": "v88.0.0",
		// Only pre-releases so far: not a major to move to.
		"example.com/client/v89": "v89.0.0-beta.2",
		"example.com/first/v2":   "v2.3.0",
		"gopkg.in/yaml.v3":       "v3.0.1",
		// A major without release does not hide the released one after it.
		"example.com/current/v3": "v3.0.0-rc.1",
		"example.com/current/v4": "v4.0.0",
		// Not looked at: the module is not required directly.
		"example.com/transitive/v2": "v2.0.0",
	}}
	p := &Packager{Runner: runner}

	got, err := p.Majors(context.Background(), "/repo", packager.Instance{Packager: "go", Dir: "."})
	if err != nil {
		t.Fatal(err)
	}
	want := []packager.Major{
		{Dependency: "example.com/client", From: "v86", To: "v88"},
		{Dependency: "example.com/current", From: "v2", To: "v4"},
		{Dependency: "example.com/first", From: "v1", To: "v2"},
		{Dependency: "gopkg.in/yaml", From: "v2", To: "v3"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Majors() = %+v, want %+v", got, want)
	}
	for _, call := range runner.calls {
		if strings.Contains(call, "example.com/transitive") {
			t.Errorf("asked about an indirect module: %s", call)
		}
	}
}

func TestMajorsIgnorePreReleases(t *testing.T) {
	// go-git as it stood: a v6 module path with alphas and betas only.
	runner := &existingRunner{
		goMod: `{"Require": [{"Path": "example.com/git/v5", "Version": "v5.19.5"}]}`,
		latest: map[string]string{
			"example.com/git/v6": "v6.0.0-beta.2",
		},
	}
	p := &Packager{Runner: runner}

	got, err := p.Majors(context.Background(), "/repo", packager.Instance{Packager: "go", Dir: "."})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("Majors() = %+v, want none: v6 has no release", got)
	}
}

func TestReleased(t *testing.T) {
	for version, want := range map[string]bool{
		"v6.0.0":                             true,
		"v1.2.3":                             true,
		"v6.0.0-beta.2":                      false,
		"v6.0.0-alpha.1":                     false,
		"v0.0.0-20231006140011-7918f672742d": false,
		"":                                   false,
		"bogus":                              false,
	} {
		if got := released(version); got != want {
			t.Errorf("released(%q) = %v, want %v", version, got, want)
		}
	}
}

func TestUpdateMajor(t *testing.T) {
	root := t.TempDir()
	source := `package main

import (
	"fmt"

	"example.com/client/v86"
	sub "example.com/client/v86/sub/pkg"
	"example.com/client/v860/unrelated"
	"example.com/other"
)

// "example.com/client/v86" in a comment and a string stays as it is.
var _ = "example.com/client/v86"

func main() { fmt.Println(client.X, sub.Y, unrelated.Z, other.W) }
`
	writeFile(t, filepath.Join(root, "main.go"), source)
	writeFile(t, filepath.Join(root, "internal", "x", "x.go"), "package x\n\nimport _ \"example.com/client/v86\"\n")
	// A nested module and a vendor directory are not this module's files.
	nested := "package y\n\nimport _ \"example.com/client/v86\"\n"
	writeFile(t, filepath.Join(root, "tools", "go.mod"), "module example.com/app/tools\n")
	writeFile(t, filepath.Join(root, "tools", "y.go"), nested)
	writeFile(t, filepath.Join(root, "vendor", "v", "v.go"), nested)

	runner := &existingRunner{goMod: majorsGoMod}
	p := &Packager{Runner: runner}
	major := packager.Major{Dependency: "example.com/client", From: "v86", To: "v88"}

	if err := p.UpdateMajor(context.Background(), root, packager.Instance{Packager: "go", Dir: "."}, major); err != nil {
		t.Fatal(err)
	}

	if want := []string{"go mod edit -json", "go get example.com/client/v88@latest"}; !reflect.DeepEqual(runner.calls, want) {
		t.Errorf("calls = %q, want %q", runner.calls, want)
	}
	want := strings.NewReplacer(
		`"example.com/client/v86"`+"\n\tsub", `"example.com/client/v88"`+"\n\tsub",
		`"example.com/client/v86/sub/pkg"`, `"example.com/client/v88/sub/pkg"`,
	).Replace(source)
	if got := readFile(t, filepath.Join(root, "main.go")); got != want {
		t.Errorf("main.go =\n%s\nwant\n%s", got, want)
	}
	if got := readFile(t, filepath.Join(root, "internal", "x", "x.go")); !strings.Contains(got, `"example.com/client/v88"`) {
		t.Errorf("internal/x/x.go was not rewritten:\n%s", got)
	}
	for _, untouched := range []string{filepath.Join("tools", "y.go"), filepath.Join("vendor", "v", "v.go")} {
		if got := readFile(t, filepath.Join(root, untouched)); got != nested {
			t.Errorf("%s was rewritten:\n%s", untouched, got)
		}
	}
}

func TestUpdateMajorUnknownDependency(t *testing.T) {
	p := &Packager{Runner: &existingRunner{goMod: majorsGoMod}}
	major := packager.Major{Dependency: "example.com/absent", From: "v1", To: "v2"}

	err := p.UpdateMajor(context.Background(), t.TempDir(), packager.Instance{Packager: "go", Dir: "."}, major)
	if err == nil || !strings.Contains(err.Error(), "does not require") {
		t.Errorf("err = %v, want a missing requirement error", err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}
