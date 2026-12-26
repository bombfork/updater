package rolling

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/bombfork/updater/internal/github"
	"github.com/bombfork/updater/internal/packager"
)

const (
	branchName = "updater/go/compatible"
	bot        = "updater[bot]"
	human      = "ada"
)

// Commits as the API reports them, by origin.
var (
	byUpdater = github.Commit{SHA: "c1", Author: bot, Committer: github.WebFlow}
	pushed    = github.Commit{SHA: "c2", Author: human, Committer: human}
	webEdit   = github.Commit{SHA: "c2", Author: human, Committer: github.WebFlow}
	amended   = github.Commit{SHA: "c1", Author: bot, Committer: human}
	// What the "Update branch" button of a pull request adds.
	baseMerged = github.Commit{SHA: "m1", Author: human, Committer: github.WebFlow, Merge: true}
)

// fakeHost is an in-memory repository with at most one rolling branch and
// one pull request. It records every write.
type fakeHost struct {
	branch *github.Branch
	// ahead and changed are the commits and the files the branch has over
	// its base; truncated says the list of files is incomplete.
	ahead     []github.Commit
	changed   []github.ChangedFile
	truncated bool
	pr        *github.PullRequest
	comments  []string
	// branches are the ones Branches lists, whatever the prefix.
	branches []string
	// tree is the SHA CreateTree answers with.
	tree   string
	writes []string
	// refused and assignErr are what Assign answers with.
	refused   []string
	assignErr error
}

func (f *fakeHost) Branch(context.Context, string) (*github.Branch, error) {
	if f.branch == nil {
		return nil, github.ErrNotFound
	}
	return f.branch, nil
}

func (f *fakeHost) Branches(context.Context, string) ([]string, error) { return f.branches, nil }

func (f *fakeHost) Ahead(context.Context, string, string) (*github.Ahead, error) {
	return &github.Ahead{Commits: f.ahead, Files: f.changed, Truncated: f.truncated}, nil
}

func (f *fakeHost) CreateTree(_ context.Context, parent string, files []github.FileChange) (string, error) {
	f.writes = append(f.writes, fmt.Sprintf("tree on %s with %d files", parent, len(files)))
	return f.tree, nil
}

func (f *fakeHost) CreateCommit(_ context.Context, parent, tree, message string) (string, error) {
	subject, _, _ := strings.Cut(message, "\n")
	f.writes = append(f.writes, fmt.Sprintf("commit %q on %s with %s", subject, parent, tree))
	return "new-commit", nil
}

func (f *fakeHost) SetBranch(_ context.Context, branch, sha string) error {
	f.writes = append(f.writes, fmt.Sprintf("set %s to %s", branch, sha))
	return nil
}

func (f *fakeHost) DeleteBranch(_ context.Context, branch string) error {
	f.writes = append(f.writes, "delete "+branch)
	return nil
}

func (f *fakeHost) OpenPullRequest(context.Context, string) (*github.PullRequest, error) {
	if f.pr == nil {
		return nil, github.ErrNotFound
	}
	return f.pr, nil
}

func (f *fakeHost) CreatePullRequest(_ context.Context, branch, base, title, _ string) (*github.PullRequest, error) {
	f.writes = append(f.writes, fmt.Sprintf("open %q from %s into %s", title, branch, base))
	return &github.PullRequest{Number: 12, URL: "https://example.com/12"}, nil
}

func (f *fakeHost) Assign(_ context.Context, number int, logins []string) ([]string, error) {
	f.writes = append(f.writes, fmt.Sprintf("assign #%d to %s", number, strings.Join(logins, ",")))
	return f.refused, f.assignErr
}

func (f *fakeHost) UpdatePullRequest(_ context.Context, number int, title, _ string) error {
	f.writes = append(f.writes, fmt.Sprintf("retitle #%d %q", number, title))
	return nil
}

func (f *fakeHost) ClosePullRequest(_ context.Context, number int) error {
	f.writes = append(f.writes, fmt.Sprintf("close #%d", number))
	return nil
}

func (f *fakeHost) Comments(context.Context, int) ([]string, error) { return f.comments, nil }

func (f *fakeHost) Comment(_ context.Context, number int, _ string) error {
	f.writes = append(f.writes, fmt.Sprintf("comment on #%d", number))
	return nil
}

const message = "deps(go): bump go deps\n\n- example.com/a v1.0.0 -> v1.1.0\n"

var (
	goMod = []byte("module x\n\nrequire example.com/a v1.1.0\n")
	goSum = []byte("example.com/a v1.1.0 h1:abc=\n")
)

var proposal = Proposal{
	Branch:  branchName,
	Message: message,
	Files: []github.FileChange{
		{Path: "go.mod", Content: goMod},
		{Path: "go.sum", Content: goSum},
		{Path: "vendor/old.go", Delete: true},
	},
}

// asProposed is what a branch that already holds the proposal changes.
func asProposed() []github.ChangedFile {
	return []github.ChangedFile{
		{Path: "go.mod", SHA: github.BlobSHA(goMod)},
		{Path: "go.sum", SHA: github.BlobSHA(goSum)},
		{Path: "vendor/old.go", SHA: "whatever-it-was", Removed: true},
	}
}

// older is what a branch built for an earlier version of the dependency
// changes.
func older() []github.ChangedFile {
	files := asProposed()
	files[0].SHA = github.BlobSHA([]byte("module x\n\nrequire example.com/a v1.0.5\n"))
	return files
}

// existing is a branch updater built earlier, on a base that has moved since
// unless stated otherwise.
func existing() *github.Branch {
	return &github.Branch{SHA: "c1", TreeSHA: "t1", Parents: []string{"old-base"}}
}

// openPR is the pull request updater itself would have opened for proposal.
func openPR() *github.PullRequest {
	title, body := pullRequestText(message, "")
	return &github.PullRequest{Author: bot, Number: 7, URL: "https://example.com/7", Title: title, Body: body}
}

func apply(t *testing.T, host *fakeHost, p Proposal, dryRun bool) Outcome {
	t.Helper()
	s := &Sync{Host: host, Base: "main", BaseSHA: "base", DryRun: dryRun}
	outcome, err := s.Apply(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	return outcome
}

var rebuild = []string{
	"tree on base with 3 files",
	`commit "deps(go): bump go deps" on base with t2`,
	"set updater/go/compatible to new-commit",
}

func TestApply(t *testing.T) {
	tests := []struct {
		name       string
		host       *fakeHost
		proposal   Proposal
		wantAction Action
		wantNumber int
		wantWrites []string
	}{
		{
			name:       "nothing proposed, nothing there",
			host:       &fakeHost{},
			proposal:   Proposal{Branch: branchName},
			wantAction: None,
		},
		{
			name:       "first proposal opens the pull request",
			host:       &fakeHost{tree: "t2"},
			proposal:   proposal,
			wantAction: Created,
			wantNumber: 12,
			wantWrites: append(append([]string{}, rebuild...),
				`open "deps(go): bump go deps" from updater/go/compatible into main`),
		},
		{
			name: "a pull request that proposes the same thing is left as it is",
			host: &fakeHost{
				tree:    "t2",
				branch:  existing(),
				ahead:   []github.Commit{byUpdater},
				changed: asProposed(),
				pr:      openPR(),
			},
			proposal:   proposal,
			wantAction: Unchanged,
			wantNumber: 7,
			// Not even a tree is created: the base has moved, and rebuilding
			// would only run the checks again for the same changes.
		},
		{
			name: "the base branch merged in with Update branch changes nothing either",
			host: &fakeHost{
				tree:    "t2",
				branch:  &github.Branch{SHA: "m1", TreeSHA: "t9", Parents: []string{"c1", "base"}},
				ahead:   []github.Commit{byUpdater, baseMerged},
				changed: asProposed(),
				pr:      openPR(),
			},
			proposal:   proposal,
			wantAction: Unchanged,
			wantNumber: 7,
		},
		{
			name: "a newer version rebuilds the branch",
			host: &fakeHost{
				tree:    "t2",
				branch:  existing(),
				ahead:   []github.Commit{byUpdater},
				changed: older(),
				pr:      openPR(),
			},
			proposal:   proposal,
			wantAction: Updated,
			wantNumber: 7,
			wantWrites: rebuild,
		},
		{
			name: "a file the proposal no longer changes rebuilds the branch",
			host: &fakeHost{
				tree:    "t2",
				branch:  existing(),
				ahead:   []github.Commit{byUpdater},
				changed: append(asProposed(), github.ChangedFile{Path: "extra.txt", SHA: "x"}),
				pr:      openPR(),
			},
			proposal:   proposal,
			wantAction: Updated,
			wantNumber: 7,
			wantWrites: rebuild,
		},
		{
			name: "a deletion that became a change rebuilds the branch",
			host: &fakeHost{
				tree:   "t2",
				branch: existing(),
				ahead:  []github.Commit{byUpdater},
				changed: []github.ChangedFile{
					{Path: "go.mod", SHA: github.BlobSHA(goMod)},
					{Path: "go.sum", SHA: github.BlobSHA(goSum)},
					{Path: "vendor/old.go", SHA: "still-there"},
				},
				pr: openPR(),
			},
			proposal:   proposal,
			wantAction: Updated,
			wantNumber: 7,
			wantWrites: rebuild,
		},
		{
			name: "an incomplete list of changed files rebuilds the branch",
			host: &fakeHost{
				tree:      "t2",
				branch:    existing(),
				ahead:     []github.Commit{byUpdater},
				changed:   asProposed(),
				truncated: true,
				pr:        openPR(),
			},
			proposal:   proposal,
			wantAction: Updated,
			wantNumber: 7,
			wantWrites: rebuild,
		},
		{
			name: "a stale description is refreshed without touching the branch",
			host: &fakeHost{
				tree:    "t2",
				branch:  existing(),
				ahead:   []github.Commit{byUpdater},
				changed: asProposed(),
				pr:      &github.PullRequest{Author: bot, Number: 7, Title: "deps(go): bump go deps", Body: "old"},
			},
			proposal:   proposal,
			wantAction: Updated,
			wantNumber: 7,
			wantWrites: []string{`retitle #7 "deps(go): bump go deps"`},
		},
		{
			name: "a branch without pull request gets one",
			host: &fakeHost{
				tree:    "t2",
				branch:  existing(),
				ahead:   []github.Commit{byUpdater},
				changed: asProposed(),
			},
			proposal:   proposal,
			wantAction: Created,
			wantNumber: 12,
			wantWrites: []string{`open "deps(go): bump go deps" from updater/go/compatible into main`},
		},
		{
			name: "nothing left to propose closes the pull request",
			host: &fakeHost{
				branch:  existing(),
				ahead:   []github.Commit{byUpdater},
				changed: asProposed(),
				pr:      openPR(),
			},
			proposal:   Proposal{Branch: branchName},
			wantAction: Closed,
			wantNumber: 7,
			wantWrites: []string{"close #7", "delete updater/go/compatible"},
		},
		{
			name: "a touched branch is left alone and explained",
			host: &fakeHost{
				tree:    "t2",
				branch:  existing(),
				ahead:   []github.Commit{byUpdater, pushed},
				changed: older(),
				pr:      openPR(),
			},
			proposal:   proposal,
			wantAction: LeftAlone,
			wantNumber: 7,
			wantWrites: []string{"comment on #7"},
		},
		{
			name: "a commit made in the web interface counts as touched",
			host: &fakeHost{
				branch: existing(),
				ahead:  []github.Commit{byUpdater, webEdit},
				pr:     openPR(),
			},
			proposal:   proposal,
			wantAction: LeftAlone,
			wantNumber: 7,
			wantWrites: []string{"comment on #7"},
		},
		{
			name: "an amended updater commit counts as touched",
			host: &fakeHost{
				branch: existing(),
				ahead:  []github.Commit{amended},
				pr:     openPR(),
			},
			proposal:   proposal,
			wantAction: LeftAlone,
			wantNumber: 7,
			wantWrites: []string{"comment on #7"},
		},
		{
			name: "a merge made elsewhere and pushed counts as touched",
			host: &fakeHost{
				branch: existing(),
				ahead:  []github.Commit{byUpdater, {SHA: "m2", Author: human, Committer: human, Merge: true}},
				pr:     openPR(),
			},
			proposal:   proposal,
			wantAction: LeftAlone,
			wantNumber: 7,
			wantWrites: []string{"comment on #7"},
		},
		{
			name: "a commit pushed after Update branch still counts as touched",
			host: &fakeHost{
				branch: existing(),
				ahead:  []github.Commit{byUpdater, baseMerged, pushed},
				pr:     openPR(),
			},
			proposal:   proposal,
			wantAction: LeftAlone,
			wantNumber: 7,
			wantWrites: []string{"comment on #7"},
		},
		{
			name: "several commits by updater are not a touched branch",
			host: &fakeHost{
				tree:    "t2",
				branch:  existing(),
				ahead:   []github.Commit{byUpdater, {SHA: "c2", Author: bot, Committer: github.WebFlow}},
				changed: older(),
				pr:      openPR(),
			},
			proposal:   proposal,
			wantAction: Updated,
			wantNumber: 7,
			wantWrites: rebuild,
		},
		{
			name: "a touched branch is explained only once",
			host: &fakeHost{
				branch:   existing(),
				ahead:    []github.Commit{byUpdater, pushed},
				pr:       openPR(),
				comments: []string{"thanks!", leftAloneComment},
			},
			proposal:   proposal,
			wantAction: LeftAlone,
			wantNumber: 7,
		},
		{
			name: "a touched branch is not closed when nothing is left to propose",
			host: &fakeHost{
				branch:   existing(),
				ahead:    []github.Commit{byUpdater, pushed},
				pr:       openPR(),
				comments: []string{leftAloneComment},
			},
			proposal:   Proposal{Branch: branchName},
			wantAction: LeftAlone,
			wantNumber: 7,
		},
		{
			name: "a touched branch whose pull request was closed is taken over",
			host: &fakeHost{
				tree:    "t2",
				branch:  existing(),
				ahead:   []github.Commit{byUpdater, pushed},
				changed: append(asProposed(), github.ChangedFile{Path: "fix.go", SHA: "f"}),
			},
			proposal:   proposal,
			wantAction: Created,
			wantNumber: 12,
			wantWrites: append(append([]string{}, rebuild...),
				`open "deps(go): bump go deps" from updater/go/compatible into main`),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			outcome := apply(t, tt.host, tt.proposal, false)
			if outcome.Action != tt.wantAction || outcome.Number != tt.wantNumber {
				t.Errorf("outcome = %s #%d, want %s #%d", outcome.Action, outcome.Number, tt.wantAction, tt.wantNumber)
			}
			if !reflect.DeepEqual(tt.host.writes, tt.wantWrites) {
				t.Errorf("writes =\n%q\nwant\n%q", tt.host.writes, tt.wantWrites)
			}
		})
	}
}

func TestApplyDryRunWritesNothing(t *testing.T) {
	touched := []github.Commit{byUpdater, pushed}
	stale := &github.PullRequest{Author: bot, Number: 7, Title: "deps(go): bump go deps", Body: "old"}
	tests := []struct {
		name     string
		host     *fakeHost
		proposal Proposal
		want     Action
	}{
		{"create", &fakeHost{}, proposal, Created},
		{"update", &fakeHost{branch: existing(), ahead: []github.Commit{byUpdater}, changed: older(), pr: openPR()}, proposal, Updated},
		// A dry run reads enough to tell a pull request that would not move.
		{"unchanged", &fakeHost{branch: existing(), ahead: []github.Commit{byUpdater}, changed: asProposed(), pr: openPR()}, proposal, Unchanged},
		{"description only", &fakeHost{branch: existing(), ahead: []github.Commit{byUpdater}, changed: asProposed(), pr: stale}, proposal, Updated},
		{"close", &fakeHost{branch: existing(), ahead: []github.Commit{byUpdater}, pr: openPR()}, Proposal{Branch: branchName}, Closed},
		{"left alone", &fakeHost{branch: existing(), pr: openPR(), ahead: touched}, proposal, LeftAlone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			outcome := apply(t, tt.host, tt.proposal, true)
			if outcome.Action != tt.want {
				t.Errorf("action = %s, want %s", outcome.Action, tt.want)
			}
			if len(tt.host.writes) != 0 {
				t.Errorf("dry run wrote %q", tt.host.writes)
			}
		})
	}
}

func TestPullRequestText(t *testing.T) {
	title, body := pullRequestText(message, "")
	if title != "deps(go): bump go deps" {
		t.Errorf("title = %q", title)
	}
	if !strings.HasPrefix(body, "- example.com/a v1.0.0 -> v1.1.0\n\n---\n") {
		t.Errorf("body = %q", body)
	}

	title, body = pullRequestText("deps(go): bump go deps\n", "")
	if title != "deps(go): bump go deps" || !strings.HasPrefix(body, "---\n") {
		t.Errorf("without commit body: title = %q, body = %q", title, body)
	}
}

func TestCompatibleBranch(t *testing.T) {
	tests := map[string]packager.Instance{
		"updater/go/compatible":       {Packager: "go", Dir: "."},
		"updater/go/tools/compatible": {Packager: "go", Dir: "tools"},
	}
	for want, instance := range tests {
		if got := CompatibleBranch(instance); got != want {
			t.Errorf("CompatibleBranch(%+v) = %q, want %q", instance, got, want)
		}
	}
}

func TestApplyAssignsThePullRequestItOpens(t *testing.T) {
	tests := []struct {
		name        string
		host        *fakeHost
		assignees   []string
		wantWrites  []string
		wantWarning string
	}{
		{
			name:       "opened",
			host:       &fakeHost{tree: "t2"},
			assignees:  []string{"ada", "grace"},
			wantWrites: append(append([]string{}, rebuild...), `open "deps(go): bump go deps" from updater/go/compatible into main`, "assign #12 to ada,grace"),
		},
		{
			name:       "no one to assign",
			host:       &fakeHost{tree: "t2"},
			wantWrites: append(append([]string{}, rebuild...), `open "deps(go): bump go deps" from updater/go/compatible into main`),
		},
		{
			// Who is assigned to a pull request that is already open is up
			// to the repository.
			name:       "already open",
			host:       &fakeHost{tree: "t2", branch: existing(), ahead: []github.Commit{byUpdater}, pr: openPR()},
			assignees:  []string{"ada"},
			wantWrites: rebuild,
		},
		{
			name:        "an account GitHub does not assign",
			host:        &fakeHost{tree: "t2", refused: []string{"grace"}},
			assignees:   []string{"ada", "grace"},
			wantWrites:  append(append([]string{}, rebuild...), `open "deps(go): bump go deps" from updater/go/compatible into main`, "assign #12 to ada,grace"),
			wantWarning: "not assigned to grace: GitHub only assigns to accounts with access to the repository",
		},
		{
			name:        "the assignment fails",
			host:        &fakeHost{tree: "t2", assignErr: errors.New("assign pull request #12: boom")},
			assignees:   []string{"ada"},
			wantWrites:  append(append([]string{}, rebuild...), `open "deps(go): bump go deps" from updater/go/compatible into main`, "assign #12 to ada"),
			wantWarning: "not assigned: assign pull request #12: boom",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &Sync{Host: tt.host, Base: "main", BaseSHA: "base", Assignees: tt.assignees}
			got, err := s.Apply(context.Background(), proposal)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(tt.host.writes, tt.wantWrites) {
				t.Errorf("writes = %q, want %q", tt.host.writes, tt.wantWrites)
			}
			if got.Warning != tt.wantWarning {
				t.Errorf("warning = %q, want %q", got.Warning, tt.wantWarning)
			}
		})
	}
}

func TestApplyDryRunAssignsNoOne(t *testing.T) {
	host := &fakeHost{tree: "t2"}
	s := &Sync{Host: host, Base: "main", BaseSHA: "base", DryRun: true, Assignees: []string{"ada"}}
	if _, err := s.Apply(context.Background(), proposal); err != nil {
		t.Fatal(err)
	}
	if len(host.writes) != 0 {
		t.Errorf("dry run wrote %q", host.writes)
	}
}
