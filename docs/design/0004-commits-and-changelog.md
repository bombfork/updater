# 0004 — Commits and changelog

## Decision

Dependency updates are committed with the `deps` type, or `ci` when they
only concern the CI of the repository, one commit per packager instance
(see 0003). The scope names the instance:
`<packager>/<workspace>`.

```
deps(go/tools): bump go deps

- github.com/spf13/cobra 1.9.1 -> 1.10.0

Indirect:

- golang.org/x/sys 0.30.0 -> 0.31.0
```

The subject stays generic and the body lists what changed, direct
dependencies first, transitive ones in a separate list.

A major update is a commit of its own, in its own pull request. Its
subject names the dependency without version and the major it moves to; its
body lists the changes like any other:

```
deps(go/tools): bump github.com/google/go-github to v93

- go 1.21 -> 1.26.0
- github.com/google/go-github/v60 v60.0.0 (removed)
- github.com/google/go-github/v93 v93.0.0 (added)
```

In Go the old and the new major are two modules, hence a removal and an
addition.

## Type

The type is `deps`, or `ci` when only the CI of the repository uses
everything that changed:

- an action pinned in files under `.github/` only; one pinned in an
  `action.yml` at the root is part of what the repository ships, and makes
  the whole commit `deps`;
- a workflow written by a generator.

```
ci(actions): bump actions deps

- actions/checkout v7.0.0 1111111 -> v7.1.0 2222222
```

With `deps` for these, consumers that release on `deps` published versions
in which nothing had changed for their users. For bombfork's own tools,
which run in each other's workflows, each of those releases caused the next
ones.

The packager says it, dependency by dependency, in its snapshot (`CI`). A
repository that ships reusable workflows, or actions under
`.github/actions`, does not get a release for the pins inside them.


- The first segment is the packager, the rest is the workspace:
  `deps(go/tools/gen)` is the Go module in `tools/gen`.
- The separator is `/` and not `:`. Commit validators restrict the
  characters of a scope, and the one used here (hk) rejects `:`; a format
  that consumers' checks refuse would block every pull request updater
  opens.

## Why

- The body carries the detail that the old single-commit pull requests lost.
- Both lists are kept: transitive updates are part of what ships and can
  carry security fixes, but they are numerous and must not drown the direct
  ones.
- A dedicated type lets releaser treat dependency updates as their own
  category, both for the version bump and for the release notes.

## Rules

- **No breaking marker.** A major update of a dependency is not a breaking
  change of the consumer. `deps(go)!:` would make releaser cut a major
  release of the consumer.
- **The body is generated from the snapshots** (see 0002), so it describes
  the real result of the update.

## What consumers need

- **A release for `deps` commits.** releaser gives `deps` no bump by
  default. A consumer that wants dependency updates released maps the type
  in its releaser configuration:

  ```yaml
  commit:
    conventions:
      deps: patch
  ```

- **`deps` accepted by commit checks.** The standard Conventional Commits
  type list does not include it. Repositories that validate commit messages
  have to allow it, as this one does in `scripts/check-commit-message.sh`.

## Depends on

releaser renders only commit subjects in release notes, so the body is not
visible in the changelog yet. Tracked in
[bombfork/releaser#57](https://github.com/bombfork/releaser/issues/57).

## Open

- Exact body format, which has to match what releaser ends up rendering.
- Commit type and subject for the pull request about updater itself.
- The scope of an instance at the repository root. The code uses the
  packager alone, `deps(go)`; an explicit name has not been ruled out.
