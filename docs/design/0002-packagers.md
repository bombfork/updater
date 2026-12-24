# 0002 — Packagers

## Decision

A packager is whatever tool owns a set of dependencies in a repository: Go
modules, Cargo, later mise tools and pinned GitHub Actions. Handling
packagers is the core of updater: one implementation per packager behind a
common interface, and everything else (commits, pull requests,
configuration) is built on that interface.

updater relies on the packager's own commands to update manifests and lock
files. It does not reimplement version resolution.

## What a packager implementation provides

- **Detection**: is this packager used in the repository, and where.
- **Snapshot**: the current dependencies with their versions, and for each
  whether it is direct or transitive. The snapshot also holds the platform
  requirements of the instance, when the packager has them: the language or
  toolchain version it needs.
- **Compatible update**: move everything to the newest versions that stay in
  the compatible range.
- **Major listing**: the dependencies the instance requires itself for
  which a newer major exists.
- **Major update**: move one dependency to its newest major, in one step
  whatever the number of majors in between.
- **Post-update command**: what must run after an update for the repository
  to be consistent again (for example `go mod tidy`). The packager's own
  command is the default; the configuration can override it per packager.

## How updater learns what changed

updater takes a snapshot before and after the update and compares the two.
The snapshot comes from the packager's structured output (for example
`go list -m -json all`, `cargo metadata`), not from parsing lock files and
not from parsing the text an update command prints.

Why:

- It is the packager's own view of the dependency set, in a format meant for
  tools.
- It gives the direct / transitive distinction that the commit body needs
  (see 0004).
- updater does not have to follow lock file formats.
- The toolchain is required anyway to run the update.

Parsing files is kept for packagers that have no tool to ask, where the file
is the only source: pinned action SHAs in workflow files, tools in
`mise.toml`.

The second snapshot is taken after the post-update command, so that it
describes what the repository really ends up with.

## Platform requirements

Updating dependencies can raise the version of the language an instance
requires: in Go, a dependency that needs a newer Go raises the `go` line of
`go.mod`. For a library this is the change that matters most, since it is
imposed on everyone who uses it.

Platform requirements are therefore part of the snapshot, like
dependencies, and a change is reported the same way, at the top of the
list:

```
- go 1.21.0 -> 1.23.0
- golang.org/x/sys v0.30.0 -> v0.51.0
```

updater reports the raise, it does not prevent it. Refusing one is a matter
of pinning the dependency that causes it (see 0005).

## Updates a packager cannot do alone

Some updates need changes outside the packager's files. In Go, a new major
is a new module path (`github.com/google/go-github/v68` to `/v69`): if the
imports in the source are not rewritten, `go mod tidy` removes the new
version and the update silently disappears. go-github does this on most
releases, so for its users this is the ordinary update path.

Consequences:

- An update is only reported when the after snapshot shows it. What an
  update command claims to have done is not trusted.
- A packager implementation may have to change source files as part of an
  update (import paths in Go). This is part of the packager's job in
  updater, not a special case outside the interface.
- updater does the mechanical part only. If the new version also changes
  its API, the pull request is opened anyway and its failing checks are the
  signal that a human has to finish the work (see 0003).

## Go modules

The first packager, in `internal/packager/golang`. An instance is a module,
found by its `go.mod`; nested modules are instances of their own.
Directories the go command ignores (`vendor`, `testdata`, names starting
with `.` or `_`) are not searched.

| Step | Command |
|---|---|
| Snapshot | `go mod edit -json` for the `go` and `toolchain` lines, `go list -mod=mod -m -json all` for the modules |
| Compatible update | `go get toolchain@latest` if `go.mod` has a `toolchain` line, then `go get -u -t ./...` |
| Post-update | `go mod tidy`, then `go mod vendor` if the module vendors its dependencies |

The snapshot is the whole module graph, so the indirect list also holds
modules that `go.mod` does not name.

The `toolchain` line names the Go used to work on the module. It constrains
nobody who imports it, so keeping it on the latest release is a compatible
update. A module without that line does not get one. The `go` line is the
opposite: updater never raises it on its own, and reports it when a
dependency does (see "Platform requirements").

## Cargo

In `internal/packager/cargo`. An instance is a directory holding a
`Cargo.lock` next to its `Cargo.toml`: a workspace, or a package outside of
one. cargo writes one lock file per workspace, at its root, so the members
of a workspace are not instances of their own.

| Step | Command |
|---|---|
| Snapshot | `cargo metadata --format-version 1` |
| Compatible update | `cargo update` |
| Post-update | none |

As for mise, the lock file decides: a library that does not commit its
`Cargo.lock` has no version written in the repository, and `cargo update`
changes nothing else. `Cargo.toml` is never touched by a compatible update.

In the snapshot:

- A crate is direct when a package of the workspace depends on it. The
  packages of the workspace and those taken from a local path are not
  dependencies.
- One graph can hold several versions of a crate, one per line of
  compatible versions: the major, or the minor for `0.x`. Such a crate is
  one dependency per version. The newest keeps the name of the crate, which
  is what people mean by it; the others add their line, as in `syn (1)`. The
  name of the newest does not change when an older version comes or goes.

## mise

In `internal/packager/mise`. An instance is a directory holding a
`mise.lock` file.

| Step | Command |
|---|---|
| Snapshot | read from `mise.lock` |
| Compatible update | `mise lock --bump` |
| Post-update | none |

Why the lock file decides:

- Most tools are declared as `latest` or as a prefix (`1.7`). Without a
  lock file the version in use is written nowhere in the repository: every
  installation resolves it again, and an update has nothing to change.
- With a lock file, the version in use is recorded, mise installs exactly
  that, and a new version only arrives through a change to the file. That
  change is what updater proposes.
- Committing a `mise.lock` (created with `mise lock`) is therefore how a
  repository asks updater to manage its tools. A `mise.toml` alone is left
  alone.

`mise lock --bump` resolves again what `mise.toml` asks for and keeps exact
versions: `"latest"` and `"1.7"` move, `"2.18.0"` does not. It never changes
`mise.toml` and installs nothing, so the tools do not have to be installed
where updater runs. Moving a tool past what `mise.toml` asks for is a major
update.

The snapshot is read from the file because mise has no command that prints
the locked versions: `mise ls` reports what is installed on the machine.

mise queries GitHub to resolve versions and checksums. In GitHub Actions it
needs a token for that, which the action passes as `GITHUB_TOKEN`.

## Pinned GitHub Actions

In `internal/packager/actions`. The actions a repository references are one
instance, at the repository root: `uses:` lines in `.github/workflows`, in
`.github/actions/*/action.yml` and in a root `action.yml`.

No tool manages these pins, so this is the packager where updater reads and
rewrites the files itself, line by line to keep their formatting, and asks
GitHub for the tags of each action.

| Reference | Compatible update |
|---|---|
| `owner/action@<commit> # v5.6.2` | the newest tag of the same major, with its commit; the comment follows |
| `owner/action@<commit> # v6` | the commit `v6` now points at: maintainers move such tags at each release |
| `owner/action@v1.2.0` | the newest tag of the same major, as `owner/action@<commit> # v1.3.0` |
| `owner/action@v6` | the commit `v6` points at, as `owner/action@<commit> # v6` |
| a branch, or a commit without a version in a comment | nothing: updater cannot tell what it stands for |

A commit is part of the version in the snapshot (`v6 de0fac2`), since a pin
on a moving tag changes without changing tag.

Every reference updater follows ends up pinned to a commit. A tag can be
moved, to a commit its maintainers never reviewed if their repository is
compromised, and a workflow that references the tag runs whatever it points
at. A commit cannot change. The tag goes to a comment, in front of the one
the line may already have, which is also where updater reads it back.
Pinning is not optional and has no setting: an action that has to stay
referenced by tag is listed under `pin`, which keeps updater away from it.

With a minimum age (see "Minimum age" below), the packager works from the
tags as they were before the releases too recent to be trusted:

- a version too young is left out, and the newest one old enough is chosen;
- a moving tag that was moved too recently counts as pointing at the newest
  version of its line that is old enough, which is where it was before. A
  pin on `v6` then stays `# v6`, in compatible and in major updates;
- a pin is never taken back: when the version it is on is newer than what is
  old enough, it stays.

The age of a tag is the publication date of the GitHub release of a tag
that points at the same commit, the latest when there are several: a moving
tag has no release, and shares its commit with the version it was moved
for. Without release, it is the date of the commit, a weaker source: the
author of a commit writes its date, and a commit can be tagged long after
it was made. Releases are read once per repository, the hundred newest, and
only the tags a pin could move to are looked at.

Neither date is proof. Someone who controls the repository of an action can
publish a release in the past or tag an old-looking commit. Against that,
the protection is the pin on a commit; the minimum age covers the release
that is withdrawn or fixed shortly after it is out.

One case breaks: an action that reads its own version from the reference,
to download the matching release. Pinned to a commit it no longer knows
which one. bombfork/updater and bombfork/releaser are such actions and take
the version as an input instead, which the next rule keeps in step.

Two more rules:

- **The `version` input follows the action.** An action that downloads the
  release of its own project cannot know which one when it is pinned to a
  commit, so it takes the tag as an input: bombfork/releaser and
  bombfork/updater do. A `version` input of the same step that holds the old
  tag is moved to the new one. This is how updater keeps its own pin up to
  date in the repositories that use it, with no special case.
- **Generated files are left alone.** A file whose first lines say
  "Do not edit by hand" belongs to the tool that writes it, as the workflow
  of releaser does. Keeping those up to date is the job of the packager for
  generated workflows, below.

Changing workflow files through the API requires the `workflows` permission
on the GitHub App, in addition to contents and pull requests.

## Generated workflows

In `internal/packager/generated`. Some workflows are written by a tool and
say so: the release workflow of `releaser generate` starts with "Generated
by bombfork releaser. Do not edit by hand". The actions packager leaves
such files alone, and rightly: the pin of the generator has two halves that
must match, and a new version can change the rest of the file. The only safe
update is to run the new version's generator again.

The tool cannot do it for itself. In a repository, the binary that runs is
the pinned, older one, and it cannot write the workflow of a newer version.

| | |
|---|---|
| Instance | the repository, when a workflow carries the marker of a known generator. Each generator is a packager of its own, named after it: `releaser` |
| Snapshot | the generator, at the version the workflow pins: `bombfork/releaser v0.15.0`. Read from the `uses:` line, the same way the actions packager reads pins |
| Compatible update | when the generator has a newer release on the same major, `mise x github:bombfork/releaser@<version> -- releaser generate` |
| Post-update | none |

Why mise runs the generator: it downloads the release, checks it and puts
it in PATH for one command, which updater would otherwise have to do
itself. mise is therefore required where updater runs on a repository with
such a workflow; without it the update fails and says so.

The generator runs without the credentials of updater in its environment.
It writes files and has no use for them.

Generators are listed in the code, with their marker, the action they pin,
and how to run them. The workflow written by `updater generate` is not one
of them: it belongs to the repository (see 0001) and its pins are ordinary
ones.

## Major updates

Major listing and major update are a separate, optional part of the
interface (`packager.MajorUpdater`): a packager without them simply has no
major pull requests.

| Packager | A major is | Listing | Update |
|---|---|---|---|
| Go | a new module path: `example.com/mod/v2`, `gopkg.in/yaml.v3` | for each module `go.mod` requires directly, ask for the following paths with `go list -m <path>@latest` until one does not exist | `go get <new path>@latest`, then rewrite the imports of the module's Go files to the new path |
| Cargo | a version on another line: another major, or another minor for `0.x` | for each crate the workspace depends on and takes from crates.io, compare the locked version with the newest one in the crates.io sparse index | `cargo upgrade --incompatible allow --package <crate>`, from cargo-edit |
| GitHub Actions | a tag of a higher major | compare the oldest major an action is pinned to with its newest tag | every reference to the action on an older major moves, pinned to a commit; one on `v6` goes to `v7`, a full version to the newest of the new major; the `version` input follows |

A dependency is named without its version in a major: `github.com/google/go-github`,
not `.../v86`. That name is the one in the commit subject, in the branch
and under `pin` or `no_major` in the configuration.

The import rewrite of Go is the case described in "Updates a packager
cannot do alone". Imports are found with the Go parser, so a path in a
string or a comment is not touched, and the files of nested modules and of
`vendor` are left alone.

For Cargo, listing and updating use different tools on purpose. Stable
cargo has no command that lists newer incompatible versions for tools
(`cargo update --breaking` is unstable), while `cargo metadata` and the
crates.io index are both structured. The update, on the other hand, has to
rewrite a requirement that can be written in a member, in the workspace, for
a target or among the development dependencies: cargo-edit knows all of
them.

cargo-edit is therefore required wherever updater runs on a repository with
a Cargo instance. Without it the run fails and says what to install. The
alternative, listing no major, would let a repository miss all of them
without a sign, which is the same reason a major that cannot be applied
fails the run (see 0003).

A major is something released. Pre-releases are left out everywhere, and
for Go that takes a check: for a module path that only has pre-releases,
the go command resolves `latest` to the newest of them, which would
otherwise make an unreleased `v6` look like a major to move to.

updater goes straight to the newest major. One pull request per major in
between would mean many pull requests for a dependency that is far behind,
none of which is the one to merge.

## Minimum age

A minimum age (see 0005) is a setting of every packager, applied through one
optional capability of the model: a packager is given the age and the
patterns of the dependencies it does not apply to, and returns itself set up
that way. Detection, snapshots, updates and majors are then asked as usual,
so nothing else in updater knows about ages.

What it means does not depend on the packager:

- the packager works as if nothing had been released in the last
  `minimum_age`. A version too young is passed over for the newest one old
  enough, it does not block the update; a major is proposed once it has a
  version old enough;
- a dependency is never taken back to an older version because the one in
  use is young;
- exemptions match the names dependencies are reported under;
- when the age of a version cannot be told, the run fails. Guessing either
  way would break the promise or stall updates silently.

A packager that does not have the capability yet refuses the setting.

Where each packager finds the age, and how it would hold versions back:

| Packager | Age of a version | Holding back | State |
|---|---|---|---|
| GitHub Actions | publication of the GitHub release, else date of the commit | updater chooses the tags itself, so it chooses among the old enough ones (see "Pinned GitHub Actions") | done |
| Go | `Time` of the version in `go list -m -json`, as the module proxy reports it | after `go get -u`, the modules that landed on a version too young are put back on the newest old enough one, the way pinned modules are put back | to do |
| Cargo | `pubtime` of the version in the crates.io index, which the packager already reads for majors | after `cargo update`, `cargo update --precise` for the crates that landed on a version too young | to do |
| mise | mise knows it | `mise lock --bump --minimum-release-age`, with one invocation for the exempt tools and one for the others | to do |
| Generated workflows | publication of the release of the generator, read like an action's | the generator version is chosen among the old enough ones | to do |

For Go and Cargo, a version put back can require putting others back with
it, as pins do; what cannot be reconciled fails the run with the names.
Indirect dependencies are held back like direct ones: the risk is the same.

## Open

- Cargo majors only look at crates.io. A crate from another registry or
  from git is never proposed.
- Generated workflows have no major updates: a generator that moves to a
  new major is not proposed.
- mise has no major updates. Moving a tool past what `mise.toml` asks for
  rewrites `mise.toml`, and an exact version there can be tied to another
  file, as hk's is to `hk.pkl`.
- Go: modules that are part of a `go.work` workspace are handled one by one,
  which has not been tried on a real workspace.
- How majors are discovered for each packager. Cargo can report newer
  incompatible versions; Go needs to query for the next module path.
- Whether a dependency whose update did not survive the post-update command
  is mentioned somewhere (pull request description) or dropped silently.
