package rolling

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/bombfork/updater/internal/github"
	"github.com/bombfork/updater/internal/packager"
	"github.com/bombfork/updater/internal/update"
)

// fakePackager has one dependency per instance; updating the instances listed
// in outdated moves it from 1.0.0 to 1.1.0.
type fakePackager struct {
	instances []packager.Instance
	outdated  map[string]bool
	worktree  *fakeWorktree
	updateErr error
}

func (f *fakePackager) Name() string { return "go" }

func (f *fakePackager) Detect(string) ([]packager.Instance, error) { return f.instances, nil }

func (f *fakePackager) Snapshot(_ context.Context, _ string, i packager.Instance) (packager.Snapshot, error) {
	version := "1.0.0"
	if f.worktree.dirty[i.Dir] {
		version = "1.1.0"
	}
	return packager.Snapshot{{Name: "a", Version: version}}, nil
}

func (f *fakePackager) UpdateCompatible(_ context.Context, _ string, i packager.Instance, _ []string) error {
	if f.updateErr != nil {
		return f.updateErr
	}
	if f.outdated[i.Dir] {
		f.worktree.dirty[i.Dir] = true
	}
	return nil
}

func (f *fakePackager) PostUpdate(context.Context, string, packager.Instance) error { return nil }

// fakeWorktree tracks which instance directories hold an applied update.
type fakeWorktree struct {
	dirty    map[string]bool
	restores int
}

func (f *fakeWorktree) Changes(context.Context) ([]github.FileChange, error) {
	var files []github.FileChange
	for dir := range f.dirty {
		files = append(files, github.FileChange{Path: dir + "/go.mod"})
	}
	return files, nil
}

func (f *fakeWorktree) Restore(context.Context) error {
	f.restores++
	f.dirty = map[string]bool{}
	return nil
}

func targetsOf(t *testing.T, fake *fakePackager) []update.Target {
	t.Helper()
	plan, err := update.NewPlan("/repo", []packager.Packager{fake}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return plan.Targets
}

func TestCompatible(t *testing.T) {
	worktree := &fakeWorktree{dirty: map[string]bool{}}
	fake := &fakePackager{
		instances: []packager.Instance{
			{Packager: "go", Dir: "."},
			{Packager: "go", Dir: "tools"},
			{Packager: "go", Dir: "current"},
		},
		outdated: map[string]bool{".": true, "tools": true},
		worktree: worktree,
	}
	host := &fakeHost{tree: "t1"}
	sync := &Sync{Host: host, Base: "main", BaseSHA: "base"}

	outcomes, err := Compatible(context.Background(), "/repo", targetsOf(t, fake), worktree, sync)
	if err != nil {
		t.Fatal(err)
	}

	type summary struct {
		branch  string
		action  Action
		changes int
	}
	var got []summary
	for _, o := range outcomes {
		got = append(got, summary{o.Branch, o.Action, len(o.Changes)})
	}
	want := []summary{
		{"updater/go/compatible", Created, 1},
		{"updater/go/tools/compatible", Created, 1},
		{"updater/go/current/compatible", None, 0},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("outcomes = %+v, want %+v", got, want)
	}

	// Each proposal must hold the files of its own instance only, which the
	// restore between instances guarantees.
	wantWrites := []string{
		"tree on base with 1 files",
		`commit "deps(go): bump go deps" on base with t1`,
		"set updater/go/compatible to new-commit",
		`open "deps(go): bump go deps" from updater/go/compatible into main`,
		"tree on base with 1 files",
		`commit "deps(go/tools): bump go deps" on base with t1`,
		"set updater/go/tools/compatible to new-commit",
		`open "deps(go/tools): bump go deps" from updater/go/tools/compatible into main`,
	}
	if !reflect.DeepEqual(host.writes, wantWrites) {
		t.Errorf("writes =\n%q\nwant\n%q", host.writes, wantWrites)
	}
	if worktree.restores != 3 {
		t.Errorf("restored %d times, want once per instance (3)", worktree.restores)
	}
}

func TestCompatibleRestoresAfterFailure(t *testing.T) {
	boom := errors.New("boom")
	worktree := &fakeWorktree{dirty: map[string]bool{}}
	fake := &fakePackager{
		instances: []packager.Instance{{Packager: "go", Dir: "."}},
		worktree:  worktree,
		updateErr: boom,
	}
	sync := &Sync{Host: &fakeHost{}, Base: "main", BaseSHA: "base"}

	_, err := Compatible(context.Background(), "/repo", targetsOf(t, fake), worktree, sync)
	if !errors.Is(err, boom) {
		t.Errorf("err = %v, want %v", err, boom)
	}
	if worktree.restores != 1 {
		t.Errorf("restored %d times, want 1", worktree.restores)
	}
}
