package rolling

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/bombfork/updater/internal/config"
	"github.com/bombfork/updater/internal/github"
	"github.com/bombfork/updater/internal/packager"
	"github.com/bombfork/updater/internal/update"
)

// majorPackager is a fakePackager that also has majors to offer. Applying one
// changes the dependency of the instance, unless it is listed as broken.
type majorPackager struct {
	*fakePackager
	majors []packager.Major
	broken map[string]bool
}

func (m *majorPackager) Majors(context.Context, string, packager.Instance) ([]packager.Major, error) {
	return m.majors, nil
}

func (m *majorPackager) UpdateMajor(_ context.Context, _ string, i packager.Instance, major packager.Major) error {
	if m.broken[major.Dependency] {
		return errors.New("the new major dropped a package")
	}
	m.worktree.dirty[i.Dir] = true
	return nil
}

func newMajorPackager(majors ...packager.Major) (*majorPackager, *fakeWorktree) {
	worktree := &fakeWorktree{dirty: map[string]bool{}}
	return &majorPackager{
		fakePackager: &fakePackager{
			instances: []packager.Instance{{Packager: "go", Dir: "."}},
			worktree:  worktree,
		},
		majors: majors,
		broken: map[string]bool{},
	}, worktree
}

func majorTargets(p packager.Packager, cfg config.Instance) []update.Target {
	return []update.Target{{Packager: p, Instance: packager.Instance{Packager: "go", Dir: "."}, Config: cfg}}
}

var (
	clientMajor = packager.Major{Dependency: "example.com/client", From: "v86", To: "v93"}
	yamlMajor   = packager.Major{Dependency: "gopkg.in/yaml", From: "v2", To: "v3"}
)

func TestMajorBranch(t *testing.T) {
	got := MajorBranch(packager.Instance{Packager: "go", Dir: "tools"}, clientMajor)
	if want := "updater/go/tools/major/example.com-client"; got != want {
		t.Errorf("MajorBranch() = %q, want %q", got, want)
	}
}

func TestMajorsOpensOnePullRequestPerMajor(t *testing.T) {
	fake, worktree := newMajorPackager(clientMajor, yamlMajor)
	host := &fakeHost{tree: "t1"}
	sync := &Sync{Host: host, Base: "main", BaseSHA: "base"}

	outcomes, err := Majors(context.Background(), "/repo", majorTargets(fake, config.Instance{}), worktree, sync)
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomes) != 2 {
		t.Fatalf("got %d outcomes, want 2", len(outcomes))
	}
	for i, want := range []struct {
		branch string
		major  packager.Major
	}{
		{"updater/go/major/example.com-client", clientMajor},
		{"updater/go/major/gopkg.in-yaml", yamlMajor},
	} {
		o := outcomes[i]
		if o.Action != Created || o.Branch != want.branch || o.Major == nil || *o.Major != want.major {
			t.Errorf("outcome %d = %+v, want %s created for %+v", i, o, want.branch, want.major)
		}
	}

	wantWrites := []string{
		"tree on base with 1 files",
		`commit "deps(go): bump example.com/client to v93" on base with t1`,
		"set updater/go/major/example.com-client to new-commit",
		`open "deps(go): bump example.com/client to v93" from updater/go/major/example.com-client into main`,
		"tree on base with 1 files",
		`commit "deps(go): bump gopkg.in/yaml to v3" on base with t1`,
		"set updater/go/major/gopkg.in-yaml to new-commit",
		`open "deps(go): bump gopkg.in/yaml to v3" from updater/go/major/gopkg.in-yaml into main`,
	}
	if !reflect.DeepEqual(host.writes, wantWrites) {
		t.Errorf("writes =\n%q\nwant\n%q", host.writes, wantWrites)
	}
	// Each major starts from HEAD, like instances do.
	if worktree.restores != 2 {
		t.Errorf("restored %d times, want once per major (2)", worktree.restores)
	}
}

func TestMajorNotesTellHowToRefuse(t *testing.T) {
	notes := majorNotes(packager.Instance{Packager: "go", Dir: "tools"}, clientMajor)
	for _, want := range []string{
		"from v86 to v93",
		"opens it again on its next run",
		"`.github/updater.yaml`",
		"instances:\n  go/tools:\n    no_major:\n      - example.com/client\n",
	} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes miss %q:\n%s", want, notes)
		}
	}

	_, body := pullRequestText("deps(go): bump example.com/client to v93\n\n- a (removed)\n", notes)
	if !strings.HasPrefix(body, "- a (removed)\n\nThis is a major update") || !strings.Contains(body, "\n---\n") {
		t.Errorf("description does not put the notes between the changes and the footer:\n%s", body)
	}
}

func TestMajorsFailsWhenAMajorCannotBeApplied(t *testing.T) {
	fake, worktree := newMajorPackager(clientMajor, yamlMajor)
	fake.broken["example.com/client"] = true
	host := &fakeHost{tree: "t1"}
	sync := &Sync{Host: host, Base: "main", BaseSHA: "base"}

	outcomes, err := Majors(context.Background(), "/repo", majorTargets(fake, config.Instance{}), worktree, sync)

	if err == nil || !strings.Contains(err.Error(), "example.com/client in go: ") ||
		!strings.Contains(err.Error(), "dropped a package") {
		t.Errorf("err = %v, want it to name the major and the reason", err)
	}
	if len(outcomes) != 2 || outcomes[0].Action != Failed || outcomes[0].Failure == "" {
		t.Fatalf("outcomes = %+v, want the failed major first", outcomes)
	}
	// The major after the broken one is still proposed.
	if outcomes[1].Action != Created || outcomes[1].Branch != "updater/go/major/gopkg.in-yaml" {
		t.Errorf("second outcome = %+v, want the other major created", outcomes[1])
	}
	if worktree.restores != 2 {
		t.Errorf("restored %d times, want 2: the tree must be clean after a failure too", worktree.restores)
	}
}

func TestMajorsHonoursPinsAndRefusals(t *testing.T) {
	fake, worktree := newMajorPackager(clientMajor, yamlMajor)
	host := &fakeHost{tree: "t1"}
	sync := &Sync{Host: host, Base: "main", BaseSHA: "base"}
	cfg := config.Instance{Pin: []string{"gopkg.in/yaml"}, NoMajor: []string{"example.com/client"}}

	outcomes, err := Majors(context.Background(), "/repo", majorTargets(fake, cfg), worktree, sync)
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomes) != 0 || len(host.writes) != 0 {
		t.Errorf("outcomes = %+v, writes = %q; want nothing proposed", outcomes, host.writes)
	}
}

func TestMajorsClosesWhatIsNoLongerProposed(t *testing.T) {
	fake, worktree := newMajorPackager()
	host := &fakeHost{
		branches: []string{"updater/go/major/example.com-gone"},
		branch:   &github.Branch{SHA: "c1", TreeSHA: "t1", Parents: []string{"base"}},
		ahead:    []github.Commit{byUpdater},
		pr:       openPR(),
	}
	sync := &Sync{Host: host, Base: "main", BaseSHA: "base"}

	outcomes, err := Majors(context.Background(), "/repo", majorTargets(fake, config.Instance{}), worktree, sync)
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomes) != 1 || outcomes[0].Action != Closed || outcomes[0].Branch != "updater/go/major/example.com-gone" {
		t.Errorf("outcomes = %+v, want the leftover pull request closed", outcomes)
	}
	if want := []string{"close #7", "delete updater/go/major/example.com-gone"}; !reflect.DeepEqual(host.writes, want) {
		t.Errorf("writes = %q, want %q", host.writes, want)
	}
}

func TestMajorsSkipsPackagersWithoutMajors(t *testing.T) {
	worktree := &fakeWorktree{dirty: map[string]bool{}}
	plain := &fakePackager{instances: []packager.Instance{{Packager: "go", Dir: "."}}, worktree: worktree}
	host := &fakeHost{branches: []string{"updater/go/major/example.com-x"}}
	sync := &Sync{Host: host, Base: "main", BaseSHA: "base"}

	outcomes, err := Majors(context.Background(), "/repo", majorTargets(plain, config.Instance{}), worktree, sync)
	if err != nil || len(outcomes) != 0 || len(host.writes) != 0 {
		t.Errorf("outcomes = %+v, writes = %q, err = %v; want nothing", outcomes, host.writes, err)
	}
}
