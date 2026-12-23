// Package rolling maintains the rolling pull requests of updater: each one
// lives on a fixed branch that is rebuilt from the base branch on every run.
package rolling

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/bombfork/updater/internal/github"
	"github.com/bombfork/updater/internal/packager"
)

// Host is the part of the GitHub repository that rolling pull requests
// need. *github.Repo implements it.
type Host interface {
	Branch(ctx context.Context, branch string) (*github.Branch, error)
	Branches(ctx context.Context, prefix string) ([]string, error)
	CommitsAhead(ctx context.Context, base, branch string) ([]github.Commit, error)
	CreateTree(ctx context.Context, parentSHA string, files []github.FileChange) (string, error)
	CreateCommit(ctx context.Context, parentSHA, treeSHA, message string) (string, error)
	SetBranch(ctx context.Context, branch, sha string) error
	DeleteBranch(ctx context.Context, branch string) error
	OpenPullRequest(ctx context.Context, branch string) (*github.PullRequest, error)
	CreatePullRequest(ctx context.Context, branch, base, title, body string) (*github.PullRequest, error)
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

	// A touched branch is only protected while its pull request is open:
	// closing the pull request hands the branch back.
	if branch != nil && pr != nil {
		touched, err := s.touched(ctx, p.Branch, pr)
		if err != nil {
			return outcome, err
		}
		if touched {
			outcome.Action = LeftAlone
			return outcome, s.explainLeftAlone(ctx, pr.Number)
		}
	}

	if len(p.Files) == 0 {
		return s.retire(ctx, outcome, branch != nil, pr)
	}
	return s.propose(ctx, outcome, p, branch, pr)
}

// touched reports whether the branch has a commit updater did not make.
//
// updater opens the pull request and creates its commits through the API,
// so its commits are authored by the account that opened the pull request
// and committed by GitHub. A commit pushed with git has another committer,
// even when it amends one of updater's; a commit made in the GitHub web
// interface has another author.
func (s *Sync) touched(ctx context.Context, branch string, pr *github.PullRequest) (bool, error) {
	commits, err := s.Host.CommitsAhead(ctx, s.Base, branch)
	if err != nil {
		return false, err
	}
	for _, c := range commits {
		if c.Author != pr.Author || c.Committer != github.WebFlow {
			return true, nil
		}
	}
	return false, nil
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

// propose rebuilds the branch when it does not already hold the proposed
// commit, and opens or refreshes the pull request.
func (s *Sync) propose(ctx context.Context, outcome Outcome, p Proposal, branch *github.Branch, pr *github.PullRequest) (Outcome, error) {
	title, body := pullRequestText(p.Message, p.Notes)

	if s.DryRun {
		// Telling an unchanged branch from one to rebuild needs the new
		// tree, which a dry run does not create.
		outcome.Action = Updated
		if pr == nil {
			outcome.Action = Created
		}
		return outcome, nil
	}

	tree, err := s.Host.CreateTree(ctx, s.BaseSHA, p.Files)
	if err != nil {
		return outcome, err
	}
	rebuilt := branch == nil || branch.TreeSHA != tree || !slices.Equal(branch.Parents, []string{s.BaseSHA})
	if rebuilt {
		sha, err := s.Host.CreateCommit(ctx, s.BaseSHA, tree, p.Message)
		if err != nil {
			return outcome, err
		}
		if err := s.Host.SetBranch(ctx, p.Branch, sha); err != nil {
			return outcome, err
		}
	}

	if pr == nil {
		created, err := s.Host.CreatePullRequest(ctx, p.Branch, s.Base, title, body)
		if err != nil {
			return outcome, err
		}
		outcome.Action, outcome.Number, outcome.URL = Created, created.Number, created.URL
		return outcome, nil
	}

	outcome.Action = Unchanged
	if rebuilt {
		outcome.Action = Updated
	}
	if pr.Title != title || pr.Body != body {
		outcome.Action = Updated
		if err := s.Host.UpdatePullRequest(ctx, pr.Number, title, body); err != nil {
			return outcome, err
		}
	}
	return outcome, nil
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
