package gitrepo

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/bombfork/updater/internal/github"
)

// newClone creates a repository with one commit holding kept.txt, gone.txt
// and an ignore rule for *.log.
func newClone(t *testing.T) *Repo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git command not available")
	}
	root := t.TempDir()
	write(t, root, "kept.txt", "one\n", 0o600)
	write(t, root, "gone.txt", "bye\n", 0o600)
	write(t, root, ".gitignore", "*.log\n", 0o600)
	run(t, root, "init", "--quiet", "--initial-branch=main")
	run(t, root, "add", "-A")
	// Signing and identity must not depend on the machine running the tests.
	run(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.com",
		"-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "initial")
	return New(root)
}

func run(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func write(t *testing.T, root, path, content string, mode os.FileMode) {
	t.Helper()
	full := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	// WriteFile does not change the mode of an existing file.
	if err := os.Chmod(full, mode); err != nil {
		t.Fatal(err)
	}
}

func TestChangesAndRestore(t *testing.T) {
	repo := newClone(t)
	ctx := context.Background()

	if clean, err := repo.Clean(ctx); err != nil || !clean {
		t.Fatalf("Clean() = %v, %v; want true on a fresh clone", clean, err)
	}

	write(t, repo.Root, "kept.txt", "two\n", 0o600)
	write(t, repo.Root, "new dir/tool.sh", "#!/bin/sh\n", 0o700)
	write(t, repo.Root, "debug.log", "ignored\n", 0o600)
	if err := os.Remove(filepath.Join(repo.Root, "gone.txt")); err != nil {
		t.Fatal(err)
	}

	if clean, err := repo.Clean(ctx); err != nil || clean {
		t.Fatalf("Clean() = %v, %v; want false after changes", clean, err)
	}

	got, err := repo.Changes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(got, func(i, j int) bool { return got[i].Path < got[j].Path })
	want := []github.FileChange{
		{Path: "gone.txt", Delete: true},
		{Path: "kept.txt", Content: []byte("two\n")},
		{Path: "new dir/tool.sh", Content: []byte("#!/bin/sh\n"), Executable: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Changes() = %+v, want %+v", got, want)
	}

	if err := repo.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if clean, err := repo.Clean(ctx); err != nil || !clean {
		t.Errorf("Clean() = %v, %v; want true after Restore", clean, err)
	}
	if _, err := os.Stat(filepath.Join(repo.Root, "gone.txt")); err != nil {
		t.Errorf("deleted file not restored: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo.Root, "new dir")); !os.IsNotExist(err) {
		t.Errorf("untracked directory still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo.Root, "debug.log")); err != nil {
		t.Errorf("ignored file removed by Restore: %v", err)
	}
}

func TestHead(t *testing.T) {
	repo := newClone(t)
	got, err := repo.Head(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 40 {
		t.Errorf("Head() = %q, want a 40 character SHA", got)
	}
}

func TestSlug(t *testing.T) {
	repo := newClone(t)
	ctx := context.Background()

	t.Setenv("GITHUB_REPOSITORY", "")
	run(t, repo.Root, "remote", "add", "origin", "git@github.com:acme/app.git")
	owner, name, err := repo.Slug(ctx)
	if err != nil || owner != "acme" || name != "app" {
		t.Errorf("Slug() from origin = %q, %q, %v", owner, name, err)
	}

	t.Setenv("GITHUB_REPOSITORY", "other/project")
	owner, name, err = repo.Slug(ctx)
	if err != nil || owner != "other" || name != "project" {
		t.Errorf("Slug() from environment = %q, %q, %v", owner, name, err)
	}
}

func TestParseRemoteURL(t *testing.T) {
	for _, raw := range []string{
		"https://github.com/acme/app",
		"https://github.com/acme/app.git",
		"ssh://git@github.com/acme/app.git",
		"git@github.com:acme/app.git",
	} {
		owner, name, err := parseRemoteURL(raw)
		if err != nil || owner != "acme" || name != "app" {
			t.Errorf("parseRemoteURL(%q) = %q, %q, %v", raw, owner, name, err)
		}
	}
	for _, raw := range []string{"", "acme/app", "https://github.com/acme", "/local/path"} {
		if _, _, err := parseRemoteURL(raw); err == nil {
			t.Errorf("parseRemoteURL(%q): want an error", raw)
		}
	}
}
