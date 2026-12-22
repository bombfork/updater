# 0004 — Commits and changelog

## Decision

Dependency updates are committed with the `deps` type and the packager as
scope, one commit per packager. The subject stays generic and the body lists
what changed, direct dependencies first, transitive ones in a separate list:

```
deps(go): bump go deps

- github.com/spf13/cobra 1.9.1 -> 1.10.0

Indirect:

- golang.org/x/sys 0.30.0 -> 0.31.0
```

A major update is a commit of its own, in its own pull request (see 0003):

```
deps(go): bump github.com/google/go-github to v69
```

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
