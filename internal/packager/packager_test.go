package packager

import (
	"reflect"
	"testing"
)

func TestInstanceScope(t *testing.T) {
	tests := []struct {
		instance Instance
		want     string
	}{
		{Instance{Packager: "go", Dir: "."}, "go"},
		{Instance{Packager: "go", Dir: ""}, "go"},
		{Instance{Packager: "go", Dir: "tools"}, "go/tools"},
		{Instance{Packager: "cargo", Dir: "crates/core"}, "cargo/crates/core"},
	}
	for _, tt := range tests {
		if got := tt.instance.Scope(); got != tt.want {
			t.Errorf("%+v.Scope() = %q, want %q", tt.instance, got, tt.want)
		}
	}
}

func TestDiff(t *testing.T) {
	before := Snapshot{
		{Name: "example.com/updated", Version: "v1.0.0"},
		{Name: "example.com/same", Version: "v2.0.0"},
		{Name: "example.com/removed", Version: "v0.3.0", Indirect: true},
		{Name: "example.com/indirect", Version: "v0.1.0", Indirect: true},
		{Name: "example.com/promoted", Version: "v1.1.0", Indirect: true},
	}
	after := Snapshot{
		{Name: "example.com/updated", Version: "v1.2.0"},
		{Name: "example.com/same", Version: "v2.0.0"},
		{Name: "example.com/indirect", Version: "v0.2.0", Indirect: true},
		{Name: "example.com/promoted", Version: "v1.1.0"},
		{Name: "example.com/added", Version: "v0.9.0", Indirect: true},
	}

	want := []Change{
		{Name: "example.com/added", To: "v0.9.0", Indirect: true},
		{Name: "example.com/indirect", From: "v0.1.0", To: "v0.2.0", Indirect: true},
		{Name: "example.com/removed", From: "v0.3.0", Indirect: true},
		{Name: "example.com/updated", From: "v1.0.0", To: "v1.2.0"},
	}
	if got := Diff(before, after); !reflect.DeepEqual(got, want) {
		t.Errorf("Diff() =\n%+v\nwant\n%+v", got, want)
	}
}

func TestDiffPutsPlatformFirst(t *testing.T) {
	before := Snapshot{
		{Name: "toolchain", Version: "go1.27.4", Platform: true},
		{Name: "go", Version: "1.21.0", Platform: true},
		{Name: "example.com/a", Version: "v1.0.0"},
	}
	after := Snapshot{
		{Name: "toolchain", Version: "go1.27.5", Platform: true},
		{Name: "go", Version: "1.23.0", Platform: true},
		{Name: "example.com/a", Version: "v1.1.0"},
	}

	want := []Change{
		{Name: "go", From: "1.21.0", To: "1.23.0", Platform: true},
		{Name: "toolchain", From: "go1.27.4", To: "go1.27.5", Platform: true},
		{Name: "example.com/a", From: "v1.0.0", To: "v1.1.0"},
	}
	if got := Diff(before, after); !reflect.DeepEqual(got, want) {
		t.Errorf("Diff() =\n%+v\nwant\n%+v", got, want)
	}
}

func TestDiffTellsWhatOnlyTheCIUses(t *testing.T) {
	before := Snapshot{
		{Name: "example/moved", Version: "v1", CI: true},
		{Name: "example/removed", Version: "v1", CI: true},
		{Name: "example/shipped", Version: "v1"},
	}
	after := Snapshot{
		{Name: "example/added", Version: "v1", CI: true},
		{Name: "example/moved", Version: "v2", CI: true},
		{Name: "example/shipped", Version: "v2"},
	}

	want := []Change{
		{Name: "example/added", To: "v1", CI: true},
		{Name: "example/moved", From: "v1", To: "v2", CI: true},
		{Name: "example/removed", From: "v1", CI: true},
		{Name: "example/shipped", From: "v1", To: "v2"},
	}
	if got := Diff(before, after); !reflect.DeepEqual(got, want) {
		t.Errorf("Diff() =\n%+v\nwant\n%+v", got, want)
	}
}

func TestDiffNoChange(t *testing.T) {
	snapshot := Snapshot{{Name: "example.com/a", Version: "v1.0.0"}}
	if got := Diff(snapshot, snapshot); len(got) != 0 {
		t.Errorf("Diff() = %+v, want no change", got)
	}
}
