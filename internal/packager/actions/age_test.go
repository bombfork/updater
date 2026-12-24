package actions

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/bombfork/updater/internal/packager"
)

const (
	sha60 = "6000000000000000000000000000000000000000"
	sha61 = "6100000000000000000000000000000000000000"
	sha62 = "6200000000000000000000000000000000000000"
	sha70 = "7000000000000000000000000000000000000000"
	sha71 = "7100000000000000000000000000000000000000"
)

var now = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

func ago(d time.Duration) time.Time { return now.Add(-d) }

const day = 24 * time.Hour

// agedRepo is a repository with its tags and when they were released.
type agedRepo struct {
	tags     []Tag
	releases map[string]time.Time
	commits  map[string]time.Time
}

// agedPackager answers from repos and counts the requests about dates.
func agedPackager(repos map[string]agedRepo) (*Packager, *[]string) {
	var asked []string
	p := &Packager{
		Tags: func(_ context.Context, repo string) ([]Tag, error) {
			return repos[repo].tags, nil
		},
		Releases: func(_ context.Context, repo string) (map[string]time.Time, error) {
			asked = append(asked, "releases of "+repo)
			return repos[repo].releases, nil
		},
		CommitDate: func(_ context.Context, repo, sha string) (time.Time, error) {
			asked = append(asked, "commit "+sha[:2]+" of "+repo)
			date, ok := repos[repo].commits[sha]
			if !ok {
				return time.Time{}, errors.New("no such commit")
			}
			return date, nil
		},
		Now: func() time.Time { return now },
	}
	return p, &asked
}

// checkout has v6.2.0 and v7.1.0 released an hour ago, which moved v6 and
// v7, and older versions behind them.
var checkout = agedRepo{
	tags: []Tag{
		{Name: "v7", SHA: sha71},
		{Name: "v7.1.0", SHA: sha71},
		{Name: "v7.0.0", SHA: sha70},
		{Name: "v6", SHA: sha62},
		{Name: "v6.2.0", SHA: sha62},
		{Name: "v6.1.0", SHA: sha61},
		{Name: "v6.0.0", SHA: sha60},
	},
	releases: map[string]time.Time{
		"v7.1.0": ago(time.Hour),
		"v7.0.0": ago(30 * day),
		"v6.2.0": ago(time.Hour),
		"v6.1.0": ago(10 * day),
		"v6.0.0": ago(60 * day),
	},
}

func updated(t *testing.T, p packager.Packager, workflow string, pins ...string) string {
	t.Helper()
	root := t.TempDir()
	write(t, root, ".github/workflows/ci.yml", workflow)
	if err := p.UpdateCompatible(context.Background(), root, instance, pins); err != nil {
		t.Fatal(err)
	}
	return read(t, root, ".github/workflows/ci.yml")
}

func TestMinimumAgeHoldsYoungVersionsBack(t *testing.T) {
	tests := []struct {
		name string
		line string
		want string
	}{
		{"a full version moves to the newest one old enough",
			"actions/checkout@" + sha60 + " # v6.0.0", "actions/checkout@" + sha61 + " # v6.1.0"},
		{"and stays when only younger ones are newer",
			"actions/checkout@" + sha61 + " # v6.1.0", "actions/checkout@" + sha61 + " # v6.1.0"},
		{"a moving tag that just moved is followed to where it was",
			"actions/checkout@" + sha60 + " # v6", "actions/checkout@" + sha61 + " # v6"},
		{"and not at all from where it was",
			"actions/checkout@" + sha61 + " # v6", "actions/checkout@" + sha61 + " # v6"},
		{"a tag reference is pinned to where the moving tag was",
			"actions/checkout@v6", "actions/checkout@" + sha61 + " # v6"},
		{"a tag reference to a full version is pinned to the newest one old enough",
			"actions/checkout@v6.0.0", "actions/checkout@" + sha61 + " # v6.1.0"},
		{"a pin on the young version itself is not taken back",
			"actions/checkout@" + sha62 + " # v6", "actions/checkout@" + sha62 + " # v6"},
		{"nor is a young full version",
			"actions/checkout@" + sha62 + " # v6.2.0", "actions/checkout@" + sha62 + " # v6.2.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base, _ := agedPackager(map[string]agedRepo{"actions/checkout": checkout})
			p := base.WithMinimumAge(day, nil)
			got := updated(t, p, "steps:\n  - uses: "+tt.line+"\n")
			if want := "steps:\n  - uses: " + tt.want + "\n"; got != want {
				t.Errorf("got\n%s\nwant\n%s", got, want)
			}
		})
	}
}

func TestMinimumAgeLetsOldEnoughVersionsThrough(t *testing.T) {
	base, _ := agedPackager(map[string]agedRepo{"actions/checkout": checkout})
	workflow := "steps:\n" +
		"  - uses: actions/checkout@" + sha60 + " # v6.0.0\n" +
		"  - uses: actions/checkout@" + sha60 + " # v6\n"
	want := "steps:\n" +
		"  - uses: actions/checkout@" + sha62 + " # v6.2.0\n" +
		"  - uses: actions/checkout@" + sha62 + " # v6\n"

	// An hour is the age of the newest release.
	if got := updated(t, base.WithMinimumAge(time.Hour, nil), workflow); got != want {
		t.Errorf("at the minimum age exactly: got\n%s\nwant\n%s", got, want)
	}
	// No minimum age: nothing is asked about dates.
	plain, asked := agedPackager(map[string]agedRepo{"actions/checkout": checkout})
	if got := updated(t, plain, workflow); got != want {
		t.Errorf("without minimum age: got\n%s\nwant\n%s", got, want)
	}
	if len(*asked) != 0 {
		t.Errorf("without minimum age, asked %q", *asked)
	}
}

func TestMinimumAgeExemptions(t *testing.T) {
	repos := map[string]agedRepo{
		"actions/checkout": checkout,
		"bombfork/updater": {
			tags:     []Tag{{Name: "v0.9.0", SHA: sha62}, {Name: "v0.8.0", SHA: sha61}},
			releases: map[string]time.Time{"v0.9.0": ago(time.Minute), "v0.8.0": ago(10 * day)},
		},
	}
	workflow := "steps:\n" +
		"  - uses: actions/checkout@" + sha61 + " # v6.1.0\n" +
		"  - uses: bombfork/updater@" + sha61 + " # v0.8.0\n" +
		"  - uses: bombfork/updater/sub@" + sha61 + " # v0.8.0\n"
	held := "steps:\n" +
		"  - uses: actions/checkout@" + sha61 + " # v6.1.0\n"
	moved := "  - uses: bombfork/updater@" + sha62 + " # v0.9.0\n" +
		"  - uses: bombfork/updater/sub@" + sha62 + " # v0.9.0\n"

	for _, exempt := range [][]string{{"bombfork/*"}, {"bombfork/updater"}, {"other/*", "bombfork/upd*"}} {
		base, asked := agedPackager(repos)
		if got := updated(t, base.WithMinimumAge(day, exempt), workflow); got != held+moved {
			t.Errorf("exempt %q: got\n%s\nwant\n%s", exempt, got, held+moved)
		}
		if strings.Contains(strings.Join(*asked, ","), "bombfork") {
			t.Errorf("exempt %q: asked %q, want nothing about the exempt action", exempt, *asked)
		}
	}

	// Not exempt: both wait.
	base, _ := agedPackager(repos)
	if got := updated(t, base.WithMinimumAge(day, []string{"actions/cache"}), workflow); got != workflow {
		t.Errorf("without exemption: got\n%s\nwant\n%s", got, workflow)
	}
}

func TestMinimumAgeFallsBackOnCommitDates(t *testing.T) {
	// A repository that tags without publishing releases.
	repos := map[string]agedRepo{"example/tagged": {
		tags: []Tag{
			{Name: "v1", SHA: sha62},
			{Name: "v1.2.0", SHA: sha62},
			{Name: "v1.1.0", SHA: sha61},
			{Name: "v1.0.0", SHA: sha60},
		},
		commits: map[string]time.Time{sha62: ago(time.Hour), sha61: ago(3 * day)},
	}}
	base, asked := agedPackager(repos)
	workflow := "steps:\n" +
		"  - uses: example/tagged@" + sha60 + " # v1.0.0\n" +
		"  - uses: example/tagged@" + sha60 + " # v1\n"
	want := "steps:\n" +
		"  - uses: example/tagged@" + sha61 + " # v1.1.0\n" +
		"  - uses: example/tagged@" + sha61 + " # v1\n"
	if got := updated(t, base.WithMinimumAge(day, nil), workflow); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	// Releases once for the repository, each commit once, and nothing for
	// the version already in use.
	wantAsked := "releases of example/tagged,commit 62 of example/tagged,commit 61 of example/tagged"
	if got := strings.Join(*asked, ","); got != wantAsked {
		t.Errorf("asked %q, want %q", got, wantAsked)
	}
}

func TestMinimumAgeFailsWithoutDate(t *testing.T) {
	repos := map[string]agedRepo{"example/tagged": {
		tags: []Tag{{Name: "v1.1.0", SHA: sha61}, {Name: "v1.0.0", SHA: sha60}},
	}}
	base, _ := agedPackager(repos)
	root := t.TempDir()
	write(t, root, ".github/workflows/ci.yml", "steps:\n  - uses: example/tagged@"+sha60+" # v1.0.0\n")
	err := base.WithMinimumAge(day, nil).UpdateCompatible(context.Background(), root, instance, nil)
	if err == nil || !strings.Contains(err.Error(), "age of example/tagged v1.1.0") {
		t.Errorf("err = %v, want the tag whose age is unknown", err)
	}
}

func TestMinimumAgeAndMajors(t *testing.T) {
	workflow := "steps:\n" +
		"  - uses: actions/checkout@" + sha61 + " # v6\n" +
		"  - uses: actions/checkout@" + sha61 + " # v6.1.0\n"

	majorsOf := func(repo agedRepo) ([]packager.Major, string) {
		base, _ := agedPackager(map[string]agedRepo{"actions/checkout": repo})
		p := base.WithMinimumAge(day, nil).(*Packager)
		root := t.TempDir()
		write(t, root, ".github/workflows/ci.yml", workflow)
		majors, err := p.Majors(context.Background(), root, instance)
		if err != nil {
			t.Fatal(err)
		}
		for _, major := range majors {
			if err := p.UpdateMajor(context.Background(), root, instance, major); err != nil {
				t.Fatal(err)
			}
		}
		return majors, read(t, root, ".github/workflows/ci.yml")
	}

	// v7.0.0 is old enough, v7.1.0 is not: the major is proposed at v7.0.0,
	// and the bare major stays a bare major.
	majors, got := majorsOf(checkout)
	if len(majors) != 1 || majors[0].To != "v7" {
		t.Fatalf("Majors() = %+v, want v6 -> v7", majors)
	}
	want := "steps:\n" +
		"  - uses: actions/checkout@" + sha70 + " # v7\n" +
		"  - uses: actions/checkout@" + sha70 + " # v7.0.0\n"
	if got != want {
		t.Errorf("after the major update:\n%s\nwant\n%s", got, want)
	}

	// A major whose only version is too young is not proposed yet.
	fresh := agedRepo{tags: checkout.tags, releases: map[string]time.Time{
		"v7.1.0": ago(time.Hour),
		"v7.0.0": ago(2 * time.Hour),
		"v6.2.0": ago(time.Hour),
		"v6.1.0": ago(10 * day),
		"v6.0.0": ago(60 * day),
	}}
	if majors, got := majorsOf(fresh); len(majors) != 0 || got != workflow {
		t.Errorf("Majors() = %+v, workflow\n%s\nwant no major and no change", majors, got)
	}
}

func TestMinimumAgeNeverTakesAPinBack(t *testing.T) {
	// The pin is on v6.2.0, taken before it was old enough, and v6 has
	// moved again since: the newest version old enough is behind the pin.
	sha63 := "6300000000000000000000000000000000000000"
	repo := agedRepo{
		tags: []Tag{
			{Name: "v6", SHA: sha63},
			{Name: "v6.3.0", SHA: sha63},
			{Name: "v6.2.0", SHA: sha62},
			{Name: "v6.2", SHA: sha62},
			{Name: "v6.1.0", SHA: sha61},
		},
		releases: map[string]time.Time{
			"v6.3.0": ago(time.Hour),
			"v6.2.0": ago(2 * time.Hour),
			"v6.1.0": ago(10 * day),
		},
	}
	base, _ := agedPackager(map[string]agedRepo{"actions/checkout": repo})
	workflow := "steps:\n  - uses: actions/checkout@" + sha62 + " # v6\n"
	if got := updated(t, base.WithMinimumAge(day, nil), workflow); got != workflow {
		t.Errorf("got\n%s\nwant no change", got)
	}
}

func TestMinimumAgeLeavesATagReferenceWithNothingOldEnough(t *testing.T) {
	// A major whose first version is an hour old.
	repo := agedRepo{
		tags:     []Tag{{Name: "v6", SHA: sha60}, {Name: "v6.0.0", SHA: sha60}},
		releases: map[string]time.Time{"v6.0.0": ago(time.Hour)},
	}
	base, _ := agedPackager(map[string]agedRepo{"actions/checkout": repo})
	workflow := "steps:\n  - uses: actions/checkout@v6\n"
	if got := updated(t, base.WithMinimumAge(day, nil), workflow); got != workflow {
		t.Errorf("got\n%s\nwant no change", got)
	}
}
