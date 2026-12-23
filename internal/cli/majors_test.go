package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/bombfork/updater/internal/packager"
	"github.com/bombfork/updater/internal/rolling"
)

// stubMajorPackager is a stubPackager with one major to offer.
type stubMajorPackager struct {
	*stubPackager
	majors []packager.Major
	broken bool
}

func (s *stubMajorPackager) Majors(context.Context, string, packager.Instance) ([]packager.Major, error) {
	return s.majors, nil
}

func (s *stubMajorPackager) UpdateMajor(_ context.Context, _ string, i packager.Instance, _ packager.Major) error {
	if s.broken {
		return errors.New("the new major dropped a package")
	}
	s.updated[i.Dir] = true
	return nil
}

var stubMajor = packager.Major{Dependency: "example.com/client", From: "v86", To: "v93"}

func newStubMajorPackager(updated map[string]bool, majors ...packager.Major) *stubMajorPackager {
	return &stubMajorPackager{
		stubPackager: &stubPackager{
			instances: []packager.Instance{{Packager: "stub", Dir: "current"}},
			updated:   updated,
		},
		majors: majors,
	}
}

func TestMajorsCommand(t *testing.T) {
	withPackagers(t, newStubMajorPackager(map[string]bool{}, stubMajor))
	if got, want := runIn(t, t.TempDir(), "majors"), "stub/current\texample.com/client\tv86 -> v93\n"; got != want {
		t.Errorf("output = %q, want %q", got, want)
	}

	withPackagers(t, newStubMajorPackager(map[string]bool{}))
	if got, want := runIn(t, t.TempDir(), "majors"), "no major update available\n"; got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
}

func TestUpdateCommandMajor(t *testing.T) {
	withPackagers(t, newStubMajorPackager(map[string]bool{}, stubMajor))

	got := runIn(t, t.TempDir(), "update", "--major", "example.com/client")
	want := `==> stub/current: major example.com/client v86 -> v93

deps(stub/current): bump example.com/client to v93

- a 1.0.0 -> 1.1.0

`
	if got != want {
		t.Errorf("output =\n%s\nwant\n%s", got, want)
	}

	cmd := NewRootCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"update", "--major", "example.com/absent", "--repo-root", t.TempDir()})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "no major update available for example.com/absent") {
		t.Errorf("err = %v, want an unknown dependency error", err)
	}
}

// withMajorRunEnv is withRunEnv for a packager that has a major to offer.
func withMajorRunEnv(t *testing.T, broken bool) *stubHost {
	t.Helper()
	host := withRunEnv(t, true)
	// withRunEnv installed a plain stub; share its state with a major one.
	plain, ok := packagers()[0].(*stubPackager)
	if !ok {
		t.Fatal("withRunEnv no longer installs a stubPackager")
	}
	major := newStubMajorPackager(plain.updated, stubMajor)
	major.broken = broken
	withPackagers(t, major)
	return host
}

func TestRunCommandOpensMajorPullRequests(t *testing.T) {
	host := withMajorRunEnv(t, false)

	got, err := run(t, "run")
	if err != nil {
		t.Fatal(err)
	}
	want := `==> stub/current: up to date
==> stub/current: major example.com/client v86 -> v93, pull request #3 opened
    https://example.com/3
`
	if got != want {
		t.Errorf("output =\n%s\nwant\n%s", got, want)
	}
	if len(host.opened) != 1 || host.opened[0] != "updater/stub/current/major/example.com-client" {
		t.Errorf("opened = %q, want the major branch", host.opened)
	}
}

func TestRunCommandFailsOnAMajorItCannotApply(t *testing.T) {
	host := withMajorRunEnv(t, true)

	got, err := run(t, "run")
	if err == nil || !strings.Contains(err.Error(), "1 major update(s) could not be applied") ||
		!strings.Contains(err.Error(), "example.com/client in stub/current") {
		t.Errorf("err = %v, want the run to fail and name the major", err)
	}
	// What was done is still reported.
	wantLine := "==> stub/current: major example.com/client v86 -> v93 could not be applied: the new major dropped a package\n"
	if !strings.Contains(got, "==> stub/current: up to date\n") || !strings.Contains(got, wantLine) {
		t.Errorf("output =\n%s\nwant the compatible outcome and %q", got, wantLine)
	}
	if len(host.opened) != 0 {
		t.Errorf("opened = %q, want no pull request", host.opened)
	}
}

func TestDescribeMajors(t *testing.T) {
	instance := packager.Instance{Packager: "go", Dir: "."}
	major := &packager.Major{Dependency: "example.com/client", From: "v86", To: "v93"}
	tests := []struct {
		outcome rolling.InstanceOutcome
		dryRun  bool
		want    string
	}{
		{
			rolling.InstanceOutcome{Instance: instance, Major: major, Outcome: rolling.Outcome{Action: rolling.Updated, Number: 9}},
			false,
			"==> go: major example.com/client v86 -> v93, pull request #9 updated",
		},
		{
			rolling.InstanceOutcome{Instance: instance, Major: major, Outcome: rolling.Outcome{Action: rolling.Created}},
			true,
			"==> go: major example.com/client v86 -> v93, pull request would be opened",
		},
		{
			rolling.InstanceOutcome{Instance: instance, Major: major, Outcome: rolling.Outcome{Action: rolling.LeftAlone, Number: 9}},
			false,
			"==> go: major example.com/client v86 -> v93, pull request #9 left alone, its branch has commits from someone else",
		},
		{
			rolling.InstanceOutcome{Instance: instance, Major: major, Failure: "boom", Outcome: rolling.Outcome{Action: rolling.Failed}},
			false,
			"==> go: major example.com/client v86 -> v93 could not be applied: boom",
		},
		{
			rolling.InstanceOutcome{Instance: instance, Outcome: rolling.Outcome{
				Action: rolling.Closed, Number: 9, Branch: "updater/go/major/example.com-gone",
			}},
			false,
			"==> go: updater/go/major/example.com-gone is no longer proposed, pull request #9 closed",
		},
	}
	for _, tt := range tests {
		if got := describe(tt.outcome, tt.dryRun); got != tt.want {
			t.Errorf("describe(%s) =\n%s\nwant\n%s", tt.outcome.Action, got, tt.want)
		}
	}
}

func TestSummaryAndOutputsWithMajors(t *testing.T) {
	instance := packager.Instance{Packager: "go", Dir: "."}
	major := &packager.Major{Dependency: "example.com/client", From: "v86", To: "v93"}
	outcomes := []rolling.InstanceOutcome{
		{Instance: instance, Major: major, Changes: make([]packager.Change, 3),
			Outcome: rolling.Outcome{Action: rolling.Created, Number: 9, URL: "https://example.com/9"}},
		{Instance: instance, Major: &packager.Major{Dependency: "gopkg.in/yaml", From: "v2", To: "v3"},
			Failure: "it broke\nbadly", Outcome: rolling.Outcome{Action: rolling.Failed}},
	}

	got := summary(outcomes, false, errors.New("1 major update(s) could not be applied"))
	for _, want := range []string{
		"| `go` | major: example.com/client v86 to v93 | [#9](https://example.com/9) opened |\n",
		"| `go` | major: gopkg.in/yaml v2 to v3 | could not be applied: it broke badly |\n",
		"**Failed:** 1 major update(s) could not be applied\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("summary misses %q:\n%s", want, got)
		}
	}

	outputs, err := stepOutputs(outcomes)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"action":"created","changes":3,"major":"example.com/client@v93","number":9`,
		`"action":"failed","changes":0,"major":"gopkg.in/yaml@v3"`,
		"opened<<__UPDATER_OUTPUT_END__\nhttps://example.com/9\n",
	} {
		if !strings.Contains(outputs, want) {
			t.Errorf("outputs miss %q:\n%s", want, outputs)
		}
	}
}
