# Design records

One short record per settled topic. A record states the decision, why it was
taken, and what follows from it. When a decision changes, edit the record in
the same pull request as the code that changes it.

Points that are not settled yet are listed under "Open" in each record.

| # | Record | Summary |
|---|--------|---------|
| 0001 | [Product scope](0001-product-scope.md) | What updater is, what it replaces, its limits |
| 0002 | [Packagers](0002-packagers.md) | The core abstraction: updater drives packagers, it does not replace them |
| 0003 | [Update policy and pull requests](0003-update-policy-and-pull-requests.md) | Per packager instance: one compatible pull request, one per major; all rolling |
| 0004 | [Commits and changelog](0004-commits-and-changelog.md) | `deps(<packager>/<workspace>)` commits with the details in the body |
| 0005 | [Configuration](0005-configuration.md) | Detected and generated, then maintained by updater itself |
