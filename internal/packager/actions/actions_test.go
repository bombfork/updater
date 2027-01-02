package actions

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

const (
	shaOld = "1111111111111111111111111111111111111111"
	shaNew = "2222222222222222222222222222222222222222"
	shaTop = "3333333333333333333333333333333333333333"
)

// tagsOf is what GitHub would answer for each repository.
var tagsOf = map[string][]Tag{
	"actions/checkout": {
		{Name: "v6", SHA: shaNew},
		{Name: "v6.0.1", SHA: shaNew},
		{Name: "v6.0.0", SHA: shaOld},
		{Name: "v5", SHA: shaOld},
	},
	"jdx/mise-action": {
		{Name: "v6.0.0", SHA: shaTop},
		{Name: "v5.7.0", SHA: shaNew},
		{Name: "v5.7.0-rc.1", SHA: shaTop},
		{Name: "v5.6.2", SHA: shaOld},
		{Name: "v5", SHA: shaNew},
	},
	"bombfork/updater": {
		{Name: "v0.5.0", SHA: shaNew},
		{Name: "v0.4.0", SHA: shaOld},
	},
	"appleboy/discord-action": {
		{Name: "v1.3.0", SHA: shaNew},
		{Name: "v1.2.0", SHA: shaOld},
	},
	"example/current": {
		{Name: "v2.0.0", SHA: shaOld},
	},
}

func newPackager() (*Packager, *[]string) {
	var asked []string
	return &Packager{Tags: func(_ context.Context, repo string) ([]Tag, error) {
		asked = append(asked, repo)
		tags, ok := tagsOf[repo]
		if !ok {
			return nil, errors.New("no such repository")
		}
		return tags, nil
	}}, &asked
}

func write(t *testing.T, root, path, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, root, path string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path))) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

const workflow = `name: ci

on: push

jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@` + shaOld + ` # v6
      - uses: jdx/mise-action@` + shaOld + ` # v5.6.2
        with:
          cache: false
      - name: Update
        id: updater
        uses: bombfork/updater@` + shaOld + ` # v0.4.0
        with:
          version: v0.4.0
          dry-run: false
      - name: Unrelated version input
        run: echo
        env:
          version: v0.4.0
      - uses: appleboy/discord-action@v1.2.0
        with:
          message: "bumped"
      - uses: "example/current@v2.0.0"
      - uses: actions/checkout@v5
      - uses: example/branch@main
      - uses: example/bare@` + shaOld + `
      - uses: ./
      - uses: docker://alpine:3
`

const instanceDir = "."

var instance = packager.Instance{Packager: Name, Dir: instanceDir}

func TestDetect(t *testing.T) {
	p, _ := newPackager()

	empty := t.TempDir()
	write(t, empty, ".github/workflows/local.yml", "steps:\n  - uses: ./\n  - uses: example/branch@main\n")
	if got, err := p.Detect(empty); err != nil || len(got) != 0 {
		t.Errorf("Detect() without pin = %+v, %v; want none", got, err)
	}

	root := t.TempDir()
	write(t, root, ".github/workflows/ci.yml", workflow)
	got, err := p.Detect(root)
	if err != nil {
		t.Fatal(err)
	}
	if want := []packager.Instance{instance}; !reflect.DeepEqual(got, want) {
		t.Errorf("Detect() = %+v, want %+v", got, want)
	}
}

func TestSnapshot(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".github/workflows/ci.yml", workflow)
	write(t, root, "action.yml", "runs:\n  steps:\n    - uses: actions/cache@"+shaOld+" # v5\n")
	p, _ := newPackager()

	got, err := p.Snapshot(context.Background(), root, instance)
	if err != nil {
		t.Fatal(err)
	}
	want := packager.Snapshot{
		// Pinned by the action the repository ships.
		{Name: "actions/cache", Version: "v5 1111111"},
		// v5 in one step, a commit of v6 in another: the same action at
		// two versions in one file keeps the last one read.
		{Name: "actions/checkout", Version: "v5", CI: true},
		{Name: "appleboy/discord-action", Version: "v1.2.0", CI: true},
		{Name: "bombfork/updater", Version: "v0.4.0 1111111", CI: true},
		{Name: "example/current", Version: "v2.0.0", CI: true},
		{Name: "jdx/mise-action", Version: "v5.6.2 1111111", CI: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Snapshot() =\n%+v\nwant\n%+v", got, want)
	}
}

func TestSnapshotTellsFilesApart(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".github/workflows/a.yml", "steps:\n  - uses: actions/checkout@"+shaOld+" # v6\n")
	write(t, root, ".github/workflows/b.yml", "steps:\n  - uses: actions/checkout@"+shaNew+" # v6\n")
	p, _ := newPackager()

	got, err := p.Snapshot(context.Background(), root, instance)
	if err != nil {
		t.Fatal(err)
	}
	want := packager.Snapshot{
		{Name: "actions/checkout (a.yml)", Version: "v6 1111111", CI: true},
		{Name: "actions/checkout (b.yml)", Version: "v6 2222222", CI: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Snapshot() = %+v, want %+v", got, want)
	}
}

func TestSnapshotOfAnActionPinnedInsideAndOutsideCI(t *testing.T) {
	const step = "steps:\n  - uses: actions/cache@"
	p, _ := newPackager()

	// The same version everywhere is one dependency, which ships.
	root := t.TempDir()
	write(t, root, ".github/workflows/ci.yml", step+shaOld+" # v5\n")
	write(t, root, "action.yml", step+shaOld+" # v5\n")
	got, err := p.Snapshot(context.Background(), root, instance)
	if err != nil {
		t.Fatal(err)
	}
	want := packager.Snapshot{{Name: "actions/cache", Version: "v5 1111111"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Snapshot() = %+v, want %+v", got, want)
	}

	write(t, root, ".github/workflows/ci.yml", step+shaNew+" # v5\n")
	got, err = p.Snapshot(context.Background(), root, instance)
	if err != nil {
		t.Fatal(err)
	}
	want = packager.Snapshot{
		{Name: "actions/cache (action.yml)", Version: "v5 1111111"},
		{Name: "actions/cache (ci.yml)", Version: "v5 2222222", CI: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Snapshot() = %+v, want %+v", got, want)
	}
}

func TestUpdateCompatible(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".github/workflows/ci.yml", workflow)
	p, _ := newPackager()

	if err := p.UpdateCompatible(context.Background(), root, instance, nil); err != nil {
		t.Fatal(err)
	}

	want := `name: ci

on: push

jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@` + shaNew + ` # v6
      - uses: jdx/mise-action@` + shaNew + ` # v5.7.0
        with:
          cache: false
      - name: Update
        id: updater
        uses: bombfork/updater@` + shaNew + ` # v0.5.0
        with:
          version: v0.5.0
          dry-run: false
      - name: Unrelated version input
        run: echo
        env:
          version: v0.4.0
      - uses: appleboy/discord-action@` + shaNew + ` # v1.3.0
        with:
          message: "bumped"
      - uses: "example/current@` + shaOld + `" # v2.0.0
      - uses: actions/checkout@` + shaOld + ` # v5
      - uses: example/branch@main
      - uses: example/bare@` + shaOld + `
      - uses: ./
      - uses: docker://alpine:3
`
	if got := read(t, root, ".github/workflows/ci.yml"); got != want {
		t.Errorf("workflow after update =\n%s\nwant\n%s", got, want)
	}
}

func TestUpdateCompatibleWithPins(t *testing.T) {
	root := t.TempDir()
	content := "steps:\n" +
		"  - uses: actions/checkout@" + shaOld + " # v6\n" +
		"  - uses: jdx/mise-action@" + shaOld + " # v5.6.2\n"
	write(t, root, ".github/workflows/ci.yml", content)
	p, asked := newPackager()

	if err := p.UpdateCompatible(context.Background(), root, instance, []string{"jdx/mise-action"}); err != nil {
		t.Fatal(err)
	}
	want := "steps:\n" +
		"  - uses: actions/checkout@" + shaNew + " # v6\n" +
		"  - uses: jdx/mise-action@" + shaOld + " # v5.6.2\n"
	if got := read(t, root, ".github/workflows/ci.yml"); got != want {
		t.Errorf("workflow after update =\n%s\nwant\n%s", got, want)
	}
	if strings.Join(*asked, ",") != "actions/checkout" {
		t.Errorf("asked = %q, want no request for the pinned action", *asked)
	}
}

func TestUpdateCompatibleLeavesGeneratedFilesAlone(t *testing.T) {
	root := t.TempDir()
	generated := "# Generated by bombfork releaser. Do not edit by hand.\nsteps:\n  - uses: jdx/mise-action@" + shaOld + " # v5.6.2\n"
	write(t, root, ".github/workflows/releaser.yml", generated)
	p, asked := newPackager()

	if got, err := p.Detect(root); err != nil || len(got) != 0 {
		t.Errorf("Detect() = %+v, %v; want none", got, err)
	}
	if err := p.UpdateCompatible(context.Background(), root, instance, nil); err != nil {
		t.Fatal(err)
	}
	if got := read(t, root, ".github/workflows/releaser.yml"); got != generated {
		t.Errorf("generated file was changed:\n%s", got)
	}
	if len(*asked) != 0 {
		t.Errorf("asked for tags of %q", *asked)
	}
}

func TestUpdateCompatibleAsksOncePerRepository(t *testing.T) {
	root := t.TempDir()
	step := "  - uses: actions/checkout@" + shaOld + " # v6\n"
	write(t, root, ".github/workflows/a.yml", "steps:\n"+step+step)
	write(t, root, ".github/workflows/b.yaml", "steps:\n"+step)
	p, asked := newPackager()

	if err := p.UpdateCompatible(context.Background(), root, instance, nil); err != nil {
		t.Fatal(err)
	}
	if strings.Join(*asked, ",") != "actions/checkout" {
		t.Errorf("asked = %q, want one request for actions/checkout", *asked)
	}
	for _, file := range []string{".github/workflows/a.yml", ".github/workflows/b.yaml"} {
		if got := read(t, root, file); strings.Contains(got, shaOld) {
			t.Errorf("%s still has the old commit:\n%s", file, got)
		}
	}
}

func TestUpdateCompatibleFailsOnUnknownRepository(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".github/workflows/ci.yml", "steps:\n  - uses: example/unknown@v1.0.0\n")
	p, _ := newPackager()

	if err := p.UpdateCompatible(context.Background(), root, instance, nil); err == nil {
		t.Error("UpdateCompatible() with unreadable tags: want an error")
	}
}

func TestUpdateCompatiblePinsTagReferences(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".github/workflows/ci.yml", "steps:\n"+
		"  - uses: actions/checkout@v6\n"+
		"  - uses: actions/checkout@v6 # full history needed\n"+
		"  - uses: actions/checkout@v6 # v6\n"+
		"  - uses: 'actions/checkout@v6'\n"+
		"  - uses: actions/checkout/sub/path@v6\n"+
		"  - uses: jdx/mise-action@v5.6.2 #pinned by hand\n")
	p, _ := newPackager()

	if err := p.UpdateCompatible(context.Background(), root, instance, nil); err != nil {
		t.Fatal(err)
	}
	want := "steps:\n" +
		"  - uses: actions/checkout@" + shaNew + " # v6\n" +
		"  - uses: actions/checkout@" + shaNew + " # v6 full history needed\n" +
		"  - uses: actions/checkout@" + shaNew + " # v6\n" +
		"  - uses: 'actions/checkout@" + shaNew + "' # v6\n" +
		"  - uses: actions/checkout/sub/path@" + shaNew + " # v6\n" +
		"  - uses: jdx/mise-action@" + shaNew + " # v5.7.0 pinned by hand\n"
	got := read(t, root, ".github/workflows/ci.yml")
	if got != want {
		t.Errorf("workflow after update =\n%s\nwant\n%s", got, want)
	}

	// What was written reads back as the same pins, and a second update
	// changes nothing.
	if err := p.UpdateCompatible(context.Background(), root, instance, nil); err != nil {
		t.Fatal(err)
	}
	if again := read(t, root, ".github/workflows/ci.yml"); again != want {
		t.Errorf("second update changed the workflow:\n%s", again)
	}
}

func TestResolve(t *testing.T) {
	tags := []Tag{
		{Name: "v3.0.0", SHA: shaTop},
		{Name: "v2.4.0", SHA: shaNew},
		{Name: "v2.4.0-beta.1", SHA: shaTop},
		{Name: "v2.3.1", SHA: shaOld},
		{Name: "v2", SHA: shaNew},
		{Name: "2.5.0", SHA: shaTop},
	}
	tests := []struct {
		name    string
		tags    []Tag
		current pin
		want    pin
		wantOK  bool
	}{
		{"commit of a full version moves within its major", tags[:5],
			pin{tag: "v2.3.1", sha: shaOld}, pin{tag: "v2.4.0", sha: shaNew}, true},
		{"tag reference moves within its major, to a commit", tags[:5],
			pin{tag: "v2.3.1"}, pin{tag: "v2.4.0", sha: shaNew}, true},
		{"tag reference of the newest version is pinned to its commit", tags[:5],
			pin{tag: "v2.4.0"}, pin{tag: "v2.4.0", sha: shaNew}, true},
		{"tag reference newer than every tag stays as it is", tags[:5],
			pin{tag: "v2.9.0"}, pin{tag: "v2.9.0"}, true},
		{"tags without v are versions too", tags,
			pin{tag: "v2.3.1", sha: shaOld}, pin{tag: "2.5.0", sha: shaTop}, true},
		{"commit of a moving tag follows the tag", tags[:5],
			pin{tag: "v2", sha: shaOld}, pin{tag: "v2", sha: shaNew}, true},
		{"moving tag reference is pinned to the commit of the tag", tags[:5],
			pin{tag: "v2"}, pin{tag: "v2", sha: shaNew}, true},
		{"moving tag reference whose tag does not exist", tags[:5],
			pin{tag: "v7"}, pin{tag: "v7"}, false},
		{"already the newest", tags[:5],
			pin{tag: "v2.4.0", sha: shaNew}, pin{tag: "v2.4.0", sha: shaNew}, true},
		{"never goes back", tags[:5],
			pin{tag: "v2.9.0", sha: shaTop}, pin{tag: "v2.9.0", sha: shaTop}, true},
		{"no tag of that major", tags[:5],
			pin{tag: "v1.0.0", sha: shaOld}, pin{tag: "v1.0.0", sha: shaOld}, false},
		{"moving tag that does not exist", tags[:5],
			pin{tag: "v7", sha: shaOld}, pin{tag: "v7", sha: shaOld}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := resolve(tt.tags, tt.current)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("resolve() = %+v, %v; want %+v, %v", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}
