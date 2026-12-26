package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/bombfork/updater/internal/rolling"
)

// summary is the Markdown report of a run, one table row per instance.
func summary(outcomes []rolling.InstanceOutcome, dryRun bool, runErr error) string {
	var b strings.Builder
	b.WriteString("### updater\n\n")
	if dryRun {
		b.WriteString("Dry run: nothing was written to GitHub.\n\n")
	}

	if len(outcomes) == 0 && runErr == nil {
		b.WriteString("No packager instance found.\n")
	}
	if len(outcomes) > 0 {
		b.WriteString("| Instance | Changes | Pull request |\n|---|---|---|\n")
		for _, o := range outcomes {
			changes := "up to date"
			if n := len(o.Changes); n > 0 {
				changes = fmt.Sprintf("%d", n)
			}
			if o.Major != nil {
				changes = fmt.Sprintf("major: %s %s to %s", o.Major.Dependency, o.Major.From, o.Major.To)
			}
			pr := summaryPullRequest(o, dryRun)
			if o.Warning != "" {
				pr += "<br>**Warning:** " + strings.ReplaceAll(o.Warning, "\n", " ")
			}
			fmt.Fprintf(&b, "| `%s` | %s | %s |\n", o.Instance.Scope(), changes, pr)
		}
	}

	// The messages are what a dry run is read for.
	if dryRun {
		for _, o := range outcomes {
			if o.Action != rolling.Created && o.Action != rolling.Updated {
				continue
			}
			fmt.Fprintf(&b, "\n<details>\n<summary>Commit message for <code>%s</code></summary>\n\n```\n%s```\n\n</details>\n",
				o.Instance.Scope(), o.Message)
		}
	}

	if runErr != nil {
		fmt.Fprintf(&b, "\n**Failed:** %s\n", runErr)
	}
	return b.String()
}

// summaryPullRequest is the pull request cell of an instance.
func summaryPullRequest(o rolling.InstanceOutcome, dryRun bool) string {
	ref := "pull request"
	switch {
	case o.Number != 0 && o.URL != "":
		ref = fmt.Sprintf("[#%d](%s)", o.Number, o.URL)
	case o.Number != 0:
		ref = fmt.Sprintf("#%d", o.Number)
	}
	did := func(done, would string) string {
		if dryRun {
			return would
		}
		return done
	}

	switch o.Action {
	case rolling.Created:
		return ref + " " + did("opened", "would be opened")
	case rolling.Updated:
		return ref + " " + did("updated", "would be updated")
	case rolling.Unchanged:
		return ref + " already up to date"
	case rolling.Closed:
		return ref + " " + did("closed", "would be closed")
	case rolling.LeftAlone:
		return ref + " left alone: its branch has commits from someone else"
	case rolling.Failed:
		return "could not be applied: " + strings.ReplaceAll(o.Failure, "\n", " ")
	default:
		return "none"
	}
}

// appendTo adds text at the end of the file at path.
func appendTo(path, text string) error {
	// The path is the one GitHub Actions gives in GITHUB_STEP_SUMMARY.
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec
	if err != nil {
		return err
	}
	if _, err := f.WriteString(text); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
