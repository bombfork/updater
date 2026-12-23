# 0005 — Configuration

## Decision

The configuration file is `.github/updater.yaml`, next to releaser's
`.github/releaser.yaml`. It lists the packager instances updater manages,
each under its scope, the name it has in commits and branches:

```yaml
instances:
  go:
    pin:
      - go
      - github.com/example/frozen
    no_major:
      - github.com/google/go-github
  go/tools:
    disabled: true
  mise:
    post_update: mise run generate
  actions: {}
```

| Key | Effect |
|---|---|
| `disabled: true` | updater leaves the instance alone |
| `pin` | dependencies that are never updated |
| `no_major` | dependencies for which no major pull request is opened |
| `post_update` | command that replaces what the packager runs after an update |

Keys updater does not know are errors. A typo in `disabled` or `pin` must
not let an update go ahead.

## Which instances are updated

- **No configuration file**: every instance updater detects is updated. A
  repository can start using updater without writing anything.
- **With a configuration file**: only the instances it lists. An instance
  that is detected and not listed is left alone until it is added.

The second rule is what keeps the behaviour explicit: the file says what
updater handles, and a disabled instance stays disabled because it is
recorded as such, not because detection missed it. A new Go module in a
subdirectory, or a `mise.lock` committed later, does not start getting pull
requests by surprise.

## How the file is written

- `updater init` creates it from the instances found, or adds to an existing
  file the ones it does not list.
- When a run finds instances the file does not list, updater proposes to add
  them in a pull request of its own (see 0003), on the branch
  `updater/configuration`. Its commit is `chore(updater): manage new packager
  instances`: nothing the repository ships changes, so it is not a `deps`
  commit and does not trigger a release.

In both cases the rest of the file is kept, comments included.

## Pins

A pinned dependency is frozen: updater does not update it at all, neither in
the compatible pull request nor through a major pull request. Names are the
ones updates are reported under.

Packagers hold pins back in their own way:

| Packager | How |
|---|---|
| Go | the go command cannot hold a module back during `go get -u`, so pinned modules are put back afterwards with one `go get` at their previous versions, which also takes back whatever needed a newer one |
| Cargo | `cargo update` is given the crates to update, without the pinned ones. A crate present at several versions is pinned by its name, all versions at once |
| mise | `mise lock --bump` is given the tools to bump, without the pinned ones |
| GitHub Actions | pinned actions are skipped |

Platform requirements can be pinned like dependencies. Pinning `go` in a Go
module is how a raise of the `go` line is refused (see 0002): dependencies
then move to the newest versions that still accept that Go version.

A pin is not needed to keep the `go` line low. Without one, the line only
rises when an updated dependency requires it, to exactly what that
dependency requires, and the raise is reported. It never follows the Go
installed or the `toolchain` line.

A pin holds back more than what it names, and silently: the modules that
would need a newer version of a pinned one stay behind too, and nothing
lists the versions that were not taken. A repository with pins can fall
behind, security fixes included, while its pull requests look complete.

Whatever the packager did, an update in which a pinned dependency moved is
refused.

That happens when something that is not pinned requires the new version of
a pinned dependency, and the packager follows. Crates released together
are the usual case: `serde` requires `serde_core` at its exact version, so
pinning one of them takes pinning the others. The error says which
dependency moved.

## Refused majors

`no_major` stops major pull requests for a dependency, whatever the major.
Compatible updates still apply. It is what a major pull request points to in
its description (see 0003): the way to refuse a major for good.

Dependencies are named as in the major pull request: without version, so
`github.com/google/go-github` and not `.../v86`. A pinned dependency gets no
major either.

Majors that exist but are refused this way will be surfaced by another
means, which is deliberately not designed yet.

## Post-update command

The packager's own command is the default: `go mod tidy` for Go. `post_update`
replaces it. It is run by `sh -c` in the directory of the instance, and the
second snapshot is taken after it (see 0002).

## Open

- Instances that are listed and no longer detected stay in the file.
  Removing them could be part of updater's own pull request.
- Settings that apply to every instance, or to updater as a whole (labels
  on pull requests, for example), have no place in the file yet.
