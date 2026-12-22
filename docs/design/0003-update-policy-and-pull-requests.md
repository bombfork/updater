# 0003 — Update policy and pull requests

## Decision

updater maintains several rolling pull requests per repository:

| Pull request | Content |
|---|---|
| Compatible updates | Every update that stays in the compatible range, all packagers together, one commit per packager |
| One per major | A single dependency moved to its next major |
| updater itself | Changes to updater's own setup in the repository: configuration (a newly detected packager, see 0005) and the pinned updater version |

Compatible updates are grouped because they are expected to be safe and are
reviewed as a batch. Majors are separate because each one can need its own
work and its own decision.

## Rolling pull requests

Each pull request lives on a fixed branch. On every run, updater rebuilds
the branch from the default branch and updates the pull request, or opens
it if it does not exist. A pull request with nothing left to propose is
closed.

Proposed branch names: `updater/compatible`,
`updater/major/<packager>/<dependency>`, `updater/self`.

## Pull requests a human has touched

If a rolling branch has commits that updater did not create, updater leaves
the branch and its pull request alone. It adds a comment saying that it did
not update the pull request because of those commits, and that closing the
pull request hands it back to updater, which will open a fresh one on the
next run.

Why: rebuilding the branch would destroy the fix someone pushed, typically
the manual part of a major update.

How updater tells: the first commit of a rolling branch is always made by
updater, since updater creates the branch. Any later commit whose committer
differs from the committer of that first commit means the branch has been
modified. No identity has to be configured for the comparison.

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

## Consumer repository rules

Consumers merge by rebase, so each commit of a pull request lands on the
default branch and has to pass the checks on its own. One commit per
packager fits: packagers are independent of each other.

## Open

- The comment on a touched pull request: posted once, or refreshed on each
  run.
- A branch whose first commit was rewritten by a human (amend, rebase): its
  committer is no longer updater's, so the comparison above has no reference
  left. Comparing against updater's own identity would cover it.
