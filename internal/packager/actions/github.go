package actions

import (
	"context"
	"fmt"
	"strings"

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
	return &Packager{Tags: func(ctx context.Context, repo string) ([]Tag, error) {
		if client == nil {
			created, err := gh.NewClient(options...)
			if err != nil {
				return nil, fmt.Errorf("create the GitHub client: %w", err)
			}
			client = created
		}
		owner, name, found := strings.Cut(repo, "/")
		if !found {
			return nil, fmt.Errorf("expected owner/name, got %q", repo)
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
	}}
}
