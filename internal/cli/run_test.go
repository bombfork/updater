package cli

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/bombfork/updater/internal/github"
	"github.com/bombfork/updater/internal/packager"
	"github.com/bombfork/updater/internal/rolling"
)

// stubWorktree is a clone whose only possible change is the one the stub
// packager makes.
type stubWorktree struct {
	clean   bool
	updated map[string]bool
}

func (s *stubWorktree) Clean(context.Context) (bool, error) { return s.clean, nil }

func (s *stubWorktree) Changes(context.Context) ([]github.FileChange, error) {
	return []github.FileChange{{Path: "deps.lock", Content: []byte("a 1.1.0\n")}}, nil
}

func (s *stubWorktree) Restore(context.Context) error {
	clear(s.updated)
	return nil
}

// stubHost is a repository that accepts everything, and is empty but for the
// branches listed in existing.
type stubHost struct {
	opened   []string
	assigned []string
	existing map[string]bool
}

func (s *stubHost) Branch(_ context.Context, name string) (*github.Branch, error) {
	if s.existing[name] {
		return &github.Branch{SHA: "c1"}, nil
	}
	return nil, github.ErrNotFound
}

func (*stubHost) Branches(context.Context, string) ([]string, error) { return nil, nil }

func (*stubHost) Ahead(context.Context, string, string) (*github.Ahead, error) {
	return &github.Ahead{}, nil
}

func (*stubHost) CreateTree(context.Context, string, []github.FileChange) (string, error) {
	return "tree", nil
}

func (*stubHost) CreateCommit(context.Context, string, string, string) (string, error) {
	return "commit", nil
}

func (*stubHost) SetBranch(context.Context, string, string) error { return nil }

func (*stubHost) DeleteBranch(context.Context, string) error { return nil }

func (*stubHost) OpenPullRequest(context.Context, string) (*github.PullRequest, error) {
	return nil, github.ErrNotFound
}

func (s *stubHost) CreatePullRequest(_ context.Context, branch, _, _, _ string) (*github.PullRequest, error) {
	s.opened = append(s.opened, branch)
	return &github.PullRequest{Number: 3, URL: "https://example.com/3"}, nil
}

func (s *stubHost) Assign(_ context.Context, _ int, logins []string) ([]string, error) {
	s.assigned = append(s.assigned, logins...)
	return nil, nil
}

func (*stubHost) UpdatePullRequest(context.Context, int, string, string) error { return nil }

func (*stubHost) ClosePullRequest(context.Context, int) error { return nil }

func (*stubHost) Comments(context.Context, int) ([]string, error) { return nil, nil }

func (*stubHost) Comment(context.Context, int, string) error { return nil }

// withRunEnv makes the run command use a stub clone and a stub repository,
// and a stub packager working on that clone.
func withRunEnv(t *testing.T, clean bool, instances ...packager.Instance) *stubHost {
	t.Helper()
	updated := map[string]bool{}
	withPackagers(t, &stubPackager{instances: instances, updated: updated})

	host := &stubHost{}
	previous := newRunEnv
	newRunEnv = func(_ context.Context, _ string, dryRun bool) (*runEnv, error) {
		return &runEnv{
			Worktree: &stubWorktree{clean: clean, updated: updated},
			Sync:     &rolling.Sync{Host: host, Base: "main", BaseSHA: "base", DryRun: dryRun},
		}, nil
	}
	t.Cleanup(func() { newRunEnv = previous })
	return host
}

func TestRunCommand(t *testing.T) {
	host := withRunEnv(t, true,
		packager.Instance{Packager: "stub", Dir: "."},
		packager.Instance{Packager: "stub", Dir: "current"},
	)

	got, err := run(t, "run")
	if err != nil {
		t.Fatal(err)
	}
	want := `==> stub: 1 changed, pull request #3 opened
    https://example.com/3
==> stub/current: up to date
`
	if got != want {
		t.Errorf("output =\n%s\nwant\n%s", got, want)
	}
	if len(host.opened) != 1 || host.opened[0] != "updater/stub/compatible" {
		t.Errorf("opened = %q, want [updater/stub/compatible]", host.opened)
	}
}

func TestRunCommandDryRun(t *testing.T) {
	host := withRunEnv(t, true, packager.Instance{Packager: "stub", Dir: "."})

	got, err := run(t, "run", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	want := `dry run: nothing is written to GitHub
==> stub: 1 changed, pull request would be opened

deps(stub): bump stub deps

- a 1.0.0 -> 1.1.0

`
	if got != want {
		t.Errorf("output =\n%s\nwant\n%s", got, want)
	}
	if len(host.opened) != 0 {
		t.Errorf("dry run opened %q", host.opened)
	}
}

func TestRunCommandStopsOnABranchInTheWay(t *testing.T) {
	for _, dryRun := range []bool{false, true} {
		host := withRunEnv(t, true, packager.Instance{Packager: "stub", Dir: "."})
		host.existing = map[string]bool{"updater": true}

		args := []string{"run"}
		if dryRun {
			args = append(args, "--dry-run")
		}
		got, err := run(t, args...)
		if err == nil || !strings.Contains(err.Error(), `a branch named "updater" is in the way`) {
			t.Errorf("dry run %v: err = %v, want the branch to be named", dryRun, err)
		}
		// Nothing is updated or proposed once the branch is found.
		if strings.Contains(got, "==>") || len(host.opened) != 0 {
			t.Errorf("dry run %v: output = %q, opened = %q; want nothing done", dryRun, got, host.opened)
		}
	}
}

func TestRunCommandRefusesDirtyWorktree(t *testing.T) {
	withRunEnv(t, false, packager.Instance{Packager: "stub", Dir: "."})

	_, err := run(t, "run")
	if err == nil || !strings.Contains(err.Error(), "not clean") {
		t.Errorf("err = %v, want a working tree error", err)
	}
}

func TestGithubTokenRequiresAppForRealRun(t *testing.T) {
	for _, name := range appCredentials {
		t.Setenv(name, "")
	}
	t.Setenv("GH_TOKEN", "personal-token")

	if _, err := githubToken(false); err == nil || !strings.Contains(err.Error(), "GH_TKN_APP_ID") {
		t.Errorf("err = %v, want a missing GitHub App credentials error", err)
	}
}

func TestDescribe(t *testing.T) {
	instance := packager.Instance{Packager: "go", Dir: "tools"}
	changes := []packager.Change{{Name: "a"}, {Name: "b"}}
	tests := []struct {
		outcome rolling.Outcome
		changes []packager.Change
		dryRun  bool
		want    string
	}{
		{rolling.Outcome{Action: rolling.None}, nil, false, "==> go/tools: up to date"},
		{rolling.Outcome{Action: rolling.Updated, Number: 4}, changes, false, "==> go/tools: 2 changed, pull request #4 updated"},
		{rolling.Outcome{Action: rolling.Updated, Number: 4}, changes, true, "==> go/tools: 2 changed, pull request #4 would be updated"},
		{rolling.Outcome{Action: rolling.Unchanged, Number: 4}, changes, false, "==> go/tools: 2 changed, pull request #4 already up to date"},
		{rolling.Outcome{Action: rolling.Closed, Number: 4}, nil, false, "==> go/tools: up to date, pull request #4 closed"},
		{rolling.Outcome{Action: rolling.Closed, Number: 4}, nil, true, "==> go/tools: up to date, pull request #4 would be closed"},
		{rolling.Outcome{Action: rolling.LeftAlone, Number: 4, URL: "https://example.com/4"}, changes, false,
			"==> go/tools: pull request #4 left alone, its branch has commits from someone else\n    https://example.com/4"},
	}
	for _, tt := range tests {
		got := describe(rolling.InstanceOutcome{Instance: instance, Changes: tt.changes, Outcome: tt.outcome}, tt.dryRun)
		if got != tt.want {
			t.Errorf("describe(%s, dryRun=%v) =\n%s\nwant\n%s", tt.outcome.Action, tt.dryRun, got, tt.want)
		}
	}
}

func TestRunCommandAssignees(t *testing.T) {
	host := withRunEnv(t, true, packager.Instance{Packager: "stub", Dir: "."})

	// As a variable holds them: spaces, a leading @, a login given twice.
	if _, err := run(t, "run", "--assignees", "ada, @grace ,ada"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"ada", "grace"}; !reflect.DeepEqual(host.assigned, want) {
		t.Errorf("assigned = %q, want %q", host.assigned, want)
	}
}

func TestRunCommandWithoutAssignees(t *testing.T) {
	host := withRunEnv(t, true, packager.Instance{Packager: "stub", Dir: "."})

	// What the workflow passes when the variable is not set.
	if _, err := run(t, "run", "--assignees", ""); err != nil {
		t.Fatal(err)
	}
	if len(host.assigned) != 0 {
		t.Errorf("assigned = %q, want no one", host.assigned)
	}
}

func TestDescribeWarning(t *testing.T) {
	outcome := rolling.InstanceOutcome{
		Instance: packager.Instance{Packager: "stub", Dir: "."},
		Changes:  []packager.Change{{}},
		Outcome:  rolling.Outcome{Action: rolling.Created, Number: 3, URL: "https://example.com/3", Warning: "not assigned to grace"},
	}
	want := "==> stub: 1 changed, pull request #3 opened\n    https://example.com/3\n    warning: not assigned to grace"
	if got := describe(outcome, false); got != want {
		t.Errorf("describe() =\n%s\nwant\n%s", got, want)
	}
	if got := summary([]rolling.InstanceOutcome{outcome}, false, nil); !strings.Contains(got, "| [#3](https://example.com/3) opened<br>**Warning:** not assigned to grace |\n") {
		t.Errorf("summary misses the warning:\n%s", got)
	}
}
