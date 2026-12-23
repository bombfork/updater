package rolling

import (
	"context"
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
)

// fakeHost is an in-memory repository with at most one rolling branch and
// one pull request. It records every write.
type fakeHost struct {
	branch   *github.Branch
	ahead    []github.Commit
	pr       *github.PullRequest
	comments []string
	// branches are the ones Branches lists, whatever the prefix.
	branches []string
	// tree is the SHA CreateTree answers with.
	tree   string
	writes []string
}

func (f *fakeHost) Branch(context.Context, string) (*github.Branch, error) {
	if f.branch == nil {
		return nil, github.ErrNotFound
	}
	return f.branch, nil
}

func (f *fakeHost) Branches(context.Context, string) ([]string, error) { return f.branches, nil }

func (f *fakeHost) CommitsAhead(context.Context, string, string) ([]github.Commit, error) {
	return f.ahead, nil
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

var proposal = Proposal{
	Branch:  branchName,
	Message: message,
	Files:   []github.FileChange{{Path: "go.mod", Content: []byte("module x\n")}},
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
			host:       &fakeHost{tree: "t1"},
			proposal:   proposal,
			wantAction: Created,
			wantNumber: 12,
			wantWrites: []string{
				"tree on base with 1 files",
				`commit "deps(go): bump go deps" on base with t1`,
				"set updater/go/compatible to new-commit",
				`open "deps(go): bump go deps" from updater/go/compatible into main`,
			},
		},
		{
			name: "same proposal on the same base changes nothing",
			host: &fakeHost{
				tree:   "t1",
				branch: &github.Branch{SHA: "c1", TreeSHA: "t1", Parents: []string{"base"}},
				ahead:  []github.Commit{byUpdater},
				pr:     openPR(),
			},
			proposal:   proposal,
			wantAction: Unchanged,
			wantNumber: 7,
			wantWrites: []string{"tree on base with 1 files"},
		},
		{
			name: "new content rebuilds the branch",
			host: &fakeHost{
				tree:   "t2",
				branch: &github.Branch{SHA: "c1", TreeSHA: "t1", Parents: []string{"base"}},
				ahead:  []github.Commit{byUpdater},
				pr:     openPR(),
			},
			proposal:   proposal,
			wantAction: Updated,
			wantNumber: 7,
			wantWrites: []string{
				"tree on base with 1 files",
				`commit "deps(go): bump go deps" on base with t2`,
				"set updater/go/compatible to new-commit",
			},
		},
		{
			name: "a moved base rebuilds the branch",
			host: &fakeHost{
				tree:   "t1",
				branch: &github.Branch{SHA: "c1", TreeSHA: "t1", Parents: []string{"old-base"}},
				ahead:  []github.Commit{byUpdater},
				pr:     openPR(),
			},
			proposal:   proposal,
			wantAction: Updated,
			wantNumber: 7,
			wantWrites: []string{
				"tree on base with 1 files",
				`commit "deps(go): bump go deps" on base with t1`,
				"set updater/go/compatible to new-commit",
			},
		},
		{
			name: "a stale description is refreshed",
			host: &fakeHost{
				tree:   "t1",
				branch: &github.Branch{SHA: "c1", TreeSHA: "t1", Parents: []string{"base"}},
				ahead:  []github.Commit{byUpdater},
				pr:     &github.PullRequest{Author: bot, Number: 7, Title: "deps(go): bump go deps", Body: "old"},
			},
			proposal:   proposal,
			wantAction: Updated,
			wantNumber: 7,
			wantWrites: []string{
				"tree on base with 1 files",
				`retitle #7 "deps(go): bump go deps"`,
			},
		},
		{
			name: "a branch without pull request gets one",
			host: &fakeHost{
				tree:   "t1",
				branch: &github.Branch{SHA: "c1", TreeSHA: "t1", Parents: []string{"base"}},
			},
			proposal:   proposal,
			wantAction: Created,
			wantNumber: 12,
			wantWrites: []string{
				"tree on base with 1 files",
				`open "deps(go): bump go deps" from updater/go/compatible into main`,
			},
		},
		{
			name: "nothing left to propose closes the pull request",
			host: &fakeHost{
				branch: &github.Branch{SHA: "c1", TreeSHA: "t1", Parents: []string{"base"}},
				ahead:  []github.Commit{byUpdater},
				pr:     openPR(),
			},
			proposal:   Proposal{Branch: branchName},
			wantAction: Closed,
			wantNumber: 7,
			wantWrites: []string{"close #7", "delete updater/go/compatible"},
		},
		{
			name: "a touched branch is left alone and explained",
			host: &fakeHost{
				tree:   "t2",
				branch: &github.Branch{SHA: "c2", TreeSHA: "t9", Parents: []string{"c1"}},
				ahead:  []github.Commit{byUpdater, pushed},
				pr:     openPR(),
			},
			proposal:   proposal,
			wantAction: LeftAlone,
			wantNumber: 7,
			wantWrites: []string{"comment on #7"},
		},
		{
			name: "a commit made in the web interface counts as touched",
			host: &fakeHost{
				branch: &github.Branch{SHA: "c2", TreeSHA: "t9", Parents: []string{"c1"}},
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
				branch: &github.Branch{SHA: "c1", TreeSHA: "t9", Parents: []string{"base"}},
				ahead:  []github.Commit{amended},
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
				tree:   "t2",
				branch: &github.Branch{SHA: "c2", TreeSHA: "t1", Parents: []string{"c1"}},
				ahead:  []github.Commit{byUpdater, {SHA: "c2", Author: bot, Committer: github.WebFlow}},
				pr:     openPR(),
			},
			proposal:   proposal,
			wantAction: Updated,
			wantNumber: 7,
			wantWrites: []string{
				"tree on base with 1 files",
				`commit "deps(go): bump go deps" on base with t2`,
				"set updater/go/compatible to new-commit",
			},
		},
		{
			name: "a touched branch is explained only once",
			host: &fakeHost{
				branch:   &github.Branch{SHA: "c2", TreeSHA: "t9", Parents: []string{"c1"}},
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
				branch:   &github.Branch{SHA: "c2", TreeSHA: "t9", Parents: []string{"c1"}},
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
				tree:   "t2",
				branch: &github.Branch{SHA: "c2", TreeSHA: "t9", Parents: []string{"c1"}},
				ahead:  []github.Commit{byUpdater, pushed},
			},
			proposal:   proposal,
			wantAction: Created,
			wantNumber: 12,
			wantWrites: []string{
				"tree on base with 1 files",
				`commit "deps(go): bump go deps" on base with t2`,
				"set updater/go/compatible to new-commit",
				`open "deps(go): bump go deps" from updater/go/compatible into main`,
			},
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
	existing := &github.Branch{SHA: "c1", TreeSHA: "t1", Parents: []string{"base"}}
	tests := []struct {
		name     string
		host     *fakeHost
		proposal Proposal
		want     Action
	}{
		{"create", &fakeHost{}, proposal, Created},
		{"update", &fakeHost{branch: existing, pr: openPR()}, proposal, Updated},
		{"close", &fakeHost{branch: existing, pr: openPR()}, Proposal{Branch: branchName}, Closed},
		{"left alone", &fakeHost{branch: existing, pr: openPR(), ahead: touched}, proposal, LeftAlone},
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
