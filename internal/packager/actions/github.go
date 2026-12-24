package actions

import (
	"context"
	"fmt"
	"strings"
	"time"

	gh "github.com/google/go-github/v94/github"
)

// maxTagPages bounds how far back the tags of a repository are read. Tags
// come newest first, 100 per page.
const maxTagPages = 10

// New returns a packager that reads tags from GitHub. The token is optional:
// tags of public repositories can be read without one, within a much lower
// rate limit.
func New(token string) *Packager {
	var options []gh.ClientOptionsFunc
	if token != "" {
		options = append(options, gh.WithAuthToken(token))
	}
	// Created on first use: a packager that is never asked for tags must not
	// fail for a client it does not need.
	var client *gh.Client
	connect := func(repo string) (*gh.Client, string, string, error) {
		owner, name, found := strings.Cut(repo, "/")
		if !found {
			return nil, "", "", fmt.Errorf("expected owner/name, got %q", repo)
		}
		if client == nil {
			created, err := gh.NewClient(options...)
			if err != nil {
				return nil, "", "", fmt.Errorf("create the GitHub client: %w", err)
			}
			client = created
		}
		return client, owner, name, nil
	}

	return &Packager{
		Tags: func(ctx context.Context, repo string) ([]Tag, error) {
			client, owner, name, err := connect(repo)
			if err != nil {
				return nil, err
			}
			var tags []Tag
			opts := &gh.ListOptions{PerPage: 100}
			for page := 0; page < maxTagPages; page++ {
				list, resp, err := client.Repositories.ListTags(ctx, owner, name, opts)
				if err != nil {
					return nil, err
				}
				for _, t := range list {
					tags = append(tags, Tag{Name: t.GetName(), SHA: t.GetCommit().GetSHA()})
				}
				if resp.NextPage == 0 {
					break
				}
				opts.Page = resp.NextPage
			}
			return tags, nil
		},
		// One page: the newest releases are the ones whose age matters, and
		// a tag whose release is further back falls back on its commit.
		Releases: func(ctx context.Context, repo string) (map[string]time.Time, error) {
			client, owner, name, err := connect(repo)
			if err != nil {
				return nil, err
			}
			list, _, err := client.Repositories.ListReleases(ctx, owner, name, &gh.ListOptions{PerPage: 100})
			if err != nil {
				return nil, err
			}
			published := map[string]time.Time{}
			for _, release := range list {
				// A draft is not published and has no date.
				if release.PublishedAt != nil {
					published[release.GetTagName()] = release.GetPublishedAt().Time
				}
			}
			return published, nil
		},
		CommitDate: func(ctx context.Context, repo, sha string) (time.Time, error) {
			client, owner, name, err := connect(repo)
			if err != nil {
				return time.Time{}, err
			}
			commit, _, err := client.Git.GetCommit(ctx, owner, name, sha)
			if err != nil {
				return time.Time{}, err
			}
			return commit.GetCommitter().GetDate().Time, nil
		},
	}
}
