# updater

A CLI and companion GitHub Action to automate dependency updates of a project on GitHub.

Sibling of [bombfork/releaser](https://github.com/bombfork/releaser), with the same shape: a configuration file in the consumer repository, a single-binary CLI (`updater`), and a workflow that runs the CLI.

> Early bootstrap: the CLI has no subcommands yet.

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
