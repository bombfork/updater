# updater

A CLI and companion GitHub Action to automate dependency updates of a project on GitHub.

Sibling of [bombfork/releaser](https://github.com/bombfork/releaser), with the same shape: a configuration file in the consumer repository, a single-binary CLI (`updater`), and a workflow that runs the CLI.

> Early stage: compatible updates of Go modules, Rust crates, mise tools and pinned GitHub Actions, each proposed in a pull request. Major updates get a pull request per dependency. Other packagers are not there yet.

## Usage

```bash
updater generate        # write the workflow that runs updater in the repository
updater init            # write .github/updater.yaml for the instances found
updater detect          # list the packager instances found and how they are treated
updater majors          # list the major updates available
updater update          # apply compatible updates to the working tree, print the commit messages
updater update --major <dependency>   # apply one major update to the working tree instead
updater run             # apply compatible updates and maintain one pull request per instance
updater run --dry-run   # same, without writing to GitHub
```

An instance is one place where a packager manages dependencies: a Go module, or the tools of a `mise.lock`. Each instance gets its own pull request, on the branch `updater/<packager>[/<workspace>]/compatible`, with a single commit that lists what changed:

```
deps(go/tools): bump go deps

- github.com/google/uuid v1.3.0 -> v1.6.0

Indirect:

- golang.org/x/sys v0.30.0 -> v0.31.0
```

### Packagers

| Packager | Instance | Compatible update |
|---|---|---|
| Go modules | a `go.mod` file | `go get -u -t ./...`, and the `toolchain` line moved to the latest Go release when there is one |
| Cargo | a `Cargo.lock` file next to its `Cargo.toml` | `cargo update`: the lock file moves within what `Cargo.toml` accepts |
| mise | a `mise.lock` file | `mise lock --bump`: tools asked as `latest` or as a prefix move, exact versions stay |
| GitHub Actions | the workflows and composite actions of the repository | each pinned action moves to the newest tag of its major; a commit pinned for a moving tag (`# v6`) moves to where the tag points now |

mise tools are only managed when a `mise.lock` is committed (create it with `mise lock`), and crates when a `Cargo.lock` is. Without a lock file the versions in use are not written in the repository, so there is nothing to update.

Pinned actions keep their form: `owner/action@<commit> # v1.2.3` stays a commit with its tag in the comment. A `version` input holding the same tag, as the updater and releaser actions take, follows. That covers updater's own pin: once a repository uses the action, updater proposes its own upgrades. Branch references, commits without a version comment and generated files ("Do not edit by hand") are left alone.

A change of the `go` line of `go.mod`, the minimum Go version of a module, is reported at the top of the commit message when a dependency causes it.

### Major updates

A newer major is outside the compatible range, so it is proposed on its own: one pull request per dependency, on `updater/<scope>/major/<dependency>`, straight to the newest major.

```
deps(go): bump github.com/google/go-github to v93

- github.com/google/go-github/v86 v86.0.0 (removed)
- github.com/google/go-github/v93 v93.0.0 (added)
```

| Packager | What updater does |
|---|---|
| Go modules | requires the new module path and rewrites the imports to it |
| GitHub Actions | moves every pin of the action to the new major, keeping its form |
| Cargo | raises the requirement in `Cargo.toml` and updates the lock file, with `cargo upgrade` from [cargo-edit](https://github.com/killercup/cargo-edit), which must be installed where updater runs: without it the run fails and says so. For a `0.x` crate, the next minor is a major |
| mise | no major updates |

updater does the mechanical part. If the new major changed its API, the pull request is opened anyway and its checks fail: that is the signal that someone has to finish it, by pushing to the branch. updater then leaves the pull request alone.

- Closing a major pull request does not refuse it: it is opened again on the next run. Its description gives the `no_major` lines to add to the configuration to refuse it for good.
- A major that cannot be applied at all, because a package the repository imports is gone for instance, gets no pull request. The run fails and names it, after the others have been proposed.

### Configuration

Without configuration, updater updates every instance it finds. A `.github/updater.yaml` narrows and tunes that. Instances are named by their scope, as in commits and branches:

```yaml
instances:
  go:
    pin:                 # never updated
      - go               # the go line of go.mod: refuses a raise of the minimum Go version
      - github.com/example/frozen
  go/tools:
    disabled: true       # left alone
  mise:
    post_update: mise run generate   # replaces what the packager runs after an update
  actions: {}
```

- `updater init` writes the file from what it finds, or adds the instances an existing file does not list.
- With a file, an instance that is not listed is left alone. `updater run` proposes to add it, in a pull request of its own on the branch `updater/configuration`.
- A pinned dependency is frozen. For Go, the other modules then move to the newest versions compatible with the pins. An update that would still move a pinned dependency is refused, with its name: something else requires its new version, and has to be pinned too. Crates released together (`serde`, `serde_core`, `serde_derive`) are the usual case. Nothing lists what a pin held back, so pins can hide available updates: use them for a reason, not by default.
- No pin is needed to keep the `go` line of `go.mod` low: it only rises when an updated dependency requires it, to what that dependency requires, and the pull request says so.
- `no_major: [name, ...]` stops major pull requests for those dependencies; compatible updates still apply.
- Unknown keys are errors.

`updater detect` shows how each instance is treated: `managed`, `disabled` or `not in the configuration`.

### Pull requests

On each run, `updater run`:

- opens the pull request when there are updates and none is open,
- rebuilds its branch when the updates or the base commit changed,
- closes it and removes the branch when nothing is left to update,
- leaves it alone when someone else pushed commits to the branch, until the pull request is closed.

In GitHub Actions, the run is also reported in the job summary: one line per instance with its pull request, and in a dry run the commit messages that would be used.

### Credentials

`updater run` creates its commits through the GitHub API as a GitHub App, so that GitHub signs them. It reads the app credentials from `GH_TKN_APP_ID`, `GH_TKN_APP_INST_ID` and `GH_TKN_APP_PRIVATE_KEY`. The app needs write access to contents and pull requests, and to workflows for the pull requests that update pinned actions.

`updater run --dry-run` only reads, and works with any token in `GH_TOKEN`:

```bash
GH_TOKEN=$(gh auth token) updater run --dry-run
```

### Working tree

`updater run` needs a clean working tree: it applies the updates there, one instance at a time, and puts the tree back to the checked out commit after each. `updater update` leaves the updates in place and touches nothing else.

All commands take `--repo-root` (default `.`). The design is described in [docs/design](docs/design/README.md).

## GitHub Action

`updater generate` writes the workflow below into `.github/workflows/updater.yml`, with every action pinned to a commit and the updater action pinned to the release that wrote it:

```bash
updater generate \
  --app-id-var MAINTENANCE_APP_ID \
  --app-installation-id-var MAINTENANCE_APP_INST_ID \
  --app-private-key-secret MAINTENANCE_APP_PEM
```

It sets up mise when the repository has a mise configuration, Go when it only has Go modules. `--cron` and `--branch` change the schedule and the default branch; `--force` replaces an existing file.

The file is a starting point that belongs to the repository: add steps after the action, to announce the pull requests opened for instance. It is not marked as generated, so updater keeps its pinned actions up to date like those of any workflow, its own included.

The action downloads the released `updater` binary and runs `updater run`. It does not install the packagers: set up what your repository uses (here, Go) before it. mise only has to be installed, not its tools. A repository with Rust crates also needs cargo-edit, which the major updates of crates use.

```yaml
name: updater

on:
  workflow_dispatch:
  schedule:
    - cron: '0 0 * * 6'
  # Optional, see "Keeping pull requests mergeable" below.
  push:
    branches: ["main"]

permissions:
  contents: read

jobs:
  update:
    if: >-
      ${{ github.event_name != 'push' ||
          contains(toJSON(github.event.commits.*.message), '"deps(') }}
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6
      - uses: actions/setup-go@v6
        with:
          go-version: stable
      - uses: bombfork/updater@v0.3.0
        id: updater
        with:
          app-id: ${{ vars.MAINTENANCE_APP_ID }}
          app-installation-id: ${{ vars.MAINTENANCE_APP_INST_ID }}
          app-private-key: ${{ secrets.MAINTENANCE_APP_PEM }}
      - name: Announce new pull requests
        if: steps.updater.outputs.opened != ''
        env:
          OPENED: ${{ steps.updater.outputs.opened }}
        run: echo "${OPENED}"
```

The workflow token needs no write permission: updater authenticates as the GitHub App.

### Keeping pull requests mergeable

When the default branch requires pull requests to be up to date, merging one updater pull request leaves the others behind. Do not update them by hand: a commit from someone else on the branch, such as the merge commit of "Update branch", makes updater leave the pull request alone. Run updater instead, it rebuilds them.

The `push` trigger of the example does that by itself. A push trigger cannot filter on commit messages, so the job has a condition: it runs when one of the pushed commits starts with `deps(`, and is skipped on every other push. With squash merging, the commit on the default branch takes the title of the pull request, which starts with `deps(` as well.

| Input | Default | |
|---|---|---|
| `app-id`, `app-installation-id`, `app-private-key` | required | GitHub App credentials |
| `version` | the tag in `uses:` | Release to run. Required when `uses:` pins the action to a commit SHA: `uses: bombfork/updater@<sha>` with `version: v0.3.0` |
| `dry-run` | `false` | `true` to write nothing to GitHub |
| `working-directory` | the workspace | Root of the repository to update |
| `github-token` | the workflow token | Given to the packagers as `GITHUB_TOKEN`; mise queries GitHub to find new versions. updater itself does not use it |

| Output | |
|---|---|
| `opened` | URLs of the pull requests opened by this run, one per line; empty when none |
| `pull-requests` | URLs of all the pull requests updater left open, one per line |
| `results` | JSON array, one object per instance: `scope`, `action`, `changes`, and `number` and `url` of its pull request |

## Development

```bash
mise run build     # build ./updater
mise run test      # run tests
mise run lint      # golangci-lint
mise run check     # format, lint, build, test
mise run package   # cross-platform archives under dist/
```

## License

MIT
