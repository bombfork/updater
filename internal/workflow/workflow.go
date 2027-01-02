// Package workflow writes the GitHub Actions workflow that runs updater in a
// repository.
package workflow

import (
	"bytes"
	"text/template"

	"github.com/bombfork/updater/internal/packager/actions"
)

// Path is where the workflow is written, relative to the repository root.
const Path = ".github/workflows/updater.yml"

// Options describe the workflow to write.
type Options struct {
	// Branch is the default branch of the repository.
	Branch string
	// Cron is the schedule of the workflow.
	Cron string
	// AppIDVar and AppInstallationIDVar name the variables, and
	// AppPrivateKeySecret the secret, that hold the GitHub App credentials.
	AppIDVar             string
	AppInstallationIDVar string
	AppPrivateKeySecret  string
	// AssigneesVar names the variable that holds the logins the pull
	// requests are assigned to.
	AssigneesVar string

	// Checkout and Updater are the actions every workflow uses.
	Checkout actions.Reference
	Updater  actions.Reference
	// Setup installs the packagers updater drives. It is nil when the
	// repository shows no sign of what to install.
	Setup *Setup
	// Notifier announces what updater did. It is nil when the workflow
	// leaves the announcements to whoever edits it.
	Notifier *Notifier
}

// Notifier are the steps that announce a run with bombfork/notifier.
type Notifier struct {
	actions.Reference
	// DiscordWebhookSecret names the secret that holds the URL of the
	// Discord webhook to announce to.
	DiscordWebhookSecret string
}

// Setup is the step that installs the packagers.
type Setup struct {
	actions.Reference
	// With are the inputs of the action, already formatted as YAML lines.
	With []string
	// Comment says what the step is for.
	Comment string
}

// The template uses [[ ]] so that the ${{ }} of GitHub Actions stay as they
// are.
var workflowTemplate = template.Must(template.New("workflow").Delims("[[", "]]").Parse(`name: updater

# Written by "updater generate" as a starting point: this file is yours.
[[- if .Notifier ]]
# Change the schedule, or what the last steps announce.
[[- else ]]
# Change the schedule, add steps after the action to announce what it did.
[[- end ]]
# updater keeps the actions pinned here up to date, its own included.

on:
  workflow_dispatch:
    inputs:
      dry_run:
        description: 'Show what would be done without writing to GitHub'
        type: boolean
        default: false
  schedule:
    - cron: '[[ .Cron ]]'
  # Rebuilds the other updater pull requests when a dependency update lands,
  # which they need where pull requests must be up to date to be merged.
  # Remove this trigger and the condition of the job if that is not the case.
  push:
    branches: ["[[ .Branch ]]"]

# updater authenticates as a GitHub App, not with the workflow token.
permissions:
  contents: read

jobs:
  update:
    # A push only counts when one of its commits can be a dependency
    # update, of type deps, or ci for what only the workflows use: push
    # triggers cannot filter on commit messages. In the JSON form of
    # the messages, each one starts right after a double quote.
    if: >-
      ${{ github.event_name != 'push' ||
          contains(toJSON(github.event.commits.*.message), '"deps(') ||
          contains(toJSON(github.event.commits.*.message), '"ci(') }}
    # The latest run replaces one still in progress on the same ref. This is
    # set on the job, not on the workflow: a push that this job skips must
    # not cancel a run that is doing something.
    concurrency:
      group: ${{ github.workflow }}-${{ github.ref }}
      cancel-in-progress: true
    runs-on: ubuntu-latest
    timeout-minutes: 15
    steps:
      - uses: [[ .Checkout.Action ]]@[[ .Checkout.SHA ]] # [[ .Checkout.Tag ]]
[[- if .Setup ]]
      # [[ .Setup.Comment ]]
      - uses: [[ .Setup.Action ]]@[[ .Setup.SHA ]] # [[ .Setup.Tag ]]
[[- if .Setup.With ]]
        with:
[[- range .Setup.With ]]
          [[ . ]]
[[- end ]]
[[- end ]]
[[- else ]]
      # Install here the packagers updater drives in this repository.
[[- end ]]
      - uses: [[ .Updater.Action ]]@[[ .Updater.SHA ]] # [[ .Updater.Tag ]]
        id: updater
        with:
          version: [[ .Updater.Tag ]]
          app-id: ${{ vars.[[ .AppIDVar ]] }}
          app-installation-id: ${{ vars.[[ .AppInstallationIDVar ]] }}
          app-private-key: ${{ secrets.[[ .AppPrivateKeySecret ]] }}
          dry-run: ${{ inputs.dry_run || false }}
          # Logins the pull requests opened are assigned to, separated by
          # commas. No one is assigned while the variable is not set.
          assignees: ${{ vars.[[ .AssigneesVar ]] }}
      # steps.updater.outputs.opened holds the pull requests opened by this
      # run, one URL per line, and is empty when there is none.
[[- with .Notifier ]]

      # notifier announces what updater did, after it: nothing about the
      # announcements keeps updater from running.
      - name: Announce the pull requests opened
        if: ${{ steps.updater.outputs.opened != '' }}
        # The pull requests are open: an announcement that did not get
        # through, or a secret that is not set, does not make the run a
        # failure. The step still shows as failed in the run.
        continue-on-error: true
        uses: [[ .Action ]]@[[ .SHA ]] # [[ .Tag ]]
        with:
          version: [[ .Tag ]]
          channels: discord
          discord-webhook-url: ${{ secrets.[[ .DiscordWebhookSecret ]] }}
          status: info
          title: Dependency updates for ${{ github.repository }}
          message: ${{ steps.updater.outputs.opened }}
      - name: Announce a failure
        if: ${{ failure() }}
        uses: [[ .Action ]]@[[ .SHA ]] # [[ .Tag ]]
        with:
          version: [[ .Tag ]]
          channels: discord
          discord-webhook-url: ${{ secrets.[[ .DiscordWebhookSecret ]] }}
          status: failure
          title: updater failed in ${{ github.repository }}
          url: ${{ github.server_url }}/${{ github.repository }}/actions/runs/${{ github.run_id }}
[[- end ]]
`))

// Render returns the content of the workflow.
func Render(options Options) ([]byte, error) {
	var out bytes.Buffer
	if err := workflowTemplate.Execute(&out, options); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
