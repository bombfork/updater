package cli

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/bombfork/updater/internal/packager"
)

// stubPackager updates dependency "a" of every instance from 1.0.0 to 1.1.0.
type stubPackager struct {
	instances []packager.Instance
	updated   map[string]bool
	updateErr error
}

func (s *stubPackager) Name() string { return "stub" }

func (s *stubPackager) Detect(string) ([]packager.Instance, error) { return s.instances, nil }

func (s *stubPackager) Snapshot(_ context.Context, _ string, i packager.Instance) (packager.Snapshot, error) {
	version := "1.0.0"
	if s.updated[i.Dir] {
		version = "1.1.0"
	}
	return packager.Snapshot{{Name: "a", Version: version}}, nil
}

func (s *stubPackager) UpdateCompatible(_ context.Context, _ string, i packager.Instance, _ []string) error {
	if s.updateErr != nil {
		return s.updateErr
	}
	// The instance in "current" has nothing to update.
	if i.Dir != "current" {
		s.updated[i.Dir] = true
	}
	return nil
}

func (s *stubPackager) PostUpdate(context.Context, string, packager.Instance) error { return nil }

func withPackagers(t *testing.T, list ...packager.Packager) {
	t.Helper()
	previous := packagers
	packagers = func() []packager.Packager { return list }
	t.Cleanup(func() { packagers = previous })
}

func run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	return runWith(t, nil, args...)
}

// runWith runs a command with the given environment variables set.
func runWith(t *testing.T, env map[string]string, args ...string) (string, error) {
	t.Helper()
	// In GitHub Actions the tests must not write to the summary or the
	// outputs of the job that runs them.
	t.Setenv("GITHUB_STEP_SUMMARY", "")
	t.Setenv("GITHUB_OUTPUT", "")
	for name, value := range env {
		t.Setenv(name, value)
	}
	root := NewRootCommand()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(append(args, "--repo-root", t.TempDir()))
	err := root.Execute()
	return out.String(), err
}

func TestDetectCommand(t *testing.T) {
	withPackagers(t, &stubPackager{instances: []packager.Instance{
		{Packager: "stub", Dir: "."},
		{Packager: "stub", Dir: "tools"},
	}})

	got, err := run(t, "detect")
	if err != nil {
		t.Fatal(err)
	}
	if want := "stub\t.\tmanaged\nstub/tools\ttools\tmanaged\n"; got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
}

func TestDetectCommandNothingFound(t *testing.T) {
	withPackagers(t, &stubPackager{})

	got, err := run(t, "detect")
	if err != nil {
		t.Fatal(err)
	}
	if want := "no packager instance found\n"; got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
}

func TestUpdateCommand(t *testing.T) {
	withPackagers(t, &stubPackager{
		instances: []packager.Instance{
			{Packager: "stub", Dir: "."},
			{Packager: "stub", Dir: "current"},
		},
		updated: map[string]bool{},
	})

	got, err := run(t, "update")
	if err != nil {
		t.Fatal(err)
	}
	want := `==> stub: 1 changed

deps(stub): bump stub deps

- a 1.0.0 -> 1.1.0

==> stub/current: up to date
`
	if got != want {
		t.Errorf("output =\n%s\nwant\n%s", got, want)
	}
}

func TestUpdateCommandNothingFound(t *testing.T) {
	withPackagers(t, &stubPackager{})

	got, err := run(t, "update")
	if err != nil {
		t.Fatal(err)
	}
	if want := "no packager instance found\n"; got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
}

func TestUpdateCommandFailure(t *testing.T) {
	boom := errors.New("boom")
	withPackagers(t, &stubPackager{
		instances: []packager.Instance{{Packager: "stub", Dir: "."}},
		updateErr: boom,
	})

	if _, err := run(t, "update"); !errors.Is(err, boom) {
		t.Errorf("err = %v, want %v", err, boom)
	}
}
