package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestRootVersion(t *testing.T) {
	root := NewRootCommand()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"--version"})

	if err := root.Execute(); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if want := "updater version " + Version; !strings.HasPrefix(out.String(), want) {
		t.Errorf("output %q does not start with %q", out.String(), want)
	}
}

func TestRootRepoRootFlagDefault(t *testing.T) {
	got, err := NewRootCommand().PersistentFlags().GetString(RepoRootFlag)
	if err != nil {
		t.Fatalf("get flag: %v", err)
	}
	if got != "." {
		t.Errorf("default repo root = %q, want %q", got, ".")
	}
}
