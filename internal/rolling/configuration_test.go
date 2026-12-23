package rolling

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/bombfork/updater/internal/github"
	"github.com/bombfork/updater/internal/packager"
)

func TestConfigurationProposesUnknownInstances(t *testing.T) {
	host := &fakeHost{tree: "t1"}
	sync := &Sync{Host: host, Base: "main", BaseSHA: "base"}
	content := []byte("instances:\n  go: {}\n")
	unknown := []packager.Instance{
		{Packager: "mise", Dir: "."},
		{Packager: "go", Dir: "tools"},
	}

	out, err := Configuration(context.Background(), sync, content, unknown)
	if err != nil {
		t.Fatal(err)
	}
	if out.Action != Created || out.Branch != "updater/configuration" || out.Instance.Scope() != "updater" {
		t.Errorf("outcome = %+v", out)
	}
	wantChanges := []packager.Change{
		{Name: "go/tools", To: "managed"},
		{Name: "mise", To: "managed"},
	}
	if !reflect.DeepEqual(out.Changes, wantChanges) {
		t.Errorf("changes = %+v, want %+v", out.Changes, wantChanges)
	}
	if !strings.HasPrefix(out.Message, "chore(updater): manage new packager instances\n") ||
		!strings.HasSuffix(out.Message, "- go/tools\n- mise\n") {
		t.Errorf("message =\n%s", out.Message)
	}
	wantWrites := []string{
		"tree on base with 1 files",
		`commit "chore(updater): manage new packager instances" on base with t1`,
		"set updater/configuration to new-commit",
		`open "chore(updater): manage new packager instances" from updater/configuration into main`,
	}
	if !reflect.DeepEqual(host.writes, wantWrites) {
		t.Errorf("writes =\n%q\nwant\n%q", host.writes, wantWrites)
	}
}

func TestConfigurationClosesWhenNothingIsUnknown(t *testing.T) {
	host := &fakeHost{
		branch: &github.Branch{SHA: "c1", TreeSHA: "t1", Parents: []string{"base"}},
		ahead:  []github.Commit{byUpdater},
		pr:     openPR(),
	}
	sync := &Sync{Host: host, Base: "main", BaseSHA: "base"}

	out, err := Configuration(context.Background(), sync, []byte("instances:\n  go: {}\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if out.Action != Closed {
		t.Errorf("action = %s, want %s", out.Action, Closed)
	}
	if want := []string{"close #7", "delete updater/configuration"}; !reflect.DeepEqual(host.writes, want) {
		t.Errorf("writes = %q, want %q", host.writes, want)
	}
}

func TestConfigurationNothingToDo(t *testing.T) {
	host := &fakeHost{}
	sync := &Sync{Host: host, Base: "main", BaseSHA: "base"}

	out, err := Configuration(context.Background(), sync, []byte("instances: {}\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if out.Action != None || len(host.writes) != 0 {
		t.Errorf("outcome = %+v, writes = %q; want nothing", out, host.writes)
	}
}
