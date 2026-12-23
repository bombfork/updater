# 0001 — Product scope

## Decision

updater keeps the dependencies of a repository up to date by opening pull
requests. It has the same shape as
[releaser](https://github.com/bombfork/releaser):

- a configuration file in the consumer repository,
- a single-binary Go CLI,
- a composite GitHub Action that downloads the released binary and runs it,
- a scheduled workflow in the consumer repository that calls the action.

It replaces the per-repository `bump-deps` workflows, which run a project
task and hand the result to `peter-evans/create-pull-request` as one commit.

## Why

- The `bump-deps` workflows are near-identical copies in each repository.
- Their single "upgrade all dependencies at once" commit reaches the
  changelog as one line that says nothing about what changed.

## Constraints

- **updater opens the pull requests itself**, authenticated as a GitHub App,
  with commits created through the GitHub API so that they are signed. It
  does not depend on a third-party pull request action.
- **Notifications stay in the consumer workflow.** updater reports what it
  did (action outputs); the workflow decides what to announce and where.
- **The workflow belongs to the consumer.** `updater generate` writes it
  once, as a starting point: schedule, manual trigger, a run when a
  dependency update lands on the default branch, pinned actions. It is not
  a generated file to leave alone, unlike releaser's. Two reasons: the
  steps that announce what updater did are the consumer's (previous
  point), and a file that is not marked as generated gets its pins, the
  updater action among them, kept up to date by the actions packager.
- **Packagers do the updating.** updater never resolves versions or edits
  lock files on its own when a packager can do it (see 0002).

## Order of delivery

1. Go modules and Cargo, the two packagers of the current consumers
   (gh-token-go, syld). Both done.
2. mise tools and pinned GitHub Actions in workflows (both done).
