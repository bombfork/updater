package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/bombfork/updater/internal/packager"
	"github.com/bombfork/updater/internal/rolling"
)

func TestStepOutputs(t *testing.T) {
	at := func(o rolling.InstanceOutcome, url string) rolling.InstanceOutcome {
		o.URL = url
		return o
	}
	outcomes := []rolling.InstanceOutcome{
		at(outcomeOf(".", 2, rolling.Created, 12), "https://example.com/12"),
		at(outcomeOf("tools", 1, rolling.Unchanged, 13), "https://example.com/13"),
		at(outcomeOf("old", 0, rolling.Closed, 15), "https://example.com/15"),
		outcomeOf("current", 0, rolling.None, 0),
	}

	got, err := stepOutputs(outcomes)
	if err != nil {
		t.Fatal(err)
	}
	want := "opened<<__UPDATER_OUTPUT_END__\n" +
		"https://example.com/12\n" +
		"__UPDATER_OUTPUT_END__\n" +
		"pull-requests<<__UPDATER_OUTPUT_END__\n" +
		"https://example.com/12\n" +
		"https://example.com/13\n" +
		"__UPDATER_OUTPUT_END__\n" +
		"results<<__UPDATER_OUTPUT_END__\n" +
		`[{"scope":"go","action":"created","changes":2,"number":12,"url":"https://example.com/12"},` +
		`{"scope":"go/tools","action":"unchanged","changes":1,"number":13,"url":"https://example.com/13"},` +
		`{"scope":"go/old","action":"closed","changes":0,"number":15,"url":"https://example.com/15"},` +
		`{"scope":"go/current","action":"none","changes":0}]` + "\n" +
		"__UPDATER_OUTPUT_END__\n"
	if got != want {
		t.Errorf("stepOutputs() =\n%s\nwant\n%s", got, want)
	}
}

func TestStepOutputsNothingOpened(t *testing.T) {
	got, err := stepOutputs(nil)
	if err != nil {
		t.Fatal(err)
	}
	want := "opened<<__UPDATER_OUTPUT_END__\n__UPDATER_OUTPUT_END__\n" +
		"pull-requests<<__UPDATER_OUTPUT_END__\n__UPDATER_OUTPUT_END__\n" +
		"results<<__UPDATER_OUTPUT_END__\n[]\n__UPDATER_OUTPUT_END__\n"
	if got != want {
		t.Errorf("stepOutputs() =\n%s\nwant\n%s", got, want)
	}
}

func TestRunCommandWritesStepOutputs(t *testing.T) {
	withRunEnv(t, true, packager.Instance{Packager: "stub", Dir: "."})
	path := filepath.Join(t.TempDir(), "output")

	if _, err := runWith(t, map[string]string{"GITHUB_OUTPUT": path}, "run"); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	want := "opened<<__UPDATER_OUTPUT_END__\nhttps://example.com/3\n__UPDATER_OUTPUT_END__\n" +
		"pull-requests<<__UPDATER_OUTPUT_END__\nhttps://example.com/3\n__UPDATER_OUTPUT_END__\n" +
		"results<<__UPDATER_OUTPUT_END__\n" +
		`[{"scope":"stub","action":"created","changes":1,"number":3,"url":"https://example.com/3"}]` + "\n" +
		"__UPDATER_OUTPUT_END__\n"
	if string(got) != want {
		t.Errorf("step outputs =\n%s\nwant\n%s", got, want)
	}
}
