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
