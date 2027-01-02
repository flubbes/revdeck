# Contributing to Revdeck

## Propose a change

1. For public contributions, fork Revdeck and create a feature branch in your
   fork from the latest upstream `main`. Maintainers can use a branch in this
   repository.
2. Keep the Forgejo and GitHub clients GET-only and the board readable in monochrome.
   Add tests for changed behavior and update the documentation where needed.
3. Before pushing, review what you are sharing. Use invented data and reserved
   example domains in fixtures, screenshots and reports. Secret scanners can
   miss private hostnames and personal data. See [Security](SECURITY.md) if a
   credential was exposed.
4. Open a pull request from your branch to `flubbes/revdeck:main`. Describe the
   problem and any edge cases worth reviewing. Maintainers rebase and merge
   after review and successful checks.

## Local checks

Tests use synthetic HTTP servers. No Forgejo or GitHub account or token is needed.

```sh
blood pkg fetch
blood lint
blood test
go test -count=1 ./e2e
golangci-lint run
gitleaks git --redact --log-opts=HEAD .
gitleaks dir --redact .
```

The Gitleaks commands scan history and the working tree.

Revdeck is written in [Blood](https://github.com/anomalyco/blood); the code and its unit tests are in `src`.
The tests in `e2e` are written in Go, because they look at the program only from
the outside: they start it against a simulated GitHub and Forgejo, the live view
included. They build it first, or test any other build:
`REVDECK_BIN=/path/to/revdeck go test ./e2e`. `-short` leaves out the
20 second timeout. CI compares the simulation with GitHub and Codeberg every
week; run `REVDECK_DRIFT=1 go test -run TestSimulation ./e2e` to do it yourself.

Random answers, keys and window sizes run for two seconds by default;
`REVDECK_RANDOM_TIME=5m go test -run TestRandom ./e2e` searches longer. A failure
logs the seed: `REVDECK_RANDOM_SEED=…` sends the same inputs again, although
their timing can differ.

CI builds the release archives with [build-archive.sh](scripts/build-archive.sh)
and runs the black-box tests against the one of every platform and against a
Homebrew installation. The release publishes exactly the archives that passed in
its pull request.

## Reviewing forks

Review changes to workflows and scripts before approving a run.
Use GitHub-hosted runners with a read-only token and no secrets. Never run
unreviewed contributor code on a maintainer machine or a self-hosted runner.

## Commit subjects

Use [Conventional Commits](https://www.conventionalcommits.org/) for every
commit in a pull request. Examples include `feat(board): show reviews`,
`fix: preserve selection` and `refactor(api)!: change the response format`.
See the commit check in [ci.yml](.github/workflows/ci.yml) for the accepted types.

## Releases

Releases use [release-please](https://github.com/googleapis/release-please) and
Conventional Commits. Release Please opens or updates a release pull request
with the next version in the program, `CHANGELOG.md` and the Homebrew formula. Merging it
creates the version tag and a draft GitHub release; the release workflow
attaches the macOS and Linux archives that the release pull request built and
tested, with checksums, and publishes the release. Nothing is built again on `main`. Maintainers configure the `RELEASE_PLEASE_TOKEN` secret with a
fine-grained token (Contents, Issues and Pull requests read/write; Metadata
read) so CI runs on release pull requests, and renew it before expiry.
Maintainers apply branch protection from `.github/main-protection.json` after
the repository is public.
