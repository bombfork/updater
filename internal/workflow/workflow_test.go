package workflow

import (
	"strings"
	"testing"

	"github.com/bombfork/updater/internal/packager/actions"
)

func options() Options {
	return Options{
		Branch:               "main",
		Cron:                 "0 1 * * 6",
		AppIDVar:             "MAINTENANCE_APP_ID",
		AppInstallationIDVar: "MAINTENANCE_APP_INST_ID",
		AppPrivateKeySecret:  "MAINTENANCE_APP_PEM",
		Checkout:             actions.Reference{Action: "actions/checkout", SHA: "aaaa", Tag: "v6"},
		Updater:              actions.Reference{Action: "bombfork/updater", SHA: "bbbb", Tag: "v0.5.0"},
	}
}

const want = `name: updater

# Written by "updater generate" as a starting point: this file is yours.
# Change the schedule, add steps after the action to announce what it did.
# updater keeps the actions pinned here up to date, its own included.

on:
  workflow_dispatch:
    inputs:
      dry_run:
        description: 'Show what would be done without writing to GitHub'
        type: boolean
        default: false
  schedule:
    - cron: '0 1 * * 6'
  # Rebuilds the other updater pull requests when a dependency update lands,
  # which they need where pull requests must be up to date to be merged.
  # Remove this trigger and the condition of the job if that is not the case.
  push:
    branches: ["main"]

# updater authenticates as a GitHub App, not with the workflow token.
permissions:
  contents: read

jobs:
  update:
    # A push only counts when one of its commits is a dependency update:
    # push triggers cannot filter on commit messages. In the JSON form of
    # the messages, each one starts right after a double quote.
    if: >-
      ${{ github.event_name != 'push' ||
          contains(toJSON(github.event.commits.*.message), '"deps(') }}
    # The latest run replaces one still in progress on the same ref. This is
    # set on the job, not on the workflow: a push that this job skips must
    # not cancel a run that is doing something.
    concurrency:
      group: ${{ github.workflow }}-${{ github.ref }}
      cancel-in-progress: true
    runs-on: ubuntu-latest
    timeout-minutes: 15
    steps:
      - uses: actions/checkout@aaaa # v6
      # updater drives mise and the tools it installs.
      - uses: jdx/mise-action@cccc # v5
      - uses: bombfork/updater@bbbb # v0.5.0
        id: updater
        with:
          version: v0.5.0
          app-id: ${{ vars.MAINTENANCE_APP_ID }}
          app-installation-id: ${{ vars.MAINTENANCE_APP_INST_ID }}
          app-private-key: ${{ secrets.MAINTENANCE_APP_PEM }}
          dry-run: ${{ inputs.dry_run || false }}
      # steps.updater.outputs.opened holds the pull requests opened by this
      # run, one URL per line, and is empty when there is none.
`

func TestRender(t *testing.T) {
	o := options()
	o.Setup = &Setup{
		Reference: actions.Reference{Action: "jdx/mise-action", SHA: "cccc", Tag: "v5"},
		Comment:   "updater drives mise and the tools it installs.",
	}

	got, err := Render(o)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("Render() =\n%s\nwant\n%s", got, want)
	}
}

func TestRenderSetupWithInputs(t *testing.T) {
	o := options()
	o.Setup = &Setup{
		Reference: actions.Reference{Action: "actions/setup-go", SHA: "dddd", Tag: "v6"},
		With:      []string{"go-version: stable"},
		Comment:   "updater drives the go command.",
	}

	got, err := Render(o)
	if err != nil {
		t.Fatal(err)
	}
	wantSteps := `      - uses: actions/checkout@aaaa # v6
      # updater drives the go command.
      - uses: actions/setup-go@dddd # v6
        with:
          go-version: stable
      - uses: bombfork/updater@bbbb # v0.5.0
`
	if !strings.Contains(string(got), wantSteps) {
		t.Errorf("Render() =\n%s\nwant it to contain\n%s", got, wantSteps)
	}
}

func TestRenderWithoutSetup(t *testing.T) {
	got, err := Render(options())
	if err != nil {
		t.Fatal(err)
	}
	wantSteps := `      - uses: actions/checkout@aaaa # v6
      # Install here the packagers updater drives in this repository.
      - uses: bombfork/updater@bbbb # v0.5.0
`
	if !strings.Contains(string(got), wantSteps) {
		t.Errorf("Render() =\n%s\nwant it to contain\n%s", got, wantSteps)
	}
}
