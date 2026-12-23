package cargo

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bombfork/updater/internal/packager"
)

type fakeRunner struct {
	calls  []string
	output []byte
	err    error
}

func (f *fakeRunner) Run(_ context.Context, dir string, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, dir+": "+strings.Join(append([]string{name}, args...), " "))
	return f.output, f.err
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDetect(t *testing.T) {
	root := t.TempDir()
	for _, path := range []string{
		// A workspace with its lock file, and a member that has none.
		"Cargo.toml", "Cargo.lock", "crates/core/Cargo.toml",
		// A package of its own, outside the workspace.
		"tools/gen/Cargo.toml", "tools/gen/Cargo.lock",
		// Build output, dependencies and hidden directories.
		"target/package/app/Cargo.toml", "target/package/app/Cargo.lock",
		"vendor/dep/Cargo.toml", "vendor/dep/Cargo.lock",
		".cache/x/Cargo.toml", ".cache/x/Cargo.lock",
		// A lock file without manifest is not a package.
		"stray/Cargo.lock",
	} {
		writeFile(t, filepath.Join(root, path), "")
	}
	// A library that does not commit its lock file has nothing to update.
	writeFile(t, filepath.Join(root, "lib/Cargo.toml"), "")

	got, err := New().Detect(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []packager.Instance{
		{Packager: "cargo", Dir: "."},
		{Packager: "cargo", Dir: "tools/gen"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Detect() = %+v, want %+v", got, want)
	}
}

// As printed by cargo 1.95, reduced to what is read.
const metadataOutput = `{
	"packages": [
		{"id": "path+file:///src/app#0.9.1", "name": "app", "version": "0.9.1", "source": null},
		{"id": "path+file:///src/app/crates/core#app-core@0.9.1", "name": "app-core", "version": "0.9.1", "source": null},
		{"id": "path+file:///src/local#0.1.0", "name": "local", "version": "0.1.0", "source": null},
		{"id": "registry+https://github.com/rust-lang/crates.io-index#serde@1.0.229", "name": "serde", "version": "1.0.229", "source": "registry+https://github.com/rust-lang/crates.io-index"},
		{"id": "registry+https://github.com/rust-lang/crates.io-index#syn@2.0.100", "name": "syn", "version": "2.0.100", "source": "registry+https://github.com/rust-lang/crates.io-index"},
		{"id": "registry+https://github.com/rust-lang/crates.io-index#syn@1.0.109", "name": "syn", "version": "1.0.109", "source": "registry+https://github.com/rust-lang/crates.io-index"},
		{"id": "registry+https://github.com/rust-lang/crates.io-index#getrandom@0.3.4", "name": "getrandom", "version": "0.3.4", "source": "registry+https://github.com/rust-lang/crates.io-index"},
		{"id": "registry+https://github.com/rust-lang/crates.io-index#getrandom@0.4.3", "name": "getrandom", "version": "0.4.3", "source": "registry+https://github.com/rust-lang/crates.io-index"},
		{"id": "git+https://example.com/forked#forked@0.2.0", "name": "forked", "version": "0.2.0", "source": "git+https://example.com/forked"}
	],
	"workspace_members": ["path+file:///src/app#0.9.1", "path+file:///src/app/crates/core#app-core@0.9.1"],
	"resolve": {
		"nodes": [
			{"id": "path+file:///src/app#0.9.1", "dependencies": [
				"path+file:///src/app/crates/core#app-core@0.9.1",
				"registry+https://github.com/rust-lang/crates.io-index#serde@1.0.229",
				"registry+https://github.com/rust-lang/crates.io-index#getrandom@0.4.3"
			]},
			{"id": "path+file:///src/app/crates/core#app-core@0.9.1", "dependencies": [
				"git+https://example.com/forked#forked@0.2.0"
			]},
			{"id": "registry+https://github.com/rust-lang/crates.io-index#serde@1.0.229", "dependencies": [
				"registry+https://github.com/rust-lang/crates.io-index#syn@2.0.100"
			]}
		]
	}
}`

var instance = packager.Instance{Packager: "cargo", Dir: "."}

func TestSnapshot(t *testing.T) {
	runner := &fakeRunner{output: []byte(metadataOutput)}
	p := &Packager{Runner: runner}

	got, err := p.Snapshot(context.Background(), "/repo", instance)
	if err != nil {
		t.Fatal(err)
	}
	want := packager.Snapshot{
		// Direct through a member of the workspace, and taken from git.
		{Name: "forked", Version: "0.2.0"},
		// Two versions of the same crate: the newest keeps the plain name.
		{Name: "getrandom", Version: "0.4.3"},
		{Name: "getrandom (0.3)", Version: "0.3.4", Indirect: true},
		{Name: "serde", Version: "1.0.229"},
		{Name: "syn", Version: "2.0.100", Indirect: true},
		{Name: "syn (1)", Version: "1.0.109", Indirect: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Snapshot() =\n%+v\nwant\n%+v", got, want)
	}
	if want := []string{"/repo: cargo metadata --format-version 1"}; !reflect.DeepEqual(runner.calls, want) {
		t.Errorf("calls = %q, want %q", runner.calls, want)
	}
}

func TestSnapshotErrors(t *testing.T) {
	failing := &Packager{Runner: &fakeRunner{err: errors.New("boom")}}
	if _, err := failing.Snapshot(context.Background(), "/repo", instance); err == nil {
		t.Error("Snapshot() with a failing command: want an error")
	}
	garbage := &Packager{Runner: &fakeRunner{output: []byte("{not json")}}
	if _, err := garbage.Snapshot(context.Background(), "/repo", instance); err == nil {
		t.Error("Snapshot() with unparseable output: want an error")
	}
}

func TestLine(t *testing.T) {
	for version, want := range map[string]string{
		"1.0.229": "1",
		"2.14.0":  "2",
		"0.4.3":   "0.4",
		"0.0.7":   "0.0.7",
		"weird":   "weird",
	} {
		if got := line(version); got != want {
			t.Errorf("line(%q) = %q, want %q", version, got, want)
		}
	}
}

func TestUpdateCompatible(t *testing.T) {
	runner := &fakeRunner{output: []byte(metadataOutput)}
	p := &Packager{Runner: runner}

	if err := p.UpdateCompatible(context.Background(), "/repo", packager.Instance{Packager: "cargo", Dir: "tools/gen"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := p.PostUpdate(context.Background(), "/repo", instance); err != nil {
		t.Fatal(err)
	}
	if want := []string{filepath.Join("/repo", "tools", "gen") + ": cargo update"}; !reflect.DeepEqual(runner.calls, want) {
		t.Errorf("calls = %q, want %q", runner.calls, want)
	}
}

func TestUpdateCompatibleWithPins(t *testing.T) {
	runner := &fakeRunner{output: []byte(metadataOutput)}
	p := &Packager{Runner: runner}

	if err := p.UpdateCompatible(context.Background(), "/repo", instance, []string{"serde", "getrandom", "absent"}); err != nil {
		t.Fatal(err)
	}
	// Every crate but the pinned ones, both lines of getrandom included.
	want := []string{
		"/repo: cargo metadata --format-version 1",
		"/repo: cargo update --package forked@0.2.0 --package syn@1.0.109 --package syn@2.0.100",
	}
	if !reflect.DeepEqual(runner.calls, want) {
		t.Errorf("calls = %q, want %q", runner.calls, want)
	}
}

func TestUpdateCompatibleWithEverythingPinned(t *testing.T) {
	runner := &fakeRunner{output: []byte(metadataOutput)}
	p := &Packager{Runner: runner}

	if err := p.UpdateCompatible(context.Background(), "/repo", instance, []string{"serde", "getrandom", "syn", "forked"}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"/repo: cargo metadata --format-version 1"}; !reflect.DeepEqual(runner.calls, want) {
		t.Errorf("calls = %q, want only the metadata call", runner.calls)
	}
}
