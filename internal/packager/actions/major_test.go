package actions

import (
	"context"
	"reflect"
	"testing"

	"github.com/bombfork/updater/internal/packager"
)

const (
	shaV7  = "7777777777777777777777777777777777777777"
	shaV61 = "6161616161616161616161616161616161616161"
)

// majorTags holds repositories with a newer major than the pins below.
var majorTags = map[string][]Tag{
	"actions/checkout": {
		{Name: "v7", SHA: shaV7},
		{Name: "v7.0.0", SHA: shaV7},
		{Name: "v6", SHA: shaNew},
		{Name: "v6.0.1", SHA: shaNew},
	},
	"jdx/mise-action": {
		{Name: "v6.1.0", SHA: shaV61},
		{Name: "v6.0.0", SHA: shaTop},
		{Name: "v5.6.2", SHA: shaOld},
	},
	"bombfork/updater": {
		{Name: "v1.0.0", SHA: shaV7},
		{Name: "v0.5.0", SHA: shaOld},
	},
	"example/current": {
		{Name: "v2.0.0", SHA: shaOld},
	},
}

func majorPackager() *Packager {
	return &Packager{Tags: func(_ context.Context, repo string) ([]Tag, error) {
		return majorTags[repo], nil
	}}
}

const majorWorkflow = `steps:
  - uses: actions/checkout@` + shaNew + ` # v6
  - uses: actions/checkout@v6
  - uses: jdx/mise-action@` + shaOld + ` # v5.6.2
  - uses: bombfork/updater@` + shaOld + ` # v0.5.0
    with:
      version: v0.5.0
  - uses: example/current@v2.0.0
`

func TestMajors(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".github/workflows/ci.yml", majorWorkflow)

	got, err := majorPackager().Majors(context.Background(), root, instance)
	if err != nil {
		t.Fatal(err)
	}
	want := []packager.Major{
		{Dependency: "actions/checkout", From: "v6", To: "v7"},
		{Dependency: "bombfork/updater", From: "v0", To: "v1"},
		{Dependency: "jdx/mise-action", From: "v5", To: "v6"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Majors() = %+v, want %+v", got, want)
	}
}

func TestUpdateMajor(t *testing.T) {
	tests := []struct {
		name  string
		major packager.Major
		want  string
	}{
		{
			name:  "pins on a bare major follow the bare major tag",
			major: packager.Major{Dependency: "actions/checkout", From: "v6", To: "v7"},
			want: `steps:
  - uses: actions/checkout@` + shaV7 + ` # v7
  - uses: actions/checkout@` + shaV7 + ` # v7
  - uses: jdx/mise-action@` + shaOld + ` # v5.6.2
  - uses: bombfork/updater@` + shaOld + ` # v0.5.0
    with:
      version: v0.5.0
  - uses: example/current@v2.0.0
`,
		},
		{
			name:  "a full version goes to the newest version of the new major",
			major: packager.Major{Dependency: "jdx/mise-action", From: "v5", To: "v6"},
			want: `steps:
  - uses: actions/checkout@` + shaNew + ` # v6
  - uses: actions/checkout@v6
  - uses: jdx/mise-action@` + shaV61 + ` # v6.1.0
  - uses: bombfork/updater@` + shaOld + ` # v0.5.0
    with:
      version: v0.5.0
  - uses: example/current@v2.0.0
`,
		},
		{
			name:  "the version input follows",
			major: packager.Major{Dependency: "bombfork/updater", From: "v0", To: "v1"},
			want: `steps:
  - uses: actions/checkout@` + shaNew + ` # v6
  - uses: actions/checkout@v6
  - uses: jdx/mise-action@` + shaOld + ` # v5.6.2
  - uses: bombfork/updater@` + shaV7 + ` # v1.0.0
    with:
      version: v1.0.0
  - uses: example/current@v2.0.0
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			write(t, root, ".github/workflows/ci.yml", majorWorkflow)

			if err := majorPackager().UpdateMajor(context.Background(), root, instance, tt.major); err != nil {
				t.Fatal(err)
			}
			if got := read(t, root, ".github/workflows/ci.yml"); got != tt.want {
				t.Errorf("workflow =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}
