package cli

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/bombfork/updater/internal/packager"
	"github.com/bombfork/updater/internal/rolling"
)

func outcomeOf(dir string, changes int, action rolling.Action, number int) rolling.InstanceOutcome {
	o := rolling.InstanceOutcome{
		Instance: packager.Instance{Packager: "go", Dir: dir},
		Changes:  make([]packager.Change, changes),
		Message:  "deps(go): bump go deps\n\n- a 1.0.0 -> 1.1.0\n",
		Outcome:  rolling.Outcome{Action: action, Number: number},
	}
	if number != 0 {
		o.URL = "https://example.com/pull"
	}
	return o
}

func TestSummary(t *testing.T) {
	outcomes := []rolling.InstanceOutcome{
		outcomeOf(".", 2, rolling.Created, 12),
		outcomeOf("tools", 1, rolling.Updated, 13),
		outcomeOf("gen", 1, rolling.Unchanged, 14),
		outcomeOf("old", 0, rolling.Closed, 15),
		outcomeOf("fixed", 3, rolling.LeftAlone, 16),
		outcomeOf("current", 0, rolling.None, 0),
	}

	want := "### updater\n\n" +
		"| Instance | Changes | Pull request |\n" +
		"|---|---|---|\n" +
		"| `go` | 2 | [#12](https://example.com/pull) opened |\n" +
		"| `go/tools` | 1 | [#13](https://example.com/pull) updated |\n" +
		"| `go/gen` | 1 | [#14](https://example.com/pull) already up to date |\n" +
		"| `go/old` | up to date | [#15](https://example.com/pull) closed |\n" +
		"| `go/fixed` | 3 | [#16](https://example.com/pull) left alone: its branch has commits from someone else |\n" +
		"| `go/current` | up to date | none |\n"
	if got := summary(outcomes, false, nil); got != want {
		t.Errorf("summary() =\n%s\nwant\n%s", got, want)
	}
}

func TestSummaryDryRun(t *testing.T) {
	outcomes := []rolling.InstanceOutcome{
		outcomeOf(".", 1, rolling.Created, 0),
		outcomeOf("current", 0, rolling.None, 0),
	}

	want := "### updater\n\n" +
		"Dry run: nothing was written to GitHub.\n\n" +
		"| Instance | Changes | Pull request |\n" +
		"|---|---|---|\n" +
		"| `go` | 1 | pull request would be opened |\n" +
		"| `go/current` | up to date | none |\n" +
		"\n<details>\n<summary>Commit message for <code>go</code></summary>\n\n" +
		"```\ndeps(go): bump go deps\n\n- a 1.0.0 -> 1.1.0\n```\n\n</details>\n"
	if got := summary(outcomes, true, nil); got != want {
		t.Errorf("summary() =\n%s\nwant\n%s", got, want)
	}
}

func TestSummaryWithoutInstanceAndWithFailure(t *testing.T) {
	if got, want := summary(nil, false, nil), "### updater\n\nNo packager instance found.\n"; got != want {
		t.Errorf("summary() = %q, want %q", got, want)
	}

	got := summary([]rolling.InstanceOutcome{outcomeOf(".", 0, rolling.None, 0)}, false, errors.New("boom"))
	want := "### updater\n\n" +
		"| Instance | Changes | Pull request |\n" +
		"|---|---|---|\n" +
		"| `go` | up to date | none |\n" +
		"\n**Failed:** boom\n"
	if got != want {
		t.Errorf("summary() =\n%s\nwant\n%s", got, want)
	}
}

func TestRunCommandWritesJobSummary(t *testing.T) {
	withRunEnv(t, true, packager.Instance{Packager: "stub", Dir: "."})
	path := filepath.Join(t.TempDir(), "summary.md")
	if err := os.WriteFile(path, []byte("from an earlier step\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := runWith(t, map[string]string{"GITHUB_STEP_SUMMARY": path}, "run"); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	want := "from an earlier step\n" +
		"### updater\n\n" +
		"| Instance | Changes | Pull request |\n" +
		"|---|---|---|\n" +
		"| `stub` | 1 | [#3](https://example.com/3) opened |\n"
	if string(got) != want {
		t.Errorf("job summary =\n%s\nwant\n%s", got, want)
	}
}
