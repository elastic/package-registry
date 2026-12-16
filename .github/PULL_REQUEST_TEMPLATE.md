## What does this PR do?

<!-- Mandatory
Explain here WHAT changes you made in the PR.
-->

## Why is it important?

<!-- Mandatory
Explain here the WHY, or the rationale/motivation for the changes.
-->

## Checklist

<!-- Mandatory
List here all the items you have verified BEFORE sending this PR. Please DO NOT remove any item, striking through those that do not apply. (Just in case, strikethrough uses two tildes. ~~Scratch this.~~)
See AGENTS.md for the rules behind each item.
-->

- [ ] I have added tests, a test package under [`testdata/package`](https://github.com/elastic/package-registry/tree/main/testdata/package) and regenerated golden files (`mage writeTestGoldenFiles`) where needed.
- [ ] I have added an entry to [`CHANGELOG.md`](https://github.com/elastic/package-registry/blob/main/CHANGELOG.md).
- [ ] I have updated the docs (README, `docs/`, `cmd/distribution/README.md`, `config.reference.yml`).
- [ ] I have considered the downstream impact on Kibana/Fleet, elastic-package and integrations.
- [ ] I have run the [benchmarks](https://github.com/elastic/package-registry/blob/main/docs/benchmarks.md) and included the results where the change affects indexing or response performance.

## Related issues

<!-- Recommended
Link related issues below. Insert the issue link or reference after the word "Closes" if merging this should automatically close it.

- Closes #123
- Relates #123
- Requires #123
- Supersedes #123
-->
-

## Proposed commit message

<!-- Recommended
Commit message to use when squash-merging this PR, instead of the list of branch commits: a title, a blank line, then a few lines on what changed and why, wrapped at ~72 characters.
-->
