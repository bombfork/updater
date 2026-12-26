// Package rolling maintains the rolling pull requests of updater: each one
// lives on a fixed branch that is rebuilt from the base branch on every run.
package rolling

import (
	"context"
	"errors"
	"strings"

	"github.com/bombfork/updater/internal/github"
	"github.com/bombfork/updater/internal/packager"
)

// Host is the part of the GitHub repository that rolling pull requests
// need. *github.Repo implements it.
type Host interface {
	Branch(ctx context.Context, branch string) (*github.Branch, error)
	Branches(ctx context.Context, prefix string) ([]string, error)
	Ahead(ctx context.Context, base, branch string) (*github.Ahead, error)
	CreateTree(ctx context.Context, parentSHA string, files []github.FileChange) (string, error)
	CreateCommit(ctx context.Context, parentSHA, treeSHA, message string) (string, error)
	SetBranch(ctx context.Context, branch, sha string) error
	DeleteBranch(ctx context.Context, branch string) error
	OpenPullRequest(ctx context.Context, branch string) (*github.PullRequest, error)
	CreatePullRequest(ctx context.Context, branch, base, title, body string) (*github.PullRequest, error)
	Assign(ctx context.Context, number int, logins []string) ([]string, error)
	UpdatePullRequest(ctx context.Context, number int, title, body string) error
	ClosePullRequest(ctx context.Context, number int) error
	Comments(ctx context.Context, number int) ([]string, error)
	Comment(ctx context.Context, number int, body string) error
}

// CompatibleBranch is the branch of the compatible updates of an instance.
func CompatibleBranch(instance packager.Instance) string {
	return "updater/" + instance.Scope() + "/compatible"
}

// Proposal is what a rolling branch should hold: one commit on top of the
// base branch. Without files there is nothing to propose.
type Proposal struct {
	Branch string
	// Message is the commit message. Its subject is the pull request title
	// and its body opens the pull request description.
	Message string
	Files   []github.FileChange
	// Notes is added to the pull request description, after what comes
	// from the commit message.
	Notes string
}

// Action is what happened to a rolling pull request.
type Action string

const (
	// None: nothing to propose and nothing was there.
	None Action = "none"
	// Created: the pull request was opened.
	Created Action = "created"
	// Updated: the branch was rebuilt or the pull request text changed.
	Updated Action = "updated"
	// Unchanged: the pull request already proposes exactly this.
	Unchanged Action = "unchanged"
	// Closed: nothing is left to propose, the pull request was closed and
	// its branch removed.
	Closed Action = "closed"
	// LeftAlone: the branch has commits updater did not make.
	LeftAlone Action = "left alone"
	// Failed: the update could not be applied, so nothing was proposed.
	Failed Action = "failed"
)

// Outcome reports what Apply did, or would do in a dry run.
type Outcome struct {
	Branch string
	Action Action
	// Number and URL identify the pull request, when there is one.
	Number int
	URL    string
	// Warning tells what went wrong next to the action, without undoing it.
	Warning string
}

// Sync applies proposals to a repository.
type Sync struct {
	Host Host
	// Base is the branch pull requests target, BaseSHA the commit rolling
	// branches are rebuilt on.
	Base    string
	BaseSHA string
	// DryRun reads the repository but changes nothing.
	DryRun bool
	// Assignees are the logins a pull request is assigned to when it is
	// opened.
	Assignees []string
}

const footer = "\n---\n\n" +
	"This pull request is maintained by [updater](https://github.com/bombfork/updater), " +
	"which rebuilds it from the base branch on every run.\n\n" +
	"If someone else pushes commits to this branch, updater leaves the pull request alone " +
	"until it is closed.\n"

const leftAloneMarker = "<!-- updater:left-alone -->"

const leftAloneComment = leftAloneMarker + "\n" +
	"updater did not update this pull request: its branch has commits that updater did not make.\n\n" +
	"Close the pull request if you want updater to take over again. " +
	"It will open a fresh one on its next run.\n"

// Apply brings the rolling branch and pull request of p to the proposed
// state.
func (s *Sync) Apply(ctx context.Context, p Proposal) (Outcome, error) {
	outcome := Outcome{Branch: p.Branch, Action: None}

	branch, err := s.Host.Branch(ctx, p.Branch)
	if err != nil && !errors.Is(err, github.ErrNotFound) {
		return outcome, err
	}
	pr, err := s.Host.OpenPullRequest(ctx, p.Branch)
	if err != nil && !errors.Is(err, github.ErrNotFound) {
		return outcome, err
	}
	if pr != nil {
		outcome.Number, outcome.URL = pr.Number, pr.URL
	}

	// What the branch holds, to tell who put it there and whether it
	// already proposes the same thing.
	var ahead *github.Ahead
	if branch != nil {
		if ahead, err = s.Host.Ahead(ctx, s.Base, p.Branch); err != nil {
			return outcome, err
		}
	}

	// A touched branch is only protected while its pull request is open:
	// closing the pull request hands the branch back.
	if ahead != nil && pr != nil && touched(ahead, pr) {
		outcome.Action = LeftAlone
		return outcome, s.explainLeftAlone(ctx, pr.Number)
	}

	if len(p.Files) == 0 {
		return s.retire(ctx, outcome, branch != nil, pr)
	}
	return s.propose(ctx, outcome, p, ahead, pr)
}

// touched reports whether the branch has a commit updater did not make.
//
// updater opens the pull request and creates its commits through the API,
// so its commits are authored by the account that opened the pull request
// and committed by GitHub. A commit pushed with git has another committer,
// even when it amends one of updater's; a commit made in the GitHub web
// interface has another author.
//
// Merge commits made by GitHub do not count. They are what the "Update
// branch" button of a pull request adds to bring the base branch in, which
// changes nothing of what the pull request proposes. A merge made elsewhere
// and pushed can hold anything, and counts.
func touched(ahead *github.Ahead, pr *github.PullRequest) bool {
	for _, c := range ahead.Commits {
		if c.Merge && c.Committer == github.WebFlow {
			continue
		}
		if c.Author != pr.Author || c.Committer != github.WebFlow {
			return true
		}
	}
	return false
}

// sameContent reports whether a branch already changes exactly the proposed
// files, to exactly the proposed content. The base the branch was built on
// plays no part: a pull request that is only behind proposes the same thing.
func sameContent(ahead *github.Ahead, files []github.FileChange) bool {
	// Without the full list of what the branch changes, nothing can be said.
	if ahead == nil || ahead.Truncated || len(ahead.Files) != len(files) {
		return false
	}
	onBranch := make(map[string]github.ChangedFile, len(ahead.Files))
	for _, f := range ahead.Files {
		onBranch[f.Path] = f
	}
	for _, f := range files {
		existing, ok := onBranch[f.Path]
		if !ok || existing.Removed != f.Delete {
			return false
		}
		if !f.Delete && existing.SHA != github.BlobSHA(f.Content) {
			return false
		}
	}
	return true
}

// explainLeftAlone comments on the pull request, once.
func (s *Sync) explainLeftAlone(ctx context.Context, number int) error {
	if s.DryRun {
		return nil
	}
	comments, err := s.Host.Comments(ctx, number)
	if err != nil {
		return err
	}
	for _, body := range comments {
		if strings.Contains(body, leftAloneMarker) {
			return nil
		}
	}
	return s.Host.Comment(ctx, number, leftAloneComment)
}

// retire closes the pull request and removes the branch when nothing is left
// to propose.
func (s *Sync) retire(ctx context.Context, outcome Outcome, branchExists bool, pr *github.PullRequest) (Outcome, error) {
	if !branchExists && pr == nil {
		return outcome, nil
	}
	outcome.Action = Closed
	if s.DryRun {
		return outcome, nil
	}
	if pr != nil {
		if err := s.Host.ClosePullRequest(ctx, pr.Number); err != nil {
			return outcome, err
		}
	}
	if !branchExists {
		return outcome, nil
	}
	return outcome, s.Host.DeleteBranch(ctx, outcome.Branch)
}

// propose rebuilds the branch when it does not already propose the same
// changes, and opens or refreshes the pull request.
//
// A branch that proposes the same changes is left as it is, even when the
// base branch has moved since: rebuilding it would only run the checks of
// the pull request again for the same result. ahead is nil when the branch
// does not exist.
func (s *Sync) propose(ctx context.Context, outcome Outcome, p Proposal, ahead *github.Ahead, pr *github.PullRequest) (Outcome, error) {
	title, body := pullRequestText(p.Message, p.Notes)
	rebuild := !sameContent(ahead, p.Files)

	if rebuild && !s.DryRun {
		tree, err := s.Host.CreateTree(ctx, s.BaseSHA, p.Files)
		if err != nil {
			return outcome, err
		}
		sha, err := s.Host.CreateCommit(ctx, s.BaseSHA, tree, p.Message)
		if err != nil {
			return outcome, err
		}
		if err := s.Host.SetBranch(ctx, p.Branch, sha); err != nil {
			return outcome, err
		}
	}

	if pr == nil {
		outcome.Action = Created
		if s.DryRun {
			return outcome, nil
		}
		created, err := s.Host.CreatePullRequest(ctx, p.Branch, s.Base, title, body)
		if err != nil {
			return outcome, err
		}
		outcome.Number, outcome.URL = created.Number, created.URL
		outcome.Warning = s.assign(ctx, created.Number)
		return outcome, nil
	}

	outcome.Action = Unchanged
	if rebuild {
		outcome.Action = Updated
	}
	if pr.Title != title || pr.Body != body {
		outcome.Action = Updated
		if !s.DryRun {
			if err := s.Host.UpdatePullRequest(ctx, pr.Number, title, body); err != nil {
				return outcome, err
			}
		}
	}
	return outcome, nil
}

// assign assigns a pull request that was just opened, and returns what to
// report when it could not. The pull request is open either way: failing
// here would stop the run for the instances that come next, and the next
// run would find the pull request there and not come back to it.
func (s *Sync) assign(ctx context.Context, number int) string {
	if len(s.Assignees) == 0 {
		return ""
	}
	refused, err := s.Host.Assign(ctx, number, s.Assignees)
	switch {
	case err != nil:
		return "not assigned: " + err.Error()
	case len(refused) > 0:
		return "not assigned to " + strings.Join(refused, ", ") + ": GitHub only assigns to accounts with access to the repository"
	}
	return ""
}

// pullRequestText derives the title and description of a pull request from
// the message of its commit.
func pullRequestText(message, notes string) (title, body string) {
	title, rest, _ := strings.Cut(message, "\n")
	var parts []string
	for _, part := range []string{rest, notes} {
		if part = strings.TrimSpace(part); part != "" {
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return title, strings.TrimPrefix(footer, "\n")
	}
	return title, strings.Join(parts, "\n\n") + "\n" + footer
}
