package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bombfork/updater/internal/packager"
	"github.com/bombfork/updater/internal/packager/actions"
)

// withActionTags makes generate read tags from a fixed table.
func withActionTags(t *testing.T) {
	t.Helper()
	table := map[string][]actions.Tag{
		"actions/checkout": {{Name: "v6", SHA: "c6"}, {Name: "v6.0.1", SHA: "c6"}, {Name: "v5", SHA: "c5"}},
		"actions/setup-go": {{Name: "v6", SHA: "g6"}},
		"jdx/mise-action":  {{Name: "v5", SHA: "m5"}, {Name: "v5.6.2", SHA: "m5"}},
		"bombfork/updater": {{Name: "v9.9.9", SHA: "u999"}, {Name: "v" + Version, SHA: "ucur"}},
	}
	previous := actionTags
	actionTags = func(_ context.Context, repo string) ([]actions.Tag, error) {
		tags, ok := table[repo]
		if !ok {
			return nil, errors.New("no such repository")
		}
		return tags, nil
	}
	t.Cleanup(func() { actionTags = previous })
}

func readWorkflow(t *testing.T, root string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "updater.yml")) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func TestGenerateCommandWithMise(t *testing.T) {
	withActionTags(t)
	withPackagers(t, &stubPackager{instances: []packager.Instance{{Packager: "go", Dir: "."}}})
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "mise.toml"), []byte("[tools]\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	out := runIn(t, root, "generate",
		"--app-id-var", "MAINTENANCE_APP_ID",
		"--app-installation-id-var", "MAINTENANCE_APP_INST_ID",
		"--app-private-key-secret", "MAINTENANCE_APP_PEM",
		"--cron", "0 3 * * 1")

	wantOut := "wrote .github/workflows/updater.yml, running updater v" + Version + "\n" +
		"it expects the GitHub App credentials in:\n" +
		"  variable MAINTENANCE_APP_ID\n  variable MAINTENANCE_APP_INST_ID\n  secret   MAINTENANCE_APP_PEM\n"
	if out != wantOut {
		t.Errorf("output =\n%s\nwant\n%s", out, wantOut)
	}

	got := readWorkflow(t, root)
	for _, want := range []string{
		"    - cron: '0 3 * * 1'\n",
		"      - uses: actions/checkout@c6 # v6\n",
		// mise wins over Go: it installs Go too.
		"      - uses: jdx/mise-action@m5 # v5\n",
		"      - uses: bombfork/updater@ucur # v" + Version + "\n",
		"          version: v" + Version + "\n",
		"          app-id: ${{ vars.MAINTENANCE_APP_ID }}\n",
		"          app-private-key: ${{ secrets.MAINTENANCE_APP_PEM }}\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("workflow misses %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "setup-go") {
		t.Errorf("workflow sets up Go next to mise:\n%s", got)
	}
}

func TestGenerateCommandWithGoOnly(t *testing.T) {
	withActionTags(t)
	withPackagers(t, &stubPackager{instances: []packager.Instance{{Packager: "go", Dir: "tools"}}})
	root := t.TempDir()

	runIn(t, root, "generate")

	got := readWorkflow(t, root)
	want := "      - uses: actions/setup-go@g6 # v6\n        with:\n          go-version: stable\n"
	if !strings.Contains(got, want) {
		t.Errorf("workflow misses %q:\n%s", want, got)
	}
	if !strings.Contains(got, "app-id: ${{ vars.UPDATER_APP_ID }}") {
		t.Errorf("workflow misses the default variable names:\n%s", got)
	}
}

func TestGenerateCommandKeepsAnExistingWorkflow(t *testing.T) {
	withActionTags(t)
	withPackagers(t, &stubPackager{})
	root := t.TempDir()
	path := filepath.Join(root, ".github", "workflows", "updater.yml")
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := NewRootCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"generate", "--repo-root", root})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Errorf("err = %v, want it to point at --force", err)
	}
	if got := readWorkflow(t, root); got != "mine\n" {
		t.Errorf("existing workflow was replaced:\n%s", got)
	}

	runIn(t, root, "generate", "--force")
	got := readWorkflow(t, root)
	if !strings.HasPrefix(got, "name: updater\n") {
		t.Errorf("--force did not replace the workflow:\n%s", got)
	}
	// Nothing tells what to install in this repository.
	if !strings.Contains(got, "# Install here the packagers updater drives in this repository.\n") {
		t.Errorf("workflow misses the setup placeholder:\n%s", got)
	}
}
