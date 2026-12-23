package rolling

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/bombfork/updater/internal/github"
	"github.com/bombfork/updater/internal/packager"
	"github.com/bombfork/updater/internal/update"
)

// branchHost is a fakeHost that knows which branches exist by name.
type branchHost struct {
	fakeHost
	existing map[string]bool
	asked    []string
	err      error
}

func (b *branchHost) Branch(_ context.Context, name string) (*github.Branch, error) {
	b.asked = append(b.asked, name)
	if b.err != nil {
		return nil, b.err
	}
	if !b.existing[name] {
		return nil, github.ErrNotFound
	}
	return &github.Branch{SHA: "c1"}, nil
}

func targetsFor(instances ...packager.Instance) []update.Target {
	var targets []update.Target
	for _, instance := range instances {
		targets = append(targets, update.Target{Instance: instance})
	}
	return targets
}

var checked = targetsFor(
	packager.Instance{Packager: "go", Dir: "."},
	packager.Instance{Packager: "go", Dir: "tools/gen"},
	packager.Instance{Packager: "cargo", Dir: "."},
)

func TestReservedNames(t *testing.T) {
	want := []string{
		"updater",
		"updater/cargo",
		"updater/cargo/major",
		"updater/go",
		"updater/go/major",
		"updater/go/tools",
		"updater/go/tools/gen",
		"updater/go/tools/gen/major",
	}
	if got := reservedNames(checked); !reflect.DeepEqual(got, want) {
		t.Errorf("reservedNames() = %q, want %q", got, want)
	}

	// Without instance, the branch of the configuration still needs the
	// root free.
	if got := reservedNames(nil); !reflect.DeepEqual(got, []string{"updater"}) {
		t.Errorf("reservedNames(nil) = %q, want [updater]", got)
	}
}

func TestCheckBranchNames(t *testing.T) {
	host := &branchHost{existing: map[string]bool{
		// Branches of updater itself are no obstacle.
		"updater/go/compatible": true,
		"updater/configuration": true,
	}}
	if err := CheckBranchNames(context.Background(), host, checked); err != nil {
		t.Errorf("CheckBranchNames() = %v, want nil", err)
	}
	if len(host.asked) != 8 {
		t.Errorf("asked about %q, want the 8 reserved names", host.asked)
	}
	if len(host.writes) != 0 {
		t.Errorf("the check wrote %q", host.writes)
	}
}

func TestCheckBranchNamesReportsWhatIsInTheWay(t *testing.T) {
	host := &branchHost{existing: map[string]bool{"updater": true}}
	err := CheckBranchNames(context.Background(), host, checked)
	want := `a branch named "updater" is in the way: updater keeps its branches under "updater/", ` +
		`and git cannot hold a branch and other branches under its name. ` +
		`Rename or delete what is listed, then run updater again`
	if err == nil || err.Error() != want {
		t.Errorf("err =\n%v\nwant\n%s", err, want)
	}

	host = &branchHost{existing: map[string]bool{"updater/go": true, "updater/cargo/major": true}}
	err = CheckBranchNames(context.Background(), host, checked)
	if err == nil || !strings.HasPrefix(err.Error(), `branches named "updater/cargo/major", "updater/go" are in the way: `) {
		t.Errorf("err = %v, want both branches named", err)
	}
}

func TestCheckBranchNamesPassesOtherErrorsOn(t *testing.T) {
	boom := errors.New("boom")
	host := &branchHost{err: boom}
	if err := CheckBranchNames(context.Background(), host, checked); !errors.Is(err, boom) {
		t.Errorf("err = %v, want %v", err, boom)
	}
}
