<p align="center"><img src="docs/revdeck.svg" width="104" height="104" alt="revdeck"></p>

# Revdeck

Find the next change that needs a reviewer. **Revdeck** puts open
pull requests from multiple repositories into one read-only terminal board.
Unassigned changes with no reviews rise to the top. Scan the size of each
change, then press Enter to open it in your browser.

**Provider support** · Forgejo and GitHub are available today. GitLab is planned.

```text
╭─ revdeck · acorn ────────────────────────────────────────────────────────╮
│ STATUS       REPO    PR  TITLE                   ADD  DEL  LINES COMMITS │
├──────────────────────────────────────────────────────────────────────────┤
│ ● neu        atlas  #42  Add offline search      +54  −11     65       3 │
│ ◐ reviewt    docs   #18  Explain sync options     +9   −2     11       1 │
│ ⠋ in Review  atlas  #39  Restore saved filters   +21   −7     28       2 │
│ ✓ approved   api     #7  Fix empty responses      +5   −1      6       1 │
╰──────────────────────────────────────────────────────────────────────────╯
```

## Install with Homebrew

```sh
brew tap flubbes/revdeck https://github.com/flubbes/revdeck
brew trust flubbes/revdeck
brew install revdeck
```

Update with `brew update && brew upgrade revdeck`.

## Install with mise

```sh
mise use -g go@latest go:github.com/flubbes/revdeck/cmd/revdeck@v0.2.0
```

Update with `mise upgrade --global --bump`.

## Quick start

From a checkout, use the Go version in [go.mod](go.mod).

```sh
go build -trimpath -o revdeck ./cmd/revdeck
export FORGEJO_URL=https://forgejo.example.org
# Supply FORGEJO_TOKEN through your secret manager.
./revdeck forgejo --org acorn
```

Use the provider subcommand: `revdeck github` (alias `gh`) or `revdeck forgejo`
(alias `fj`). Use a read-only token for the selected instance with access to the
repositories, pull requests and reviews you want to see. Organization and team
discovery also need permission to list those resources. Avoid passing secrets
via `--token` because process lists and shell history can expose them. Use
HTTPS. Plain HTTP is limited to loopback IPs for development. Use the final
instance URL, as the client does not follow redirects.

GitHub reads `GH_TOKEN` (or `GITHUB_TOKEN`) and defaults to `github.com`; set
`--url` only for GitHub Enterprise Server. `--org` accepts organizations and
personal accounts on GitHub.

## Choose a queue

```sh
./revdeck forgejo --team acorn/platform
./revdeck forgejo --org acorn --team platform --interval 30s
./revdeck forgejo --repo acorn/atlas,acorn/api --repo garden/docs
./revdeck forgejo --org acorn --once --no-color
./revdeck github --org flubbes --once --no-color
./revdeck forgejo --repo acorn/atlas --json | jq '.items[] | select(.assigned == false)'
```

A team narrows the organization selection. Explicit repositories are added
and deduplicated. Discovery skips archived repositories. With no selection
flags, revdeck uses the selected provider's first available value from
`FORGEJO_REPOS`/`GITHUB_REPOS` (comma-separated), `*_TEAM`, then `*_ORG`.
Set `FORGEJO_ORG` or `GITHUB_ORG` for an unqualified team. Set the provider's URL
and token environment variables together when switching instances. Revdeck
refuses to use an inherited token if `--url` differs from the configured URL.
Browser links must share its origin. The opener does not inherit the token.

## Reading the board

The terminal labels include German text. Ready changes appear in this order.

| Status | Meaning |
| --- | --- |
| ● neu | Unassigned, no reviews yet |
| ◐ reviewt | Unassigned, previously reviewed |
| ⠋ in Review | Assigned, with unreviewed changes first |
| ✓ approved | Approved and unassigned |
| ⠋ approved | Approved and still assigned |

Only actual assignees trigger animation. Requesting a review does not change
the queue. An approval counts when at least one reviewer approves and nobody
has an outstanding change request. Comments do not override a decision.
Revdeck excludes stale approvals. A stale approval without a current one shows
`↻ re-review`. Outstanding change requests take precedence and show `✗ changes`.
Assigned rows keep their spinner. JSON exposes `stale_approval` and `changes_requested`.
Drafts follow ready changes. Ties use newest update, repository, then PR number.

`LINES` sums additions and deletions. Wider terminals show people and age.
Colors are optional (`NO_COLOR` or `--no-color`). The board loads immediately
and refreshes every 60 seconds. Each refresh fetches reviews again. Forgejo
commit counts are reused in memory for the same repository, merge base and head.
Organization and team membership refresh every five minutes and on `r`.
If a refresh fails, affected rows show `! stale` with the last successful fetch
time in the selection footer. Narrow terminals hide ADD and DEL first.
If the selected PR disappears, selection stays at the nearest row. The live
board reports refresh errors. For automation, inspect
the JSON `errors` array even on exit code zero because partial results are usable.

| Keys | Action |
| --- | --- |
| ↑ / ↓ or j / k | Move selection |
| g / G or PgUp / PgDn | Jump to an end or move by page |
| Enter or o | Open the selected PR |
| r | Refresh now |
| q or Ctrl+C | Quit |

Run `./revdeck --help` for all options. The `gh` and `fj` subcommands are aliases
for `github` and `forgejo`. On 401 or 403, check the selected host, token
permissions, membership and proxy policy. Try an explicit repository if
organization listing is unavailable.

See [Contributing](CONTRIBUTING.md) and [Security](SECURITY.md).
