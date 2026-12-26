# 0003 — Update policy and pull requests

## Decision

The unit updater works on is the packager instance: one Go module, one
Cargo workspace, later one node workspace. A repository can hold several
instances of the same packager, and each is treated almost as a packager of
its own.

updater maintains these rolling pull requests:

| Pull request | How many | Content |
|---|---|---|
| Compatible updates | One per packager instance | Every update of that instance that stays in the compatible range, in a single commit |
| Major | One per dependency and packager instance | That dependency moved to its newest major |
| updater itself | One per repository | Adds to the configuration the packager instances that updater detects and the file does not list (see 0005), on the branch `updater/configuration`. The pinned version of the updater action is not part of it: it is an ordinary pin of the actions packager (see 0002) |

A repository with a Go module at its root, another in `tools/` and a Cargo
workspace gets three compatible pull requests.

Why:

- Compatible updates of one instance are grouped because they are expected
  to be safe and are reviewed as a batch.
- Instances are kept apart because they are separate dependency sets with
  separate lock files: one can be merged while another waits for a fix.
- Majors are separate because each one can need its own work and its own
  decision.

## Rolling pull requests

Each pull request lives on a fixed branch. On every run, updater works out
what to propose from the default branch, rebuilds the branch when that
differs from what it proposes, and updates the pull request, or opens it if
it does not exist. A pull request with nothing left to propose is
closed and its branch removed.

Branch names start with the commit scope of the instance and end with the
kind of pull request:

| Pull request | Branch |
|---|---|
| Compatible updates | `updater/<packager>[/<workspace>]/compatible` |
| Major | `updater/<packager>[/<workspace>]/major/<dependency>`, with the `/` of the dependency replaced by `-`: `updater/go/major/github.com-google-go-github` |

`updater/go/compatible` and `updater/go/tools/compatible` can exist side by
side. Putting the kind last is what allows it: git cannot hold a branch
whose name is a directory prefix of another, as `updater/go` and
`updater/go/tools` would be. A workspace directory named `compatible` or
`major` is the one case that still clashes.

The names above these branches are reserved. Git stores a name either as a
branch or as the start of other branches, so a branch named `updater`, or
`updater/go`, makes the creation of everything under it fail, and GitHub
answers with a 422 that gives no reason. A run therefore starts by looking
for a branch at each of those levels, for the instances it is about to
handle, and stops with its name when there is one: once, before anything is
written, in a dry run as well.

A branch is built as a single commit on top of the commit updater ran on.
It is left as it is when it already proposes the same changes: the same
files, with the same content, compared to where it left the default branch.
Otherwise a new commit replaces it.

The default branch moving is not a reason to rebuild. Every merged update
starts a run, and rebuilding every other pull request each time would run
their checks again for the same changes. A pull request left that way is
behind the default branch, which GitHub brings in with "Update branch" where
the repository requires it. When the default branch changed a file the pull
request writes, the content to propose differs and the branch is rebuilt. The commit is created through the GitHub API as the GitHub App
updater authenticates with, and GitHub signs it. updater never pushes with
git.

A pull request closed without merging, compatible or major, is opened again
on the next run as long as there is something to propose.

A run can be interrupted at any point, and a newer run is allowed to cancel
one in progress. Each run works out the whole state again from the base
branch, and every step can be repeated: a branch left without its pull
request gets one on the next run, a pull request that proposes something
outdated is rebuilt.

## Pull requests a human has touched

If a rolling branch has commits that updater did not create, updater leaves
the branch and its pull request alone. It adds a comment saying that it did
not update the pull request because of those commits, and that closing the
pull request hands it back to updater, which will open a fresh one on the
next run. The comment is posted once, not on every run.

Why: rebuilding the branch would destroy the fix someone pushed, typically
the manual part of a major update.

How updater tells: a commit is updater's when its author is the account that
opened the pull request and its committer is GitHub. Any other commit means
the branch has been modified.

Merge commits made by GitHub are the exception: they do not count. "Update
branch" adds one
to bring the default branch in, which changes nothing of what the pull
request proposes, and is needed to merge a pull request updater did not
rebuild.

| Commit made by | Author | Committer |
|---|---|---|
| updater, through the API | the app | GitHub |
| Someone, in the GitHub web interface | that person | GitHub |
| Someone, pushed with git | that person | that person |
| Someone amending updater's commit | the app | that person |

Why this rule:

- updater always opens the pull request, so the account that opened it is
  updater's identity. Nothing has to be configured.
- The committer alone is not enough: commits created through the API and
  commits made in the web interface are both committed by GitHub.
- The reference is the pull request, not the first commit of the branch,
  which someone can rewrite.
- The number of commits plays no part, so updater can put several commits
  on a branch.

The protection lasts as long as the pull request is open. Once it is
closed, the branch is updater's again, whatever commits it holds.

## Major pull requests closed without merging

A major pull request that is closed without being merged is opened again on
the next run, as long as the major is still available. Closing is not a way
to refuse a major.

The description of every major pull request says so, and gives the exact
configuration lines that stop updater from proposing majors for that
dependency (see 0005), ready to copy.

Why: a refusal recorded in the configuration is visible and reviewable. A
closed pull request is neither, and remembering it would need state that
updater does not otherwise keep.

## Majors that do not build

A major update that breaks the build is still opened. updater does the
mechanical part (see 0002) and the failing checks show that the rest needs a
human. Not opening it would hide that the major exists.

## Majors that cannot be applied

Some majors cannot even be applied: the new version dropped a package the
repository imports, and `go mod tidy` refuses to go on. There is no
consistent state to commit, so no pull request.

The run then fails, with an error that names the dependency and the reason.
A major without pull request that only showed in a summary would be easy to
miss, and these are the ones that need someone most. The other majors are
processed first, so the failure does not keep them from being proposed, and
the compatible pull requests are done before any major.

The ways out are to do the update by hand, or to list the dependency under
`no_major` (see 0005).

## Majors that are no longer proposed

When a major is merged, pinned or refused, the dependency is no longer
listed. updater closes the pull request left on its branch, as it does for
any rolling pull request with nothing left to propose. It finds them by
listing the branches under `updater/<scope>/major/`.

## Consumer repository rules

Consumers merge by rebase, so each commit of a pull request lands on the
default branch and has to pass the checks on its own. Each pull request
updater opens holds a single commit, so what the checks validate is exactly
what lands.

## Signatures

The commits of a pull request opened by updater are signed by GitHub for
the app and show as verified. That is the requirement.

Once merged by rebase they are not verified on the default branch any more:
a rebase merge rewrites each commit with the person merging as committer,
and GitHub does not sign the result, whether the merge is done from the web
interface, the API or the `gh` command. This is accepted. The alternatives
were given up:

- Squash merging keeps the default branch verified, but collapses the
  commits of pull requests that have several.
- A rebase done locally and signed by the person merging cannot be pushed
  to a branch that only takes pull requests.

## Assignees

A pull request can be assigned when updater opens it, so that it lands in
someone's list instead of waiting to be noticed. The logins are given to
`updater run` with `--assignees`, through the `assignees` input of the
action, which the generated workflow reads from a variable
(`UPDATER_ASSIGNEES`).

- A variable and not `.github/updater.yaml`: who looks at dependency
  updates is about the people around a repository, not about its
  dependencies, and is usually the same across an organization. One
  organization variable covers every repository, and a repository variable
  overrides it, without a commit in each.
- Only at opening. Afterwards the assignees belong to the repository:
  someone who unassigns themselves, or hands the pull request over, is not
  put back by the next run. The other side of it is that a pull request
  opened before the variable was set stays unassigned.
- Never a failure. GitHub silently leaves out an account that has no access
  to the repository, and the call itself can be refused. Either way the pull
  request is open: the run reports a warning next to it and goes on. Failing
  would stop the instances that come next, for a run that would pass the
  next time since the pull request would then exist.

## Open

- Labels on pull requests. The workflows being replaced set `dependencies`.
