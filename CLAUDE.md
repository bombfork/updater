# CLAUDE.md

## Purpose

`updater` handles dependency updates for bombfork projects. It replaces the per-repository `bump-deps` workflows with one shared tool, the way `releaser` centralizes releases.

Target shape, mirroring [bombfork/releaser](https://github.com/bombfork/releaser) (local checkout: `../releaser`):

- a configuration file in each consumer repository,
- a single-binary Go CLI (`updater`),
- a composite GitHub Action that downloads the released binary and runs it,
- a workflow in consumer repositories that calls the action.

## Status

Bootstrap only: cobra root command, build/test/lint tooling, packaging script, releaser config. No subcommands, no config schema, no `action.yml`, no release workflow yet. The design is still open.

## What it replaces

`.github/workflows/bump-deps.yml` in `../gh-token-go` and `../syld`, near-identical copies:

- weekly cron + `workflow_dispatch`,
- run a project mise task (`bump-deps` in gh-token-go, `deps:update` in syld),
- `peter-evans/create-pull-request` on branch `bump-deps`, label `dependencies`, signed commits, authenticated with the maintenance GitHub App (`vars.MAINTENANCE_APP_ID`, `secrets.MAINTENANCE_APP_PEM`),
- one commit / PR titled `fix: upgrade all dependencies at once`,
- Discord notifications on PR creation and on failure.

Pain point: releaser picks the PR up as a single conventional commit, so changelogs only show one opaque "bump all dependencies at once" line, with no detail on what changed.

## Conventions

- Use `mise run <task>` (`build`, `test`, `lint`, `format`, `check`, `package`), not direct `go` invocations.
- Follow releaser's layout: `cmd/main.go`, `internal/cli` for cobra commands, one package per concern under `internal/`.
- Workflows pin every `uses:` to a commit SHA with the tag in a trailing comment.
- The version lives in `internal/cli/root.go` (`var Version`), bumped by releaser via `.github/releaser.yaml`.
