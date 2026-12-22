# updater

A CLI and companion GitHub Action to automate dependency updates of a project on GitHub.

Sibling of [bombfork/releaser](https://github.com/bombfork/releaser), with the same shape: a configuration file in the consumer repository, a single-binary CLI (`updater`), and a workflow that runs the CLI.

> Early stage: updates are applied to a local working tree only. Committing, pull requests, configuration and the GitHub Action are not there yet. Go modules are the only packager supported.

## Usage

```bash
updater detect   # list the packager instances found in the repository
updater update   # apply compatible updates and print the commit messages
```

`updater update` runs each packager's own update within the compatible range and prints, per instance, the commit message describing what changed:

```
==> go/tools: 1 changed

deps(go/tools): bump go deps

- github.com/google/uuid v1.3.0 -> v1.6.0
```

Both commands take `--repo-root` (default `.`). The design is described in [docs/design](docs/design/README.md).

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
