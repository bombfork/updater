package actions

import "testing"

var lookupTags = []Tag{
	{Name: "v7", SHA: "s7"},
	{Name: "v7.0.0", SHA: "s7"},
	{Name: "v6", SHA: "s6"},
	{Name: "v6.2.1", SHA: "s621"},
	{Name: "v6.2", SHA: "s621"},
	{Name: "v8.0.0-rc.1", SHA: "rc"},
	{Name: "latest", SHA: "x"},
}

func TestLatestMajor(t *testing.T) {
	got, err := LatestMajor("actions/checkout", lookupTags)
	if err != nil {
		t.Fatal(err)
	}
	if want := (Reference{Action: "actions/checkout", SHA: "s7", Tag: "v7"}); got != want {
		t.Errorf("LatestMajor() = %+v, want %+v", got, want)
	}

	if _, err := LatestMajor("example/none", []Tag{{Name: "v1.0.0", SHA: "a"}}); err == nil {
		t.Error("LatestMajor() without major tag: want an error")
	}
}

func TestLatestRelease(t *testing.T) {
	got, err := LatestRelease("actions/checkout", lookupTags)
	if err != nil {
		t.Fatal(err)
	}
	// The release candidate of v8 is not a release.
	if want := (Reference{Action: "actions/checkout", SHA: "s7", Tag: "v7.0.0"}); got != want {
		t.Errorf("LatestRelease() = %+v, want %+v", got, want)
	}

	if _, err := LatestRelease("example/none", []Tag{{Name: "v1", SHA: "a"}}); err == nil {
		t.Error("LatestRelease() without full version: want an error")
	}
}

func TestExact(t *testing.T) {
	got, err := Exact("actions/checkout", "v6.2.1", lookupTags)
	if err != nil {
		t.Fatal(err)
	}
	if want := (Reference{Action: "actions/checkout", SHA: "s621", Tag: "v6.2.1"}); got != want {
		t.Errorf("Exact() = %+v, want %+v", got, want)
	}

	if _, err := Exact("actions/checkout", "v0.0.1", lookupTags); err == nil {
		t.Error("Exact() with an unknown tag: want an error")
	}
}

func TestPinned(t *testing.T) {
	tests := []struct {
		line    string
		action  string
		version string
		ok      bool
	}{
		{"        uses: bombfork/releaser@" + shaOld + " # v0.15.0", "bombfork/releaser", "v0.15.0", true},
		{"      - uses: actions/checkout@v6", "actions/checkout", "v6", true},
		{"      - uses: example/branch@main", "", "", false},
		{"      - run: echo", "", "", false},
	}
	for _, tt := range tests {
		action, version, ok := Pinned(tt.line)
		if action != tt.action || version != tt.version || ok != tt.ok {
			t.Errorf("Pinned(%q) = %q, %q, %v; want %q, %q, %v", tt.line, action, version, ok, tt.action, tt.version, tt.ok)
		}
	}
}

func TestNewerInMajor(t *testing.T) {
	tags := []Tag{{Name: "v1.0.0"}, {Name: "v0.16.0"}, {Name: "v0.15.0"}, {Name: "v0.16.1-rc.1"}}

	if got, ok := NewerInMajor(tags, "v0.15.0"); !ok || got != "v0.16.0" {
		t.Errorf("NewerInMajor(v0.15.0) = %q, %v; want v0.16.0", got, ok)
	}
	if got, ok := NewerInMajor(tags, "v0.16.0"); ok {
		t.Errorf("NewerInMajor(v0.16.0) = %q, want none: v1.0.0 is another major", got)
	}
	if got, ok := NewerInMajor(tags, "v2.0.0"); ok {
		t.Errorf("NewerInMajor(v2.0.0) = %q, want none", got)
	}
}
