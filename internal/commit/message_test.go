package commit

import (
	"testing"

	"github.com/bombfork/updater/internal/packager"
)

func TestCompatibleMessage(t *testing.T) {
	tests := []struct {
		name     string
		instance packager.Instance
		changes  []packager.Change
		want     string
	}{
		{
			name:     "direct and indirect",
			instance: packager.Instance{Packager: "go", Dir: "tools"},
			changes: []packager.Change{
				{Name: "example.com/cobra", From: "v1.9.1", To: "v1.10.0"},
				{Name: "example.com/sys", From: "v0.30.0", To: "v0.31.0", Indirect: true},
				{Name: "example.com/yaml", From: "v3.0.0", To: "v3.0.1"},
			},
			want: `deps(go/tools): bump go deps

- example.com/cobra v1.9.1 -> v1.10.0
- example.com/yaml v3.0.0 -> v3.0.1

Indirect:

- example.com/sys v0.30.0 -> v0.31.0
`,
		},
		{
			name:     "a raised go line comes first",
			instance: packager.Instance{Packager: "go", Dir: "."},
			changes: []packager.Change{
				{Name: "go", From: "1.21.0", To: "1.23.0", Platform: true},
				{Name: "example.com/cobra", From: "v1.9.1", To: "v1.10.0"},
				{Name: "example.com/sys", From: "v0.30.0", To: "v0.31.0", Indirect: true},
			},
			want: `deps(go): bump go deps

- go 1.21.0 -> 1.23.0
- example.com/cobra v1.9.1 -> v1.10.0

Indirect:

- example.com/sys v0.30.0 -> v0.31.0
`,
		},
		{
			name:     "direct only at the repository root",
			instance: packager.Instance{Packager: "go", Dir: "."},
			changes: []packager.Change{
				{Name: "example.com/cobra", From: "v1.9.1", To: "v1.10.0"},
			},
			want: `deps(go): bump go deps

- example.com/cobra v1.9.1 -> v1.10.0
`,
		},
		{
			name:     "indirect only, added and removed",
			instance: packager.Instance{Packager: "cargo", Dir: "."},
			changes: []packager.Change{
				{Name: "new-crate", To: "0.4.0", Indirect: true},
				{Name: "old-crate", From: "0.2.0", Indirect: true},
			},
			want: `deps(cargo): bump cargo deps

Indirect:

- new-crate 0.4.0 (added)
- old-crate 0.2.0 (removed)
`,
		},
		{
			name:     "only what the CI uses",
			instance: packager.Instance{Packager: "actions", Dir: "."},
			changes: []packager.Change{
				{Name: "actions/checkout", From: "v7 1111111", To: "v7 2222222", CI: true},
			},
			want: `ci(actions): bump actions deps

- actions/checkout v7 1111111 -> v7 2222222
`,
		},
		{
			name:     "what the CI uses and what ships",
			instance: packager.Instance{Packager: "actions", Dir: "."},
			changes: []packager.Change{
				{Name: "actions/cache", From: "v5 1111111", To: "v5 2222222"},
				{Name: "actions/checkout", From: "v7 1111111", To: "v7 2222222", CI: true},
			},
			want: `deps(actions): bump actions deps

- actions/cache v5 1111111 -> v5 2222222
- actions/checkout v7 1111111 -> v7 2222222
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CompatibleMessage(tt.instance, tt.changes); got != tt.want {
				t.Errorf("CompatibleMessage() =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

func TestMajorMessageOfWhatOnlyTheCIUses(t *testing.T) {
	instance := packager.Instance{Packager: "actions", Dir: "."}
	major := packager.Major{Dependency: "actions/checkout", From: "v6", To: "v7"}
	changes := []packager.Change{{Name: "actions/checkout", From: "v6 1111111", To: "v7 2222222", CI: true}}

	want := "ci(actions): bump actions/checkout to v7\n\n- actions/checkout v6 1111111 -> v7 2222222\n"
	if got := MajorMessage(instance, major, changes); got != want {
		t.Errorf("MajorMessage() =\n%s\nwant\n%s", got, want)
	}
}
