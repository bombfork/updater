package update

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/bombfork/updater/internal/config"
	"github.com/bombfork/updater/internal/packager"
)

// fakePackager holds, per instance directory, the versions an update leads
// to. Versions listed in reverted are undone by the post-update command.
type fakePackager struct {
	instances []packager.Instance
	current   map[string]packager.Snapshot
	updated   map[string]packager.Snapshot
	reverted  map[string]packager.Snapshot
	updateErr error
	steps     []string
	// pins are the ones given to the last update.
	pins []string
}

func (f *fakePackager) Name() string { return "fake" }

func (f *fakePackager) Detect(string) ([]packager.Instance, error) { return f.instances, nil }

func (f *fakePackager) Snapshot(_ context.Context, _ string, i packager.Instance) (packager.Snapshot, error) {
	f.steps = append(f.steps, "snapshot "+i.Dir)
	return f.current[i.Dir], nil
}

func (f *fakePackager) UpdateCompatible(_ context.Context, _ string, i packager.Instance, pins []string) error {
	f.steps = append(f.steps, "update "+i.Dir)
	f.pins = pins
	if f.updateErr != nil {
		return f.updateErr
	}
	if next, ok := f.updated[i.Dir]; ok {
		f.current[i.Dir] = next
	}
	return nil
}

func (f *fakePackager) PostUpdate(_ context.Context, _ string, i packager.Instance) error {
	f.steps = append(f.steps, "post-update "+i.Dir)
	if next, ok := f.reverted[i.Dir]; ok {
		f.current[i.Dir] = next
	}
	return nil
}

// targetsOf makes every instance of the fake a target, as a repository
// without configuration does.
func targetsOf(t *testing.T, fake *fakePackager) []Target {
	t.Helper()
	plan, err := NewPlan("/repo", []packager.Packager{fake}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return plan.Targets
}

func TestCompatible(t *testing.T) {
	root := packager.Instance{Packager: "fake", Dir: "."}
	tools := packager.Instance{Packager: "fake", Dir: "tools"}
	fake := &fakePackager{
		instances: []packager.Instance{root, tools},
		current: map[string]packager.Snapshot{
			".":     {{Name: "a", Version: "1.0.0"}, {Name: "b", Version: "2.0.0", Indirect: true}},
			"tools": {{Name: "c", Version: "0.1.0"}},
		},
		updated: map[string]packager.Snapshot{
			".": {{Name: "a", Version: "1.1.0"}, {Name: "b", Version: "2.0.0", Indirect: true}},
		},
	}

	results, err := Compatible(context.Background(), "/repo", targetsOf(t, fake))
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2", len(results))
	}

	wantChanges := []packager.Change{{Name: "a", From: "1.0.0", To: "1.1.0"}}
	if results[0].Instance != root || !reflect.DeepEqual(results[0].Changes, wantChanges) {
		t.Errorf("root result = %+v, want changes %+v", results[0], wantChanges)
	}
	if !strings.HasPrefix(results[0].Message, "deps(fake): bump fake deps\n") {
		t.Errorf("root message = %q", results[0].Message)
	}

	if results[1].Instance != tools || len(results[1].Changes) != 0 || results[1].Message != "" {
		t.Errorf("tools result = %+v, want no change and no message", results[1])
	}

	wantSteps := []string{
		"snapshot .", "update .", "post-update .", "snapshot .",
		"snapshot tools", "update tools", "post-update tools", "snapshot tools",
	}
	if !reflect.DeepEqual(fake.steps, wantSteps) {
		t.Errorf("steps = %q, want %q", fake.steps, wantSteps)
	}
}

func TestCompatibleIgnoresRevertedUpdate(t *testing.T) {
	before := packager.Snapshot{{Name: "a", Version: "1.0.0"}}
	fake := &fakePackager{
		instances: []packager.Instance{{Packager: "fake", Dir: "."}},
		current:   map[string]packager.Snapshot{".": before},
		updated:   map[string]packager.Snapshot{".": {{Name: "a", Version: "1.1.0"}}},
		reverted:  map[string]packager.Snapshot{".": before},
	}

	results, err := Compatible(context.Background(), "/repo", targetsOf(t, fake))
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || len(results[0].Changes) != 0 {
		t.Errorf("results = %+v, want one result without changes", results)
	}
}

func TestCompatibleStopsOnFailure(t *testing.T) {
	boom := errors.New("boom")
	fake := &fakePackager{
		instances: []packager.Instance{{Packager: "fake", Dir: "."}, {Packager: "fake", Dir: "tools"}},
		current:   map[string]packager.Snapshot{},
		updateErr: boom,
	}

	results, err := Compatible(context.Background(), "/repo", targetsOf(t, fake))
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
	if len(results) != 0 {
		t.Errorf("results = %+v, want none", results)
	}
	if want := []string{"snapshot .", "update ."}; !reflect.DeepEqual(fake.steps, want) {
		t.Errorf("steps = %q, want %q", fake.steps, want)
	}
}

func TestNewPlanAppliesConfiguration(t *testing.T) {
	fake := &fakePackager{instances: []packager.Instance{
		{Packager: "fake", Dir: "."},
		{Packager: "fake", Dir: "tools"},
		{Packager: "fake", Dir: "new"},
	}}
	cfg := &config.Config{Instances: map[string]config.Instance{
		"fake":       {Pin: []string{"a"}},
		"fake/tools": {Disabled: true},
	}}

	plan, err := NewPlan("/repo", []packager.Packager{fake}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Targets) != 1 || plan.Targets[0].Instance.Dir != "." || !reflect.DeepEqual(plan.Targets[0].Config.Pin, []string{"a"}) {
		t.Errorf("targets = %+v, want the root instance with its pin", plan.Targets)
	}
	if want := []packager.Instance{{Packager: "fake", Dir: "tools"}}; !reflect.DeepEqual(plan.Disabled, want) {
		t.Errorf("disabled = %+v, want %+v", plan.Disabled, want)
	}
	if want := []packager.Instance{{Packager: "fake", Dir: "new"}}; !reflect.DeepEqual(plan.Unknown, want) {
		t.Errorf("unknown = %+v, want %+v", plan.Unknown, want)
	}
}

func TestInstancePassesPins(t *testing.T) {
	instance := packager.Instance{Packager: "fake", Dir: "."}
	fake := &fakePackager{
		current: map[string]packager.Snapshot{".": {{Name: "a", Version: "1.0.0"}, {Name: "b", Version: "1.0.0"}}},
		updated: map[string]packager.Snapshot{".": {{Name: "a", Version: "1.0.0"}, {Name: "b", Version: "1.1.0"}}},
	}
	target := Target{Packager: fake, Instance: instance, Config: config.Instance{Pin: []string{"a"}}}

	result, err := Instance(context.Background(), "/repo", target)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fake.pins, []string{"a"}) {
		t.Errorf("pins given to the packager = %q, want [a]", fake.pins)
	}
	if want := []packager.Change{{Name: "b", From: "1.0.0", To: "1.1.0"}}; !reflect.DeepEqual(result.Changes, want) {
		t.Errorf("changes = %+v, want %+v", result.Changes, want)
	}
}

func TestInstanceRefusesAMovedPin(t *testing.T) {
	instance := packager.Instance{Packager: "fake", Dir: "."}
	// This packager ignores the pin.
	fake := &fakePackager{
		current: map[string]packager.Snapshot{".": {{Name: "a", Version: "1.0.0"}}},
		updated: map[string]packager.Snapshot{".": {{Name: "a", Version: "1.1.0"}}},
	}
	target := Target{Packager: fake, Instance: instance, Config: config.Instance{Pin: []string{"a"}}}

	_, err := Instance(context.Background(), "/repo", target)
	if err == nil || !strings.Contains(err.Error(), "pinned dependencies: a") {
		t.Errorf("err = %v, want a pinned dependency error", err)
	}
}

// recordingShell stands for the shell that runs post-update commands.
type recordingShell struct {
	calls []string
}

func (r *recordingShell) Run(_ context.Context, dir string, name string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, dir+": "+name+" "+strings.Join(args, " "))
	return nil, nil
}

func TestInstanceRunsConfiguredPostUpdate(t *testing.T) {
	recorded := &recordingShell{}
	previous := shell
	shell = recorded
	t.Cleanup(func() { shell = previous })

	instance := packager.Instance{Packager: "fake", Dir: "tools"}
	fake := &fakePackager{current: map[string]packager.Snapshot{}}
	target := Target{Packager: fake, Instance: instance, Config: config.Instance{PostUpdate: "mise run generate"}}

	if _, err := Instance(context.Background(), "/repo", target); err != nil {
		t.Fatal(err)
	}
	if want := []string{"/repo/tools: sh -c mise run generate"}; !reflect.DeepEqual(recorded.calls, want) {
		t.Errorf("shell calls = %q, want %q", recorded.calls, want)
	}
	// The packager's own post-update command is replaced, not added to.
	if want := []string{"snapshot tools", "update tools", "snapshot tools"}; !reflect.DeepEqual(fake.steps, want) {
		t.Errorf("steps = %q, want %q", fake.steps, want)
	}
}

// gatedPackager is a fake that can hold young versions back, and records
// what it was asked.
type gatedPackager struct {
	fakePackager
	age    time.Duration
	exempt []string
}

func (g *gatedPackager) WithMinimumAge(age time.Duration, exempt []string) packager.Packager {
	return &gatedPackager{fakePackager: g.fakePackager, age: age, exempt: exempt}
}

func TestNewPlanGivesThePackagerItsMinimumAge(t *testing.T) {
	gated := &gatedPackager{fakePackager: fakePackager{instances: []packager.Instance{
		{Packager: "fake", Dir: "."},
		{Packager: "fake", Dir: "tools"},
	}}}
	cfg := &config.Config{Instances: map[string]config.Instance{
		"fake":       {MinimumAge: config.Age(24 * time.Hour), NoMinimumAge: []string{"own/*"}},
		"fake/tools": {},
	}}

	plan, err := NewPlan("/repo", []packager.Packager{gated}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Targets) != 2 {
		t.Fatalf("targets = %+v, want both instances", plan.Targets)
	}
	with, ok := plan.Targets[0].Packager.(*gatedPackager)
	if !ok || with.age != 24*time.Hour || !reflect.DeepEqual(with.exempt, []string{"own/*"}) {
		t.Errorf("packager of the root instance = %+v, want one day and its exemptions", plan.Targets[0].Packager)
	}
	// Each instance has its own setting.
	if plan.Targets[1].Packager != packager.Packager(gated) {
		t.Errorf("packager of the instance without minimum age = %+v, want the packager as it is", plan.Targets[1].Packager)
	}
}

func TestNewPlanRefusesAMinimumAgeThePackagerCannotApply(t *testing.T) {
	fake := &fakePackager{instances: []packager.Instance{{Packager: "fake", Dir: "."}}}
	cfg := &config.Config{Instances: map[string]config.Instance{
		"fake": {MinimumAge: config.Age(24 * time.Hour)},
	}}

	_, err := NewPlan("/repo", []packager.Packager{fake}, cfg)
	want := ".github/updater.yaml: fake: minimum_age is set, and the fake packager cannot tell the age of a version"
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %s", err, want)
	}

	// Disabled, the instance is not looked at.
	cfg.Instances["fake"] = config.Instance{Disabled: true, MinimumAge: config.Age(24 * time.Hour)}
	if _, err := NewPlan("/repo", []packager.Packager{fake}, cfg); err != nil {
		t.Errorf("disabled instance: err = %v, want nil", err)
	}
}
