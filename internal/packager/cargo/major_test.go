package cargo

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/bombfork/updater/internal/packager"
)

func TestIndexPath(t *testing.T) {
	for name, want := range map[string]string{
		"a":      "1/a",
		"cc":     "2/cc",
		"syn":    "3/s/syn",
		"rand":   "ra/nd/rand",
		"Serde":  "se/rd/serde",
		"tokio":  "to/ki/tokio",
		"a-b_cd": "a-/b_/a-b_cd",
	} {
		if got := indexPath(name); got != want {
			t.Errorf("indexPath(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestNewest(t *testing.T) {
	index := `{"name":"demo","vers":"0.9.0","yanked":false}
{"name":"demo","vers":"1.2.0","yanked":false}
{"name":"demo","vers":"1.10.0","yanked":false}
{"name":"demo","vers":"2.0.0","yanked":true}
{"name":"demo","vers":"2.0.0-rc.1","yanked":false}
`
	got, err := newest([]byte(index))
	if err != nil || got != "1.10.0" {
		t.Errorf("newest() = %q, %v; want 1.10.0", got, err)
	}

	if _, err := newest([]byte(`{"name":"demo","vers":"1.0.0","yanked":true}` + "\n")); err == nil {
		t.Error("newest() with only yanked versions: want an error")
	}
	if _, err := newest([]byte("not json\n")); err == nil {
		t.Error("newest() with an unparseable index: want an error")
	}
}

// majorRunner answers `cargo metadata` with the fixture and records the
// other commands. cargo-edit is installed unless noEdit is set.
type majorRunner struct {
	noEdit bool
	calls  []string
}

func (r *majorRunner) Run(_ context.Context, _ string, name string, args ...string) ([]byte, error) {
	command := strings.Join(append([]string{name}, args...), " ")
	switch command {
	case "cargo metadata --format-version 1":
		return []byte(metadataOutput), nil
	case "cargo upgrade --version":
		if r.noEdit {
			return nil, errors.New("no such command: upgrade")
		}
		return []byte("cargo-edit-upgrade 0.13.8\n"), nil
	}
	r.calls = append(r.calls, command)
	return nil, nil
}

// latestOf answers from a table of newest versions and records what it was
// asked.
func latestOf(table map[string]string, asked *[]string) func(context.Context, string) (string, error) {
	return func(_ context.Context, name string) (string, error) {
		*asked = append(*asked, name)
		version, ok := table[name]
		if !ok {
			return "", errors.New("no such crate")
		}
		return version, nil
	}
}

func TestMajors(t *testing.T) {
	var asked []string
	p := &Packager{
		Runner: &majorRunner{},
		Latest: latestOf(map[string]string{
			// Same line as the locked 1.0.229: a compatible update.
			"serde": "1.0.230",
			// Locked at 0.4.3: for a 0.x crate the minor is the major.
			"getrandom": "0.5.1",
		}, &asked),
	}

	got, err := p.Majors(context.Background(), "/repo", instance)
	if err != nil {
		t.Fatal(err)
	}
	want := []packager.Major{{Dependency: "getrandom", From: "0.4", To: "0.5"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Majors() = %+v, want %+v", got, want)
	}
	// Only the crates the workspace requires itself and takes from
	// crates.io: not syn, which is indirect, nor forked, which comes from
	// git.
	if joined := strings.Join(sorted(asked), ","); joined != "getrandom,serde" {
		t.Errorf("asked the index about %q, want getrandom and serde", joined)
	}
}

func TestMajorsNeedCargoEdit(t *testing.T) {
	var asked []string
	p := &Packager{
		Runner: &majorRunner{noEdit: true},
		Latest: latestOf(map[string]string{"serde": "2.0.0", "getrandom": "1.0.0"}, &asked),
	}

	got, err := p.Majors(context.Background(), "/repo", instance)
	if err == nil || !strings.Contains(err.Error(), "cargo-edit is required") {
		t.Errorf("err = %v, want it to ask for cargo-edit", err)
	}
	if len(got) != 0 || len(asked) != 0 {
		t.Errorf("Majors() without cargo-edit = %+v, asked %q; want nothing listed", got, asked)
	}
}

func TestMajorsFailWhenTheIndexDoes(t *testing.T) {
	var asked []string
	p := &Packager{Runner: &majorRunner{}, Latest: latestOf(map[string]string{}, &asked)}

	if _, err := p.Majors(context.Background(), "/repo", instance); err == nil {
		t.Error("Majors() with an unreachable index: want an error")
	}
}

func TestUpdateMajor(t *testing.T) {
	runner := &majorRunner{}
	p := &Packager{Runner: runner}
	major := packager.Major{Dependency: "getrandom", From: "0.4", To: "0.5"}

	if err := p.UpdateMajor(context.Background(), "/repo", instance, major); err != nil {
		t.Fatal(err)
	}
	want := []string{"cargo upgrade --incompatible allow --package getrandom"}
	if !reflect.DeepEqual(runner.calls, want) {
		t.Errorf("calls = %q, want %q", runner.calls, want)
	}
}

func sorted(values []string) []string {
	out := append([]string(nil), values...)
	sort.Strings(out)
	return out
}
