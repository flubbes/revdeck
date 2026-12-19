// Package cli parses arguments, resolves repositories and runs the board.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"

	"github.com/flubbes/revdeck/internal/board"
	"github.com/flubbes/revdeck/internal/forgejo"
	"github.com/flubbes/revdeck/internal/tui"
)

// Version is the CLI version; release builds may override it.
var Version = "development"

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }

func (s *stringList) Set(value string) error {
	for _, part := range strings.Split(value, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			*s = append(*s, trimmed)
		}
	}
	return nil
}

// Run executes the CLI and returns the process exit code.
func Run(ctx context.Context, args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("revdeck", flag.ContinueOnError)
	fs.SetOutput(errOut)
	fs.Usage = func() {}
	urlFlag := fs.String("url", "", "Forgejo base URL")
	tokenFlag := fs.String("token", "", "Forgejo API token (default: FORGEJO_TOKEN environment variable)")
	orgFlag := fs.String("org", "", "organization whose repositories are shown")
	teamFlag := fs.String("team", "", "team repositories: NAME or ORG/NAME")
	var repoFlags stringList
	fs.Var(&repoFlags, "repo", "explicit repository (owner/name); repeatable or comma-separated")
	intervalFlag := fs.Duration("interval", 60*time.Second, "refresh interval for the live view")
	onceFlag := fs.Bool("once", false, "fetch once and print a plain snapshot")
	jsonFlag := fs.Bool("json", false, "fetch once and print JSON")
	noColorFlag := fs.Bool("no-color", false, "disable colors")
	versionFlag := fs.Bool("version", false, "print version")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, _ = fmt.Fprint(out, helpText)
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(errOut, "revdeck: unexpected positional argument\n")
		return 2
	}
	if *versionFlag {
		_, _ = fmt.Fprintf(out, "revdeck %s\n", Version)
		return 0
	}
	if *intervalFlag <= 0 {
		_, _ = fmt.Fprintln(errOut, "revdeck: interval must be greater than zero")
		return 2
	}
	instance := strings.TrimSpace(envOrFlag(*urlFlag, "FORGEJO_URL"))
	token := strings.TrimSpace(*tokenFlag)
	if token == "" {
		token = strings.TrimSpace(os.Getenv("FORGEJO_TOKEN"))
		if configured := strings.TrimSpace(os.Getenv("FORGEJO_URL")); token != "" && configured != "" && strings.TrimRight(configured, "/") != strings.TrimRight(instance, "/") {
			_, _ = fmt.Fprintln(errOut, "revdeck: --url differs from FORGEJO_URL; set FORGEJO_URL and FORGEJO_TOKEN together for this instance")
			return 1
		}
	}
	if token == "" {
		_, _ = fmt.Fprintln(errOut, "revdeck: FORGEJO_TOKEN is required (or pass --token)")
		return 1
	}
	client, err := forgejo.New(instance, token, nil)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "revdeck: %v\n", err)
		return 1
	}

	setFlags := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })
	selection := selectionFromFlags(setFlags, envOrFlag(*orgFlag, "FORGEJO_ORG"), *teamFlag, repoFlags)

	repos, scope, err := resolveRepositories(ctx, client, selection)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "revdeck: %v\n", err)
		return 1
	}
	if len(repos) == 0 && (*onceFlag || *jsonFlag) {
		_, _ = fmt.Fprintln(errOut, "revdeck: no repositories selected")
		return 1
	}

	loader := board.Loader{Client: client, Repos: repos}

	if *jsonFlag || *onceFlag {
		result := loader.Load(ctx)
		if err := ctx.Err(); err != nil {
			_, _ = fmt.Fprintln(errOut, "revdeck:", err)
			return 1
		}
		code := exitCodeFor(result, len(repos), errOut)
		if *jsonFlag {
			if err := writeJSON(out, scope, result); err != nil {
				_, _ = fmt.Fprintf(errOut, "revdeck: %v\n", err)
				return 1
			}
			return code
		}
		color := !*noColorFlag && colorAllowed(out)
		state := tui.ViewState{
			Scope:     scope,
			Items:     result.Items,
			Errors:    result.Errors,
			FetchedAt: result.FetchedAt,
		}
		_, _ = fmt.Fprintln(out, tui.RenderStatic(state, staticWidth(out), color, time.Now()))
		return code
	}

	if !isTerminal(os.Stdin) || !isTerminal(os.Stdout) {
		_, _ = fmt.Fprintln(errOut, "revdeck: live view needs a terminal; use --once or --json")
		return 1
	}
	color := !*noColorFlag && colorAllowed(out)
	opts := tui.Options{
		Scope:    scope,
		Interval: *intervalFlag,
		Color:    color,
		Load:     liveLoader(loader, selection, time.Now),
		Open: func(target string) error {
			cmd, err := browserCommand(instance, target)
			if err != nil {
				return err
			}
			return cmd.Run()
		},
	}
	if err := tui.Run(ctx, opts); err != nil {
		_, _ = fmt.Fprintf(errOut, "revdeck: %v\n", err)
		return 1
	}
	return 0
}

// The TUI serializes refreshes. Keep the last known scope on discovery failure.
func liveLoader(loader board.Loader, sel selection, now func() time.Time) func(context.Context, bool) board.Result {
	next := now().Add(5 * time.Minute)
	return func(ctx context.Context, manual bool) board.Result {
		if (sel.teamSelected || sel.orgSelected) && (manual || !now().Before(next)) {
			repos, _, err := resolveRepositories(ctx, loader.Client, sel)
			if err != nil {
				return board.Result{DiscoveryError: err}
			}
			loader.Repos = repos
			next = now().Add(5 * time.Minute)
		}
		result := loader.Load(ctx)
		result.Scope = buildScope(sel, loader.Repos)
		return result
	}
}

type selection struct {
	org          string
	orgSelected  bool
	teamOrg      string
	team         string
	teamSelected bool
	repos        []string
}

func selectionFromFlags(set map[string]bool, orgFlag, teamFlag string, repoFlags []string) selection {
	org := strings.TrimSpace(orgFlag)

	cliSelector := set["org"] || set["team"] || len(repoFlags) > 0
	sel := selection{org: org}

	if cliSelector {
		sel.orgSelected = set["org"]
		sel.teamSelected = set["team"]
		sel.team = strings.TrimSpace(teamFlag)
		sel.repos = append([]string(nil), repoFlags...)
	} else {
		envRepos := splitList(os.Getenv("FORGEJO_REPOS"))
		envTeam := strings.TrimSpace(os.Getenv("FORGEJO_TEAM"))
		switch {
		case len(envRepos) > 0:
			sel.repos = envRepos
		case envTeam != "":
			sel.teamSelected = true
			sel.team = envTeam
		default:
			sel.orgSelected = true
		}
	}
	if sel.teamSelected {
		// --org names the organization whose team is resolved; the team's
		// repositories replace the whole-organization selection.
		sel.orgSelected = false
		if slash := strings.IndexByte(sel.team, '/'); slash >= 0 {
			sel.teamOrg = strings.TrimSpace(sel.team[:slash])
			sel.team = strings.TrimSpace(sel.team[slash+1:])
		} else {
			sel.teamOrg = org
		}
	}
	return sel
}

func resolveRepositories(ctx context.Context, client *forgejo.Client, sel selection) ([]forgejo.Repository, string, error) {
	if (sel.orgSelected && sel.org == "") || (sel.teamSelected && sel.teamOrg == "") {
		return nil, "", errors.New("specify --org, --team ORG/NAME or --repo OWNER/NAME")
	}
	if sel.teamSelected && sel.team == "" {
		return nil, "", errors.New("team name is empty")
	}
	byName := map[string]forgejo.Repository{}
	addRepo := func(repo forgejo.Repository, skipArchived bool) {
		if skipArchived && repo.Archived {
			return
		}
		full := repo.Full()
		if full == "" {
			return
		}
		key := strings.ToLower(full)
		if _, exists := byName[key]; !exists {
			byName[key] = repo
		}
	}
	addList := func(repos []forgejo.Repository, skipArchived bool) {
		for _, repo := range repos {
			addRepo(repo, skipArchived)
		}
	}

	if sel.orgSelected {
		repos, err := client.ListOrgRepositories(ctx, sel.org)
		if err != nil {
			return nil, "", fmt.Errorf("list repositories of %s: %w", sel.org, err)
		}
		addList(repos, true)
	}
	if sel.teamSelected {
		repos, err := client.ListTeamRepositories(ctx, sel.teamOrg, sel.team)
		if err != nil {
			return nil, "", fmt.Errorf("list team repositories of %s/%s: %w", sel.teamOrg, sel.team, err)
		}
		addList(repos, true)
	}
	for _, spec := range sel.repos {
		repo, err := parseRepoSpec(spec, sel.org)
		if err != nil {
			return nil, "", err
		}
		addRepo(repo, false)
	}

	repos := make([]forgejo.Repository, 0, len(byName))
	for _, repo := range byName {
		repos = append(repos, repo)
	}
	sort.Slice(repos, func(i, j int) bool {
		return strings.ToLower(repos[i].Full()) < strings.ToLower(repos[j].Full())
	})

	scope := buildScope(sel, repos)
	return repos, scope, nil
}

func parseRepoSpec(spec, defaultOrg string) (forgejo.Repository, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return forgejo.Repository{}, errors.New("empty repository")
	}
	owner, name := defaultOrg, spec
	if slash := strings.IndexByte(spec, '/'); slash >= 0 {
		owner = strings.TrimSpace(spec[:slash])
		name = strings.TrimSpace(spec[slash+1:])
	}
	if owner == "" || name == "" || strings.Contains(name, "/") {
		return forgejo.Repository{}, fmt.Errorf("invalid repository %q (expected owner/name)", spec)
	}
	full := owner + "/" + name
	return forgejo.Repository{Name: name, FullName: full}, nil
}

func buildScope(sel selection, repos []forgejo.Repository) string {
	count := fmt.Sprintf("%d Repos", len(repos))
	if len(repos) == 1 {
		count = "1 Repo"
	}
	if len(sel.repos) == 0 {
		if sel.teamSelected && !sel.orgSelected {
			return sel.teamOrg + "/" + sel.team + " · " + count
		}
		if sel.orgSelected && !sel.teamSelected {
			return sel.org + " · " + count
		}
	}
	if len(repos) == 1 {
		return repos[0].Full()
	}
	return fmt.Sprintf("%d Repositories", len(repos))
}

func exitCodeFor(result board.Result, repoCount int, errOut io.Writer) int {
	if len(result.Errors) == 0 {
		return 0
	}
	if len(result.Errors) >= repoCount {
		for _, repoErr := range result.Errors {
			_, _ = fmt.Fprintf(errOut, "revdeck: %s: %v\n", repoErr.Repository, repoErr.Err)
		}
		return 1
	}
	return 0
}

func browserCommand(instance, target string) (*exec.Cmd, error) {
	base, err := url.Parse(instance)
	if err != nil {
		return nil, errors.New("invalid instance URL")
	}
	u, err := url.Parse(target)
	if err != nil || u.User != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.Scheme != base.Scheme || !strings.EqualFold(u.Host, base.Host) || strings.Contains(target, "\\") {
		return nil, errors.New("refusing to open a URL outside the configured Forgejo origin")
	}
	tool := "xdg-open"
	if runtime.GOOS == "darwin" {
		tool = "open"
	}
	cmd := exec.Command(tool, u.String())
	cmd.Env = []string{}
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "FORGEJO_TOKEN=") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	return cmd, nil
}

func envOrFlag(value, key string) string {
	if value != "" {
		return value
	}
	return os.Getenv(key)
}

func splitList(value string) []string {
	var out stringList
	_ = out.Set(value)
	return out
}

func isTerminal(file *os.File) bool {
	return term.IsTerminal(file.Fd())
}

func staticWidth(out io.Writer) int {
	const defaultWidth = 120
	if file, ok := out.(*os.File); ok && isTerminal(file) {
		if width, _, err := term.GetSize(file.Fd()); err == nil && width > 0 {
			return width
		}
	}
	return defaultWidth
}

func colorAllowed(w io.Writer) bool {
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	if file, ok := w.(*os.File); ok {
		return isTerminal(file)
	}
	return false
}

const helpText = `revdeck — live view of open Forgejo pull requests

Usage:
  revdeck [flags]

Repository selection (defaults to FORGEJO_ORG):
  --org ORG          repositories of an organization
  --team NAME        repositories of a team (NAME or ORG/NAME); replaces --org
  --repo OWNER/NAME  explicit repository; repeatable or comma-separated
                     (adds to --org or --team)

Connection:
  --url URL          Forgejo URL (env FORGEJO_URL)
  --token TOKEN      API token (env FORGEJO_TOKEN is preferred)

View:
  --interval 60s     refresh interval of the live view
  --once             fetch once and print a plain snapshot
  --json             fetch once and print JSON
  --no-color         disable colors (also honors NO_COLOR and TERM=dumb)
  --version          print version
  -h, --help         show this help

Environment:
  FORGEJO_URL, FORGEJO_TOKEN, FORGEJO_ORG, FORGEJO_TEAM, FORGEJO_REPOS

Live keys:
  ↑/↓ or j/k         move selection (g/G first/last, PgUp/PgDn)
  o or Enter         open selected pull request in the browser
  r                  refresh now
  q or Ctrl+C        quit

Indicators and sort order (highest priority first):
  ●  open, unassigned, not approved, no review yet
  ◐  open, unassigned, not approved, already reviewed
  ⠋  assigned, not approved (animated)
  ✓  approved, unassigned
  Drafts sort after ready pull requests; conflicts are marked ⚠ Konflikt.
`
