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
  actions:
    minimum_age: 1d
    no_minimum_age:
      - bombfork/*
```

| Key | Effect |
|---|---|
| `disabled: true` | updater leaves the instance alone |
| `pin` | dependencies that are never updated |
| `no_major` | dependencies for which no major pull request is opened |
| `post_update` | command that replaces what the packager runs after an update |
| `minimum_age` | how long a version must have been released before updater moves to it: `1d`, `36h` |
| `no_minimum_age` | dependencies `minimum_age` does not apply to, as names or patterns such as `owner/*` |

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

## Minimum age

`minimum_age` delays updates: updater only moves to a version that has been
out for that long. A bad release, broken or pushed by someone who took over
a project, is mostly found and withdrawn in its first hours or days, and a
repository that waits does not take it.

The setting describes a state of the world, not a filter on pull requests:
the packager works as if nothing had been released in the last
`minimum_age`. So a version too young is passed over for the newest one that
is old enough, rather than blocking the update, and a major is proposed once
it has a version old enough. What the repository already uses is never taken
back, even if it is younger than the minimum.

`no_minimum_age` lists the dependencies that are not held back, as names or
`path.Match` patterns such as `owner/*`. It serves two needs: the projects of
the same organisation, whose releases are trusted the moment they are out,
and the urgent fix, for which the dependency is listed for the time of one
run. There is no command line flag to skip the delay: what a run did has to
be readable from the repository.

The age is a number of days or hours, `1d` or `36h`. Other units have no use
here.

The setting belongs to every packager. Nothing in it is about actions: an
instance sets an age, and lists dependencies by the name they are reported
under, as `pin` and `no_major` do. What it means is the same everywhere, and
is what a packager has to honour (see 0002).

Only the GitHub Actions packager applies it so far. Until the others do,
`minimum_age` on one of their instances is an error. Ignoring it would be
worse: the file would promise a delay that is not applied. For the same
reason there is no setting for the whole file yet: it would have to skip the
packagers that cannot apply it. Once they all can, a `minimum_age` at the top
of the file becomes the default of every instance, which an instance
overrides with its own value, `0d` to have none; the keys of an instance
stay as they are.

## Post-update command

The packager's own command is the default: `go mod tidy` for Go. `post_update`
replaces it. It is run by `sh -c` in the directory of the instance, and the
second snapshot is taken after it (see 0002).

## Open

- `minimum_age` for Go, Cargo, mise and generated workflows: how each
  would apply it is sketched in 0002. The default for the whole file comes
  with the last of them.
- Versions held back are not reported. A run says nothing about a newer
  version it passed over.

- Instances that are listed and no longer detected stay in the file.
  Removing them could be part of updater's own pull request.
- Settings that apply to every instance, or to updater as a whole (labels
  on pull requests, for example), have no place in the file yet.
