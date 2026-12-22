# 0005 — Configuration

## Decision

The configuration file is generated from what updater detects in the
repository, then kept up to date by updater itself.

- updater detects the packagers in use and writes them to the configuration.
- When a later run detects a packager that the configuration does not know,
  updater proposes the configuration change in its own pull request (see
  0003). It does not start updating that packager before the change is
  merged.
- The configuration can:
  - disable a packager explicitly,
  - pin dependencies, per packager, so that updater leaves them alone,
  - override the post-update command of a packager (see 0002).

## Why

- Detection means a repository gets a working setup without writing
  configuration by hand, and a new packager is noticed instead of being
  forgotten.
- Writing the result down keeps the behavior explicit and reviewable: the
  file says what updater handles, and a disabled packager stays disabled
  because it is recorded as such, not because detection missed it.

## Open

- File location and schema. releaser uses `.github/releaser.yaml`;
  `.github/updater.yaml` would mirror it.
- Pin semantics: frozen at the current version, or only held back from
  majors. Both are probably needed.
- Whether one repository can hold several instances of the same packager
  (several Go modules, a Cargo workspace next to a standalone crate) and how
  the configuration names them.
