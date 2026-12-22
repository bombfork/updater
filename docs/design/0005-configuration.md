# 0005 — Configuration

## Decision

The configuration file is `.github/updater.yaml`, next to releaser's
`.github/releaser.yaml`. It is generated from what updater detects in the
repository, then kept up to date by updater itself.

Everything is expressed per packager instance (see 0003): a Go module, a
Cargo workspace. Below, "packager" stands for one instance.

- updater detects the packagers in use and writes them to the configuration.
- When a later run detects a packager that the configuration does not know,
  updater proposes the configuration change in its own pull request (see
  0003). It does not start updating that packager before the change is
  merged.
- The configuration can:
  - disable a packager explicitly,
  - pin dependencies, per packager,
  - refuse majors for given dependencies, per packager,
  - override the post-update command of a packager (see 0002).

## Pins and refused majors

Two separate settings, both per packager and per dependency:

- **Pin**: the dependency is frozen. updater does not update it at all,
  neither in the compatible pull request nor through a major pull request.
- **No major**: updater never opens a major pull request for the dependency,
  whatever the major. Compatible updates still apply.

  Majors that exist but are refused this way will be surfaced by another
  means, which is deliberately not designed yet.

The second one is what a major pull request points to in its description
(see 0003): it is the way to refuse a major for good.

Sketch, key names not final:

```yaml
packagers:
  go:
    pin:
      - github.com/example/frozen
    no_major:
      - github.com/google/go-github
```

## Why

- Detection means a repository gets a working setup without writing
  configuration by hand, and a new packager is noticed instead of being
  forgotten.
- Writing the result down keeps the behavior explicit and reviewable: the
  file says what updater handles, and a disabled packager stays disabled
  because it is recorded as such, not because detection missed it.

## Open

- The schema, including the key names sketched above.
- How the configuration names the instances of a packager when a repository
  holds several (see 0003).
