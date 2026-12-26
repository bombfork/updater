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
		"actions/checkout":  {{Name: "v6", SHA: "c6"}, {Name: "v6.0.1", SHA: "c6"}, {Name: "v5", SHA: "c5"}},
		"actions/setup-go":  {{Name: "v6", SHA: "g6"}},
		"jdx/mise-action":   {{Name: "v5", SHA: "m5"}, {Name: "v5.6.2", SHA: "m5"}},
		"bombfork/updater":  {{Name: "v9.9.9", SHA: "u999"}, {Name: "v" + Version, SHA: "ucur"}},
		"bombfork/notifier": {{Name: "v0.1.0", SHA: "n010"}, {Name: "v0.2.0", SHA: "n020"}, {Name: "v0", SHA: "n020"}},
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
		"--assignees-var", "DEPS_ASSIGNEES",
		"--cron", "0 3 * * 1")

	wantOut := "wrote .github/workflows/updater.yml, running updater v" + Version + "\n" +
		"it expects the GitHub App credentials in:\n" +
		"  variable MAINTENANCE_APP_ID\n  variable MAINTENANCE_APP_INST_ID\n  secret   MAINTENANCE_APP_PEM\n" +
		"it assigns the pull requests it opens to the logins in, when set:\n" +
		"  variable DEPS_ASSIGNEES\n"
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
		"          assignees: ${{ vars.DEPS_ASSIGNEES }}\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("workflow misses %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "setup-go") {
		t.Errorf("workflow sets up Go next to mise:\n%s", got)
	}
}

func TestGenerateCommandWithDiscord(t *testing.T) {
	withActionTags(t)
	withPackagers(t, &stubPackager{})
	root := t.TempDir()

	out := runIn(t, root, "generate", "--discord-webhook-secret", "DISCORD_TECH_WEBHOOK")

	wantOut := "it announces on Discord with notifier v0.2.0, and expects the webhook URL in:\n" +
		"  secret   DISCORD_TECH_WEBHOOK\n"
	if !strings.HasSuffix(out, wantOut) {
		t.Errorf("output =\n%s\nwant it to end with\n%s", out, wantOut)
	}

	got := readWorkflow(t, root)
	// The latest full release: the workflow gives its tag as the version.
	if n := strings.Count(got, "        uses: bombfork/notifier@n020 # v0.2.0\n        with:\n          version: v0.2.0\n"); n != 2 {
		t.Errorf("notifier v0.2.0 is used %d times, want 2:\n%s", n, got)
	}
	if n := strings.Count(got, "          discord-webhook-url: ${{ secrets.DISCORD_TECH_WEBHOOK }}\n"); n != 2 {
		t.Errorf("the secret is passed %d times, want 2:\n%s", n, got)
	}
}

func TestGenerateCommandWithoutDiscord(t *testing.T) {
	withActionTags(t)
	withPackagers(t, &stubPackager{})
	root := t.TempDir()

	out := runIn(t, root, "generate")

	if got := readWorkflow(t, root); strings.Contains(got, "notifier") {
		t.Errorf("workflow announces without --discord-webhook-secret:\n%s", got)
	}
	if strings.Contains(out, "Discord") {
		t.Errorf("output mentions Discord:\n%s", out)
	}
}

func TestGenerateCommandRefusesWhatIsNotASecretName(t *testing.T) {
	withActionTags(t)
	withPackagers(t, &stubPackager{})

	for _, value := range []string{
		"https://discord.com/api/webhooks/1/token",
		"${{ secrets.DISCORD }}",
		"DISCORD WEBHOOK",
		"1DISCORD",
	} {
		root := t.TempDir()
		cmd := NewRootCommand()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"generate", "--repo-root", root, "--discord-webhook-secret", value})
		if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "takes the name of a secret") {
			t.Errorf("%q: err = %v, want it to ask for the name of a secret", value, err)
		}
		if _, err := os.Stat(filepath.Join(root, ".github")); err == nil {
			t.Errorf("%q: a workflow was written", value)
		}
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
