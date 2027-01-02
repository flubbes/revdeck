<div align="center">

<img src="docs/revdeck.svg" width="96" height="96" alt="Revdeck logo">

# Revdeck

Read-only terminal board for open pull requests on Forgejo and GitHub.

</div>

## Install

### Homebrew

```sh
brew tap flubbes/revdeck https://github.com/flubbes/revdeck
brew trust flubbes/revdeck
brew install revdeck
```

Update: `brew update && brew upgrade revdeck`

### mise

```sh
mise use -g github:flubbes/revdeck
```

Update: `mise upgrade github:flubbes/revdeck`

### Binaries

Download macOS and Linux builds (amd64, arm64) with checksums from [Releases](https://github.com/flubbes/revdeck/releases/latest).

They need macOS 15, or Linux with glibc 2.34 (Ubuntu 22.04, Debian 12, RHEL 9), or newer. Alpine also needs `apk add gcompat`.

### From source

Build with the [Blood](https://github.com/anomalyco/blood) version in [package.blood](package.blood); on Linux it also needs `clang` and `lld`:

```sh
blood pkg fetch
blood build --release -o revdeck
```

## Usage

```text
revdeck github [flags]    (alias: gh)
revdeck forgejo [flags]   (alias: fj)
```

A provider subcommand is required.

| Flag | Description |
| --- | --- |
| `--org ORG` | Repositories of an organization; GitHub also accepts personal accounts |
| `--team [ORG/]NAME` | Team repositories; replaces `--org` |
| `--repo OWNER/NAME` | Explicit repository; repeatable or comma-separated; adds to discovery |
| `--url URL` | Override the provider URL |
| `--token TOKEN` | Override the provider token |
| `--interval DURATION` | Live refresh interval (default `60s`) |
| `--once` | Fetch once and print a plain snapshot |
| `--json` | Fetch once and print JSON |
| `--no-color` | Disable ANSI colors (also `NO_COLOR` and `TERM=dumb`) |
| `--no-sound` | Disable the new pull request chime |

| Provider | URL | Token |
| --- | --- | --- |
| Forgejo | `FORGEJO_URL` (required unless `--url`) | `FORGEJO_TOKEN` |
| GitHub | `GITHUB_URL` (default `https://github.com`) | `GH_TOKEN`, then `GITHUB_TOKEN` |

Without selection flags, the selected provider uses the first available environment value: `*_REPOS` (comma-separated), `*_TEAM`, then `*_ORG`. `*_ORG` supplies the organization for unqualified `--team` and `--repo` names. Organization and team discovery skips repositories that are archived, empty, mirrors, or have pull requests disabled.

Tokens need read access to the selected repositories, pull requests, and reviews; organization and team discovery also needs permission to list them. Prefer environment variables; `--token` can appear in process lists and shell history. Set the URL and token environment variables together when switching instances. HTTPS is required outside loopback; redirects are not followed.

## Board

| Status | Meaning |
| --- | --- |
| `● new` | Unassigned, no reviews |
| `◐ reviewed` | Unassigned, reviewed |
| `⠋ in review` | Assigned, not approved (unreviewed first) |
| `✓ approved` | Approved, unassigned |
| `⠋ approved` | Approved, assigned |

Only actual assignees count as assigned; requested reviewers do not. A pull request is approved when at least one current approval exists and no change request is outstanding. Comments do not override decisions, and the author's own comments do not count as a review. Stale approvals are ignored; a stale approval without a current approval shows `↻ re-review`, and change requests take precedence and show `✗ changes`. Assigned rows keep the animated spinner instead of `↻`/`✗`.

Rows sort by the status order above, with drafts after all ready rows; ties use newest update, then repository, then pull request number.

The live board refreshes every 60 seconds by default. A new pull request in an already loaded repository plays a short chime. Organization and team discovery refreshes every five minutes or on `r`; if it fails, the known repositories keep refreshing. Failed refreshes keep previous rows marked `! stale` with the last successful fetch time.

## Keys

| Key | Action |
| --- | --- |
| `↑` / `↓` or `j` / `k` | Move selection |
| `g` / `G` | First / last pull request |
| `PgUp` / `PgDn` | Page up / down |
| `Enter` / `o` | Open selected pull request in the browser |
| `r` | Refresh now |
| `q` / `Ctrl+C` | Quit |

`--once` and `--json` do not require a terminal. In `--json`, per-repository failures are listed in `errors`; partial failures exit 0, total failure exits 1. Run `revdeck --help` for all options.

See [Contributing](CONTRIBUTING.md), [Security](SECURITY.md), and [Changelog](CHANGELOG.md).

## License

[MIT](LICENSE)
