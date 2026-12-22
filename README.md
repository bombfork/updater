# updater

A CLI and companion GitHub Action to automate dependency updates of a project on GitHub.

Sibling of [bombfork/releaser](https://github.com/bombfork/releaser), with the same shape: a configuration file in the consumer repository, a single-binary CLI (`updater`), and a workflow that runs the CLI.

> Early stage: compatible updates of Go modules, each proposed in a pull request. Major updates, configuration, other packagers and the GitHub Action are not there yet.

## Usage

```bash
updater detect          # list the packager instances found in the repository
updater update          # apply compatible updates to the working tree, print the commit messages
updater run             # apply compatible updates and maintain one pull request per instance
updater run --dry-run   # same, without writing to GitHub
```

An instance is one place where a packager manages dependencies, such as a Go module. Each instance gets its own pull request, on the branch `updater/<packager>[/<workspace>]/compatible`, with a single commit that lists what changed:

```
deps(go/tools): bump go deps

- github.com/google/uuid v1.3.0 -> v1.6.0

Indirect:

- golang.org/x/sys v0.30.0 -> v0.31.0
```

On each run, `updater run`:

- opens the pull request when there are updates and none is open,
- rebuilds its branch when the updates or the base commit changed,
- closes it and removes the branch when nothing is left to update,
- leaves it alone when someone else pushed commits to the branch, until the pull request is closed.

In GitHub Actions, the run is also reported in the job summary: one line per instance with its pull request, and in a dry run the commit messages that would be used.

### Credentials

`updater run` creates its commits through the GitHub API as a GitHub App, so that GitHub signs them. It reads the app credentials from `GH_TKN_APP_ID`, `GH_TKN_APP_INST_ID` and `GH_TKN_APP_PRIVATE_KEY`. The app needs write access to contents and pull requests.

`updater run --dry-run` only reads, and works with any token in `GH_TOKEN`:

```bash
GH_TOKEN=$(gh auth token) updater run --dry-run
```

### Working tree

`updater run` needs a clean working tree: it applies the updates there, one instance at a time, and puts the tree back to the checked out commit after each. `updater update` leaves the updates in place and touches nothing else.

All commands take `--repo-root` (default `.`). The design is described in [docs/design](docs/design/README.md).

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
