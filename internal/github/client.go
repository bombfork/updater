// Package github wraps the GitHub API calls updater needs to maintain its
// branches and pull requests in one repository.
package github

import (
	"context"
	"crypto/sha1" //nolint:gosec // git object names, see BlobSHA
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	gh "github.com/google/go-github/v94/github"
)

// ErrNotFound is returned when a branch or a pull request does not exist.
var ErrNotFound = errors.New("not found")

// Repo gives access to one repository.
type Repo struct {
	gh    *gh.Client
	owner string
	name  string
}

// NewRepo returns a Repo authenticated with token.
func NewRepo(owner, name, token string) (*Repo, error) {
	client, err := gh.NewClient(gh.WithAuthToken(token))
	if err != nil {
		return nil, fmt.Errorf("create the GitHub client: %w", err)
	}
	return &Repo{gh: client, owner: owner, name: name}, nil
}

// newRepoAt returns a Repo that talks to the API served at baseURL.
func newRepoAt(owner, name string, httpClient *http.Client, baseURL string) (*Repo, error) {
	base := strings.TrimSuffix(baseURL, "/") + "/"
	client, err := gh.NewClient(gh.WithTransport(httpClient.Transport), gh.WithURLs(&base, nil))
	if err != nil {
		return nil, err
	}
	return &Repo{gh: client, owner: owner, name: name}, nil
}

// Slug is the "owner/name" form of the repository.
func (r *Repo) Slug() string { return r.owner + "/" + r.name }

// DefaultBranch returns the name of the default branch.
func (r *Repo) DefaultBranch(ctx context.Context) (string, error) {
	repo, _, err := r.gh.Repositories.Get(ctx, r.owner, r.name)
	if err != nil {
		return "", fmt.Errorf("get repository %s: %w", r.Slug(), err)
	}
	return repo.GetDefaultBranch(), nil
}

// Branch describes the commit a branch points at.
type Branch struct {
	SHA     string
	TreeSHA string
	// Parents are the SHAs of the parents of the head commit.
	Parents []string
}

// Branch returns the head of a branch, or ErrNotFound.
func (r *Repo) Branch(ctx context.Context, branch string) (*Branch, error) {
	ref, _, err := r.gh.Git.GetRef(ctx, r.owner, r.name, "heads/"+branch)
	if is404(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get branch %s: %w", branch, err)
	}
	sha := ref.GetObject().GetSHA()
	commit, _, err := r.gh.Git.GetCommit(ctx, r.owner, r.name, sha)
	if err != nil {
		return nil, fmt.Errorf("get commit %s: %w", sha, err)
	}
	out := &Branch{SHA: sha, TreeSHA: commit.GetTree().GetSHA()}
	for _, parent := range commit.Parents {
		out.Parents = append(out.Parents, parent.GetSHA())
	}
	return out, nil
}

// Branches lists the branches whose name starts with prefix.
func (r *Repo) Branches(ctx context.Context, prefix string) ([]string, error) {
	refs, _, err := r.gh.Git.ListMatchingRefs(ctx, r.owner, r.name, "heads/"+prefix)
	if err != nil {
		return nil, fmt.Errorf("list branches %s*: %w", prefix, err)
	}
	names := make([]string, 0, len(refs))
	for _, ref := range refs {
		names = append(names, strings.TrimPrefix(ref.GetRef(), "refs/heads/"))
	}
	return names, nil
}

// Commit is a commit of a branch, reduced to what tells its origin.
type Commit struct {
	SHA string
	// Author and Committer are GitHub logins, empty when GitHub matches
	// the commit to no account.
	Author    string
	Committer string
	// Merge is true for a commit with several parents.
	Merge bool
}

// WebFlow is the login GitHub commits under itself: commits created through
// its API or its web interface have it as committer.
const WebFlow = "web-flow"

// ChangedFile is a file a branch changes compared to its base.
type ChangedFile struct {
	Path string
	// SHA is the git blob of the file on the branch.
	SHA string
	// Removed is true when the branch deletes the file.
	Removed bool
}

// Ahead is what a branch has that its base does not.
type Ahead struct {
	// Commits are oldest first.
	Commits []Commit
	Files   []ChangedFile
	// Truncated is true when GitHub did not list every changed file.
	Truncated bool
}

// maxComparedFiles is how many changed files GitHub lists in a comparison.
const maxComparedFiles = 300

// Ahead compares branch to base: the commits only the branch has, and the
// files it changes since the two diverged.
func (r *Repo) Ahead(ctx context.Context, base, branch string) (*Ahead, error) {
	ahead := &Ahead{}
	opts := &gh.ListOptions{PerPage: 100}
	for page := 0; ; page++ {
		comparison, resp, err := r.gh.Repositories.CompareCommits(ctx, r.owner, r.name, base, branch, opts)
		if err != nil {
			return nil, fmt.Errorf("compare %s...%s: %w", base, branch, err)
		}
		for _, c := range comparison.Commits {
			ahead.Commits = append(ahead.Commits, Commit{
				SHA:       c.GetSHA(),
				Author:    c.GetAuthor().GetLogin(),
				Committer: c.GetCommitter().GetLogin(),
				Merge:     len(c.Parents) > 1,
			})
		}
		// The files are those of the whole comparison, repeated on every
		// page of commits.
		if page == 0 {
			for _, f := range comparison.Files {
				ahead.Files = append(ahead.Files, ChangedFile{
					Path:    f.GetFilename(),
					SHA:     f.GetSHA(),
					Removed: f.GetStatus() == "removed",
				})
				// A rename is one entry for GitHub, and two changes for
				// who writes the files: the new path and the old one gone.
				if f.GetStatus() == "renamed" {
					ahead.Files = append(ahead.Files, ChangedFile{Path: f.GetPreviousFilename(), Removed: true})
				}
			}
			ahead.Truncated = len(comparison.Files) >= maxComparedFiles
		}
		if resp.NextPage == 0 {
			return ahead, nil
		}
		opts.Page = resp.NextPage
	}
}

// BlobSHA returns the name git gives a file with this content, which is how
// GitHub identifies the files of a comparison.
func BlobSHA(content []byte) string {
	// SHA-1 is what git uses to name objects, not a security measure here.
	object := append(fmt.Appendf(nil, "blob %d\x00", len(content)), content...)
	sum := sha1.Sum(object) //nolint:gosec
	return hex.EncodeToString(sum[:])
}

// FileChange is one file to write or delete in a commit.
type FileChange struct {
	// Path is relative to the repository root, with forward slashes.
	Path string
	// Content is ignored when Delete is set.
	Content []byte
	// Executable selects mode 100755 instead of 100644.
	Executable bool
	Delete     bool
}

// CreateTree creates the tree of parentSHA with files applied and returns
// its SHA. Without files it returns the tree of parentSHA.
func (r *Repo) CreateTree(ctx context.Context, parentSHA string, files []FileChange) (string, error) {
	parent, _, err := r.gh.Git.GetCommit(ctx, r.owner, r.name, parentSHA)
	if err != nil {
		return "", fmt.Errorf("get commit %s: %w", parentSHA, err)
	}
	baseTree := parent.GetTree().GetSHA()
	if len(files) == 0 {
		return baseTree, nil
	}

	entries := make([]*gh.TreeEntry, 0, len(files))
	for _, f := range files {
		entry := &gh.TreeEntry{Path: new(f.Path), Mode: new("100644"), Type: new("blob")}
		if f.Delete {
			// An entry without SHA and content removes the path.
			entries = append(entries, entry)
			continue
		}
		if f.Executable {
			entry.Mode = new("100755")
		}
		blob, _, err := r.gh.Git.CreateBlob(ctx, r.owner, r.name, gh.Blob{
			Content:  base64.StdEncoding.EncodeToString(f.Content),
			Encoding: new("base64"),
		})
		if err != nil {
			return "", fmt.Errorf("create blob for %s: %w", f.Path, err)
		}
		entry.SHA = blob.SHA
		entries = append(entries, entry)
	}

	tree, _, err := r.gh.Git.CreateTree(ctx, r.owner, r.name, baseTree, entries)
	if err != nil {
		return "", fmt.Errorf("create tree: %w", err)
	}
	return tree.GetSHA(), nil
}

// CreateCommit creates a commit and returns its SHA.
//
// Author and committer are left out on purpose: GitHub then takes both from
// the token and, for a GitHub App installation token, signs the commit as
// the app. Giving an explicit identity turns that signature off.
func (r *Repo) CreateCommit(ctx context.Context, parentSHA, treeSHA, message string) (string, error) {
	commit, _, err := r.gh.Git.CreateCommit(ctx, r.owner, r.name, gh.Commit{
		Message: new(message),
		Tree:    &gh.Tree{SHA: new(treeSHA)},
		Parents: []*gh.Commit{{SHA: new(parentSHA)}},
	}, nil)
	if err != nil {
		return "", fmt.Errorf("create commit: %w", err)
	}
	return commit.GetSHA(), nil
}

// SetBranch points branch at sha, creating the branch or moving it even when
// that is not a fast-forward.
func (r *Repo) SetBranch(ctx context.Context, branch, sha string) error {
	ref := "heads/" + branch
	// Looked up first: updating a missing ref answers 422, like any other
	// validation failure.
	_, _, err := r.gh.Git.GetRef(ctx, r.owner, r.name, ref)
	switch {
	case err == nil:
		if _, _, err := r.gh.Git.UpdateRef(ctx, r.owner, r.name, ref, gh.UpdateRef{SHA: sha, Force: new(true)}); err != nil {
			return fmt.Errorf("update branch %s: %w", branch, err)
		}
	case is404(err):
		if _, _, err := r.gh.Git.CreateRef(ctx, r.owner, r.name, gh.CreateRef{Ref: "refs/" + ref, SHA: sha}); err != nil {
			if isUnprocessable(err) {
				// GitHub answers 422 without a reason when git cannot
				// store the name.
				return fmt.Errorf("create branch %s: %w (a branch whose name is the start of this one, or continues it, may be in the way)", branch, err)
			}
			return fmt.Errorf("create branch %s: %w", branch, err)
		}
	default:
		return fmt.Errorf("get branch %s: %w", branch, err)
	}
	return nil
}

// DeleteBranch removes a branch. A branch that is already gone is not an
// error.
func (r *Repo) DeleteBranch(ctx context.Context, branch string) error {
	_, err := r.gh.Git.DeleteRef(ctx, r.owner, r.name, "heads/"+branch)
	if err != nil && !is404(err) && !isUnprocessable(err) {
		return fmt.Errorf("delete branch %s: %w", branch, err)
	}
	return nil
}

// PullRequest is an open pull request.
type PullRequest struct {
	// Author is the login of the account that opened the pull request.
	Author string
	Number int
	Title  string
	Body   string
	URL    string
}

// OpenPullRequest returns the open pull request of a branch, or ErrNotFound.
func (r *Repo) OpenPullRequest(ctx context.Context, branch string) (*PullRequest, error) {
	prs, _, err := r.gh.PullRequests.List(ctx, r.owner, r.name, &gh.PullRequestListOptions{
		Head:        r.owner + ":" + branch,
		State:       "open",
		ListOptions: gh.ListOptions{PerPage: 1},
	})
	if err != nil {
		return nil, fmt.Errorf("list pull requests of %s: %w", branch, err)
	}
	if len(prs) == 0 {
		return nil, ErrNotFound
	}
	return convertPullRequest(prs[0]), nil
}

// CreatePullRequest opens a pull request from branch into base.
func (r *Repo) CreatePullRequest(ctx context.Context, branch, base, title, body string) (*PullRequest, error) {
	pr, _, err := r.gh.PullRequests.Create(ctx, r.owner, r.name, gh.CreatePullRequest{
		Title: new(title),
		Body:  new(body),
		Head:  branch,
		Base:  base,
	})
	if err != nil {
		return nil, fmt.Errorf("create pull request for %s: %w", branch, err)
	}
	return convertPullRequest(pr), nil
}

// Assign assigns a pull request to the given logins, on top of whoever is
// assigned already. It returns the logins GitHub did not take: it drops
// without an error those that cannot be assigned in the repository.
func (r *Repo) Assign(ctx context.Context, number int, logins []string) ([]string, error) {
	issue, _, err := r.gh.Issues.AddAssignees(ctx, r.owner, r.name, number, logins)
	if err != nil {
		return nil, fmt.Errorf("assign pull request #%d: %w", number, err)
	}
	var refused []string
	for _, login := range logins {
		taken := slices.ContainsFunc(issue.Assignees, func(u *gh.User) bool {
			return strings.EqualFold(u.GetLogin(), login)
		})
		if !taken {
			refused = append(refused, login)
		}
	}
	return refused, nil
}

// UpdatePullRequest replaces the title and body of a pull request.
func (r *Repo) UpdatePullRequest(ctx context.Context, number int, title, body string) error {
	_, _, err := r.gh.PullRequests.Edit(ctx, r.owner, r.name, number, &gh.PullRequest{
		Title: new(title),
		Body:  new(body),
	})
	if err != nil {
		return fmt.Errorf("update pull request #%d: %w", number, err)
	}
	return nil
}

// ClosePullRequest closes a pull request without merging it.
func (r *Repo) ClosePullRequest(ctx context.Context, number int) error {
	_, _, err := r.gh.PullRequests.Edit(ctx, r.owner, r.name, number, &gh.PullRequest{State: new("closed")})
	if err != nil {
		return fmt.Errorf("close pull request #%d: %w", number, err)
	}
	return nil
}

// Comments returns the bodies of the comments of a pull request.
func (r *Repo) Comments(ctx context.Context, number int) ([]string, error) {
	var bodies []string
	opts := &gh.IssueListCommentsOptions{ListOptions: gh.ListOptions{PerPage: 100}}
	for {
		comments, resp, err := r.gh.Issues.ListComments(ctx, r.owner, r.name, number, opts)
		if err != nil {
			return nil, fmt.Errorf("list comments of #%d: %w", number, err)
		}
		for _, c := range comments {
			bodies = append(bodies, c.GetBody())
		}
		if resp.NextPage == 0 {
			return bodies, nil
		}
		opts.Page = resp.NextPage
	}
}

// Comment adds a comment to a pull request.
func (r *Repo) Comment(ctx context.Context, number int, body string) error {
	_, _, err := r.gh.Issues.CreateComment(ctx, r.owner, r.name, number, gh.IssueCommentRequest{Body: body})
	if err != nil {
		return fmt.Errorf("comment on #%d: %w", number, err)
	}
	return nil
}

func convertPullRequest(pr *gh.PullRequest) *PullRequest {
	return &PullRequest{
		Author: pr.GetUser().GetLogin(),
		Number: pr.GetNumber(),
		Title:  pr.GetTitle(),
		Body:   pr.GetBody(),
		URL:    pr.GetHTMLURL(),
	}
}

func hasStatus(err error, status int) bool {
	var ghErr *gh.ErrorResponse
	return errors.As(err, &ghErr) && ghErr.Response != nil && ghErr.Response.StatusCode == status
}

func is404(err error) bool { return hasStatus(err, http.StatusNotFound) }

// GitHub answers 422 when deleting a ref that does not exist.
func isUnprocessable(err error) bool { return hasStatus(err, http.StatusUnprocessableEntity) }
