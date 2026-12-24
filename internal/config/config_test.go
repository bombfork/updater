package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestLoadWithoutFile(t *testing.T) {
	cfg, err := Load(t.TempDir())
	if err != nil || cfg != nil {
		t.Errorf("Load() = %+v, %v; want nil, nil", cfg, err)
	}
}

func TestLoad(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, ".github", "updater.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	content := `instances:
  go:
    pin:
      - example.com/frozen
    no_major: [example.com/big]
    post_update: mise run generate
  go/tools:
    disabled: true
  mise: {}
  actions:
    minimum_age: 1d
    no_minimum_age:
      - bombfork/*
      - actions/checkout
  actions/other:
    minimum_age: 36h
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	want := &Config{Instances: map[string]Instance{
		"go": {
			Pin:        []string{"example.com/frozen"},
			NoMajor:    []string{"example.com/big"},
			PostUpdate: "mise run generate",
		},
		"go/tools": {Disabled: true},
		"mise":     {},
		"actions": {
			MinimumAge:   Age(24 * time.Hour),
			NoMinimumAge: []string{"bombfork/*", "actions/checkout"},
		},
		"actions/other": {MinimumAge: Age(36 * time.Hour)},
	}}
	if !reflect.DeepEqual(cfg, want) {
		t.Errorf("Load() = %+v, want %+v", cfg, want)
	}
}

func TestParseRejects(t *testing.T) {
	for name, content := range map[string]string{
		"unknown top level key": "packagers: {}\n",
		"age without unit":      "instances:\n  actions:\n    minimum_age: 1\n",
		"age in words":          "instances:\n  actions:\n    minimum_age: 1 day\n",
		"age in minutes":        "instances:\n  actions:\n    minimum_age: 90m\n",
		"negative age":          "instances:\n  actions:\n    minimum_age: -1d\n",
		"age as a list":         "instances:\n  actions:\n    minimum_age: [1d]\n",
		"malformed pattern":     "instances:\n  actions:\n    no_minimum_age: [\"bombfork/[\"]\n",
		"unknown instance key":  "instances:\n  go:\n    disable: true\n",
		"scope with a space":    "instances:\n  \"go tools\": {}\n",
		"scope ending with /":   "instances:\n  go/: {}\n",
		"not yaml":              "instances: [\n",
	} {
		if _, err := Parse([]byte(content)); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestFor(t *testing.T) {
	var none *Config
	if _, status := none.For("go"); status != Managed {
		t.Errorf("without configuration: status = %v, want Managed", status)
	}

	cfg := &Config{Instances: map[string]Instance{
		"go":       {Pin: []string{"a"}},
		"go/tools": {Disabled: true},
	}}
	if instance, status := cfg.For("go"); status != Managed || len(instance.Pin) != 1 {
		t.Errorf("listed: %+v, %v", instance, status)
	}
	if _, status := cfg.For("go/tools"); status != Disabled {
		t.Errorf("disabled: status = %v", status)
	}
	if _, status := cfg.For("mise"); status != Unknown {
		t.Errorf("not listed: status = %v", status)
	}
}

func TestGenerate(t *testing.T) {
	got, err := Generate([]string{"mise", "go/tools", "go"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(got), "# Configuration of updater") {
		t.Errorf("header missing:\n%s", got)
	}
	wantEnd := "instances:\n  go: {}\n  go/tools: {}\n  mise: {}\n"
	if !strings.HasSuffix(string(got), wantEnd) {
		t.Errorf("Generate() =\n%s\nwant it to end with\n%s", got, wantEnd)
	}

	cfg, err := Parse(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{"go", "go/tools", "mise"} {
		if _, status := cfg.For(scope); status != Managed {
			t.Errorf("%s: status = %v, want Managed", scope, status)
		}
	}
}

func TestAddKeepsWhatIsThere(t *testing.T) {
	content := `# Our updater setup.
instances:
  # Frozen until the migration is done.
  go:
    pin:
      - example.com/frozen
  mise:
    disabled: true
`
	got, err := Add([]byte(content), []string{"go/tools", "go", "actions"})
	if err != nil {
		t.Fatal(err)
	}
	want := `# Our updater setup.
instances:
  # Frozen until the migration is done.
  go:
    pin:
      - example.com/frozen
  mise:
    disabled: true
  actions: {}
  go/tools: {}
`
	if string(got) != want {
		t.Errorf("Add() =\n%s\nwant\n%s", got, want)
	}
}

func TestAddToEmptyInstances(t *testing.T) {
	for _, content := range []string{"instances:\n", "instances: {}\n", "# only a comment\n{}\n"} {
		got, err := Add([]byte(content), []string{"go"})
		if err != nil {
			t.Fatalf("Add(%q): %v", content, err)
		}
		if !strings.HasSuffix(string(got), "instances:\n  go: {}\n") {
			t.Errorf("Add(%q) =\n%s", content, got)
		}
	}
}
