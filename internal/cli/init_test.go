package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bombfork/updater/internal/packager"
)

// runIn runs a command on the repository at root.
func runIn(t *testing.T, root string, args ...string) string {
	t.Helper()
	t.Setenv("GITHUB_STEP_SUMMARY", "")
	t.Setenv("GITHUB_OUTPUT", "")
	cmd := NewRootCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(append(args, "--repo-root", root))
	if err := cmd.Execute(); err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out.String())
	}
	return out.String()
}

func readConfig(t *testing.T, root string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(root, ".github", "updater.yaml")) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func TestInitCommand(t *testing.T) {
	withPackagers(t, &stubPackager{
		instances: []packager.Instance{
			{Packager: "stub", Dir: "."},
			{Packager: "stub", Dir: "tools"},
		},
		updated: map[string]bool{},
	})
	root := t.TempDir()

	if got, want := runIn(t, root, "init"), "created .github/updater.yaml\n  stub\n  stub/tools\n"; got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
	if got := readConfig(t, root); !strings.HasSuffix(got, "instances:\n  stub: {}\n  stub/tools: {}\n") {
		t.Errorf("configuration =\n%s", got)
	}

	if got, want := runIn(t, root, "init"), ".github/updater.yaml already lists every instance found\n"; got != want {
		t.Errorf("second run: output = %q, want %q", got, want)
	}
}

func TestInitCommandAddsToExistingFile(t *testing.T) {
	withPackagers(t, &stubPackager{
		instances: []packager.Instance{
			{Packager: "stub", Dir: "."},
			{Packager: "stub", Dir: "tools"},
		},
		updated: map[string]bool{},
	})
	root := t.TempDir()
	path := filepath.Join(root, ".github", "updater.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("# Ours.\ninstances:\n  stub:\n    disabled: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if got, want := runIn(t, root, "init"), "updated .github/updater.yaml\n  stub/tools\n"; got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
	want := "# Ours.\ninstances:\n  stub:\n    disabled: true\n  stub/tools: {}\n"
	if got := readConfig(t, root); got != want {
		t.Errorf("configuration =\n%s\nwant\n%s", got, want)
	}
}

func TestRunCommandProposesUnknownInstances(t *testing.T) {
	host := withRunEnv(t, true,
		packager.Instance{Packager: "stub", Dir: "current"},
		packager.Instance{Packager: "stub", Dir: "new"},
	)
	root := t.TempDir()
	path := filepath.Join(root, ".github", "updater.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("instances:\n  stub/current: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	want := `==> stub/new: not in .github/updater.yaml, left alone
==> stub/current: up to date
==> updater: 1 changed, pull request #3 opened
    https://example.com/3
`
	if got := runIn(t, root, "run"); got != want {
		t.Errorf("run =\n%s\nwant\n%s", got, want)
	}
	if len(host.opened) != 1 || host.opened[0] != "updater/configuration" {
		t.Errorf("opened = %q, want [updater/configuration]", host.opened)
	}
}

func TestCommandsHonourTheConfiguration(t *testing.T) {
	withPackagers(t, &stubPackager{
		instances: []packager.Instance{
			{Packager: "stub", Dir: "."},
			{Packager: "stub", Dir: "off"},
			{Packager: "stub", Dir: "new"},
		},
		updated: map[string]bool{},
	})
	root := t.TempDir()
	path := filepath.Join(root, ".github", "updater.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	content := "instances:\n  stub: {}\n  stub/off:\n    disabled: true\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	wantDetect := "stub\t.\tmanaged\nstub/off\toff\tdisabled\nstub/new\tnew\tnot in the configuration\n"
	if got := runIn(t, root, "detect"); got != wantDetect {
		t.Errorf("detect =\n%s\nwant\n%s", got, wantDetect)
	}

	wantUpdate := `==> stub/off: disabled in .github/updater.yaml
==> stub/new: not in .github/updater.yaml, left alone
==> stub: 1 changed

deps(stub): bump stub deps

- a 1.0.0 -> 1.1.0

`
	if got := runIn(t, root, "update"); got != wantUpdate {
		t.Errorf("update =\n%s\nwant\n%s", got, wantUpdate)
	}
}
