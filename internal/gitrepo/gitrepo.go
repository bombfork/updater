// Package gitrepo reads and resets the local clone updater runs in. Updates
// are applied to its working tree; the commits themselves are created through
// the GitHub API, not here.
package gitrepo

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/bombfork/updater/internal/github"
	"github.com/bombfork/updater/internal/packager"
)

// Repo is a local clone.
type Repo struct {
	Root   string
	Runner packager.Runner
}

// New returns the clone at root, driven by the git command found in PATH.
func New(root string) *Repo {
	return &Repo{Root: root, Runner: packager.ExecRunner{}}
}

func (r *Repo) git(ctx context.Context, args ...string) (string, error) {
	out, err := r.Runner.Run(ctx, r.Root, "git", args...)
	return string(out), err
}

// Head returns the SHA of the checked out commit.
func (r *Repo) Head(ctx context.Context) (string, error) {
	out, err := r.git(ctx, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// status lists the paths that differ from HEAD, untracked files included.
func (r *Repo) status(ctx context.Context) ([]string, error) {
	// -z: paths are not quoted and entries end with NUL. Without rename
	// detection every entry is a single "XY path".
	out, err := r.git(ctx, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--no-renames")
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, entry := range strings.Split(out, "\x00") {
		if len(entry) > 3 {
			paths = append(paths, entry[3:])
		}
	}
	return paths, nil
}

// Clean reports whether the working tree has no change and no untracked
// file.
func (r *Repo) Clean(ctx context.Context) (bool, error) {
	paths, err := r.status(ctx)
	if err != nil {
		return false, err
	}
	return len(paths) == 0, nil
}

// Changes returns what the working tree changes compared to HEAD, with the
// content of the files as they are on disk.
func (r *Repo) Changes(ctx context.Context) ([]github.FileChange, error) {
	paths, err := r.status(ctx)
	if err != nil {
		return nil, err
	}
	changes := make([]github.FileChange, 0, len(paths))
	for _, path := range paths {
		full := filepath.Join(r.Root, filepath.FromSlash(path))
		info, err := os.Lstat(full)
		if errors.Is(err, fs.ErrNotExist) {
			changes = append(changes, github.FileChange{Path: path, Delete: true})
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s: only regular files can be committed, found %s", path, info.Mode().Type())
		}
		// The path comes from git status, inside the repository.
		content, err := os.ReadFile(full) //nolint:gosec
		if err != nil {
			return nil, err
		}
		changes = append(changes, github.FileChange{
			Path:       path,
			Content:    content,
			Executable: info.Mode().Perm()&0o111 != 0,
		})
	}
	return changes, nil
}

// Restore puts the working tree back to HEAD: changes are dropped and
// untracked files removed. Ignored files are kept.
func (r *Repo) Restore(ctx context.Context) error {
	if _, err := r.git(ctx, "reset", "--hard", "--quiet", "HEAD"); err != nil {
		return err
	}
	_, err := r.git(ctx, "clean", "-fd", "--quiet")
	return err
}

// Slug returns the owner and name of the GitHub repository: from
// GITHUB_REPOSITORY when set, as in GitHub Actions, otherwise from the URL of
// the origin remote.
func (r *Repo) Slug(ctx context.Context) (owner, name string, err error) {
	if v := os.Getenv("GITHUB_REPOSITORY"); v != "" {
		return splitSlug(v)
	}
	out, err := r.git(ctx, "remote", "get-url", "origin")
	if err != nil {
		return "", "", err
	}
	return parseRemoteURL(strings.TrimSpace(out))
}

// parseRemoteURL handles https://host/owner/name(.git),
// ssh://git@host/owner/name(.git) and git@host:owner/name(.git).
func parseRemoteURL(raw string) (string, string, error) {
	s := strings.TrimSuffix(raw, ".git")
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return "", "", fmt.Errorf("parse remote url %q: %w", raw, err)
		}
		return splitSlug(strings.TrimPrefix(u.Path, "/"))
	}
	if _, path, found := strings.Cut(s, ":"); found && strings.Contains(s, "@") {
		return splitSlug(path)
	}
	return "", "", fmt.Errorf("unrecognized remote url %q", raw)
}

func splitSlug(slug string) (string, string, error) {
	owner, name, found := strings.Cut(slug, "/")
	if !found || owner == "" || name == "" || strings.Contains(name, "/") {
		return "", "", fmt.Errorf("expected owner/name, got %q", slug)
	}
	return owner, name, nil
}
