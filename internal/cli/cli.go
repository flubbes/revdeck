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
	"runtime/debug"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"

	"github.com/flubbes/revdeck/internal/apiclient"
	"github.com/flubbes/revdeck/internal/board"
	"github.com/flubbes/revdeck/internal/forgejo"
	"github.com/flubbes/revdeck/internal/github"
	"github.com/flubbes/revdeck/internal/provider"
	"github.com/flubbes/revdeck/internal/sound"
	"github.com/flubbes/revdeck/internal/tui"
)

// Version is the CLI version; release builds may override it.
var Version = "development"

func buildVersion() string {
	if Version != "development" {
		return Version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return strings.TrimPrefix(info.Main.Version, "v")
	}
	return Version
}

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

type providerSpec struct {
	envPrefix  string
	defaultURL string
	tokenEnv   []string
	tokenLabel string
}

var (
	forgejoSpec = providerSpec{
		envPrefix:  "FORGEJO",
		tokenEnv:   []string{"FORGEJO_TOKEN"},
		tokenLabel: "FORGEJO_TOKEN",
	}
	githubSpec = providerSpec{
		envPrefix:  "GITHUB",
		defaultURL: "https://github.com",
		tokenEnv:   []string{"GH_TOKEN", "GITHUB_TOKEN"},
		tokenLabel: "GH_TOKEN (or GITHUB_TOKEN)",
	}
)

// Run executes the CLI and returns the process exit code.
func Run(ctx context.Context, args []string, out, errOut io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(errOut, "revdeck: choose subcommand github|gh or forgejo|fj")
		return 2
	}
	switch args[0] {
	case "help", "-h", "--help":
		_, _ = fmt.Fprint(out, helpText)
		return 0
	case "version", "--version":
		_, _ = fmt.Fprintf(out, "revdeck %s\n", buildVersion())
		return 0
	}
	var name string
	switch args[0] {
	case "github", "gh":
		name = "github"
	case "forgejo", "fj":
		name = "forgejo"
	default:
		_, _ = fmt.Fprintln(errOut, "revdeck: unknown subcommand (use github|gh or forgejo|fj)")
		return 2
	}
	return runProvider(ctx, name, args[1:], out, errOut)
}

func runProvider(ctx context.Context, name string, args []string, out, errOut io.Writer) int {
	spec := forgejoSpec
	if name == "github" {
		spec = githubSpec
	}
	fs := flag.NewFlagSet("revdeck "+name, flag.ContinueOnError)
	fs.SetOutput(errOut)
	fs.Usage = func() {}
	urlFlag := fs.String("url", "", "web URL (GitHub default: https://github.com)")
	tokenFlag := fs.String("token", "", "API token")
	orgFlag := fs.String("org", "", "organization whose repositories are shown")
	teamFlag := fs.String("team", "", "team repositories: NAME or ORG/NAME")
	var repoFlags stringList
	fs.Var(&repoFlags, "repo", "explicit repository (owner/name); repeatable or comma-separated")
	intervalFlag := fs.Duration("interval", 60*time.Second, "refresh interval for the live view")
	onceFlag := fs.Bool("once", false, "fetch once and print a plain snapshot")
	jsonFlag := fs.Bool("json", false, "fetch once and print JSON")
	noColorFlag := fs.Bool("no-color", false, "disable colors")
	noSoundFlag := fs.Bool("no-sound", false, "disable sound for new pull requests")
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
		_, _ = fmt.Fprintf(out, "revdeck %s\n", buildVersion())
		return 0
	}
	if *intervalFlag <= 0 {
		_, _ = fmt.Fprintln(errOut, "revdeck: interval must be greater than zero")
		return 2
	}
	instance, token, err := connection(spec, *urlFlag, *tokenFlag)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "revdeck: %v\n", err)
		return 1
	}
	client, err := newClient(name, instance, token)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "revdeck: %v\n", err)
		return 1
	}

	setFlags := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })
	selection := selectionFromFlags(spec.envPrefix, setFlags, envOrFlag(*orgFlag, spec.envPrefix+"_ORG"), *teamFlag, repoFlags)

	repos, scope, err := resolveRepositories(ctx, client, selection)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "revdeck: %s\n", apiclient.CleanMessage(err.Error()))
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
	if !*noSoundFlag {
		opts.OnNewPR = sound.Play
	}
	if err := tui.Run(ctx, opts); err != nil {
		_, _ = fmt.Fprintf(errOut, "revdeck: %v\n", err)
		return 1
	}
	return 0
}

func connection(spec providerSpec, urlFlag, tokenFlag string) (string, string, error) {
	configured := strings.TrimSpace(os.Getenv(spec.envPrefix + "_URL"))
	instance := strings.TrimSpace(urlFlag)
	if instance == "" {
		instance = configured
	}
	if instance == "" {
		instance = spec.defaultURL
	}
	token := strings.TrimSpace(tokenFlag)
	if token == "" {
		for _, key := range spec.tokenEnv {
			if value := strings.TrimSpace(os.Getenv(key)); value != "" {
				token = value
				break
			}
		}
		if token != "" {
			bound := configured
			if bound == "" {
				bound = spec.defaultURL
			}
			if bound != "" && strings.TrimRight(bound, "/") != strings.TrimRight(instance, "/") {
				return "", "", fmt.Errorf("--url differs from %s_URL; set %s_URL and %s together for this instance", spec.envPrefix, spec.envPrefix, spec.tokenLabel)
			}
		}
	}
	if token == "" {
		return "", "", fmt.Errorf("%s is required (or pass --token)", spec.tokenLabel)
	}
	return instance, token, nil
}

func newClient(name, instance, token string) (provider.Client, error) {
	switch name {
	case "forgejo":
		client, err := forgejo.New(instance, token, nil)
		return client, err
	case "github":
		client, err := github.New(instance, token, nil)
		return client, err
	default:
		return nil, fmt.Errorf("unknown provider")
	}
}

// The TUI serializes refreshes. When discovery fails, the known repositories
// keep refreshing and the next refresh tries discovery again.
func liveLoader(loader board.Loader, sel selection, now func() time.Time) func(context.Context, bool) board.Result {
	next := now().Add(5 * time.Minute)
	return func(ctx context.Context, manual bool) board.Result {
		var discoveryErr error
		if (sel.teamSelected || sel.orgSelected) && (manual || !now().Before(next)) {
			repos, _, err := resolveRepositories(ctx, loader.Client, sel)
			if err != nil {
				discoveryErr = err
			} else {
				loader.Repos = repos
				next = now().Add(5 * time.Minute)
			}
		}
		result := loader.Load(ctx)
		result.Scope = buildScope(sel, loader.Repos)
		if discoveryErr != nil {
			result.Errors = append([]board.RepoError{{Repository: "discovery", Err: discoveryErr}}, result.Errors...)
		}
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

func selectionFromFlags(envPrefix string, set map[string]bool, orgFlag, teamFlag string, repoFlags []string) selection {
	org := strings.TrimSpace(orgFlag)

	cliSelector := set["org"] || set["team"] || len(repoFlags) > 0
	sel := selection{org: org}

	if cliSelector {
		sel.orgSelected = set["org"]
		sel.teamSelected = set["team"]
		sel.team = strings.TrimSpace(teamFlag)
		sel.repos = append([]string(nil), repoFlags...)
	} else {
		envRepos := splitList(os.Getenv(envPrefix + "_REPOS"))
		envTeam := strings.TrimSpace(os.Getenv(envPrefix + "_TEAM"))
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

func resolveRepositories(ctx context.Context, client provider.Client, sel selection) ([]provider.Repository, string, error) {
	if (sel.orgSelected && sel.org == "") || (sel.teamSelected && sel.teamOrg == "") {
		return nil, "", errors.New("specify --org, --team ORG/NAME or --repo OWNER/NAME")
	}
	if sel.teamSelected && sel.team == "" {
		return nil, "", errors.New("team name is empty")
	}
	byName := map[string]provider.Repository{}
	addRepo := func(repo provider.Repository, discovered bool) {
		if discovered && !repo.HasBoard() {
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
	addList := func(repos []provider.Repository, discovered bool) {
		for _, repo := range repos {
			addRepo(repo, discovered)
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

	repos := make([]provider.Repository, 0, len(byName))
	for _, repo := range byName {
		repos = append(repos, repo)
	}
	sort.Slice(repos, func(i, j int) bool {
		return strings.ToLower(repos[i].Full()) < strings.ToLower(repos[j].Full())
	})

	scope := buildScope(sel, repos)
	return repos, scope, nil
}

func parseRepoSpec(spec, defaultOrg string) (provider.Repository, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return provider.Repository{}, errors.New("empty repository")
	}
	owner, name := defaultOrg, spec
	if slash := strings.IndexByte(spec, '/'); slash >= 0 {
		owner = strings.TrimSpace(spec[:slash])
		name = strings.TrimSpace(spec[slash+1:])
	}
	if owner == "" || name == "" || strings.Contains(name, "/") {
		return provider.Repository{}, fmt.Errorf("invalid repository %q (expected owner/name)", spec)
	}
	full := owner + "/" + name
	return provider.Repository{Name: name, FullName: full}, nil
}

func buildScope(sel selection, repos []provider.Repository) string {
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
			_, _ = fmt.Fprintf(errOut, "revdeck: %s\n", apiclient.CleanMessage(repoErr.Error()))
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
		return nil, errors.New("refusing to open a URL outside the configured origin")
	}
	tool := "xdg-open"
	if runtime.GOOS == "darwin" {
		tool = "open"
	}
	cmd := exec.Command(tool, u.String())
	cmd.Env = []string{}
	for _, v := range os.Environ() {
		if strings.HasPrefix(v, "FORGEJO_TOKEN=") || strings.HasPrefix(v, "GITHUB_TOKEN=") || strings.HasPrefix(v, "GH_TOKEN=") {
			continue
		}
		cmd.Env = append(cmd.Env, v)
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

const helpText = `revdeck — live board for open Forgejo and GitHub pull requests

Usage:
  revdeck github [flags]     (alias: revdeck gh)
  revdeck forgejo [flags]    (alias: revdeck fj)
  revdeck --version
  revdeck --help

Repository selection:
  --org ORG          repositories of an organization (GitHub also users)
  --team NAME        repositories of a team (NAME or ORG/NAME); replaces --org
  --repo OWNER/NAME  explicit repository; repeatable or comma-separated
                     (adds to --org or --team)

Connection:
  --url URL          web URL (Forgejo: required; GitHub default:
                     https://github.com; set the URL for GitHub Enterprise)
  --token TOKEN      API token (or the provider environment variable)

View:
  --interval 60s     refresh interval of the live view
  --once             fetch once and print a plain snapshot
  --json             fetch once and print JSON
  --no-color         disable colors (also honors NO_COLOR and TERM=dumb)
  --no-sound         disable the chime for new pull requests
  --version          print version
  -h, --help         show this help

Environment:
  Forgejo: FORGEJO_URL, FORGEJO_TOKEN, FORGEJO_ORG, FORGEJO_TEAM, FORGEJO_REPOS
  GitHub:  GITHUB_URL, GH_TOKEN, GITHUB_TOKEN, GITHUB_ORG, GITHUB_TEAM,
           GITHUB_REPOS

With no selection flags, revdeck uses the selected provider's first available
value from *_REPOS, *_TEAM, then *_ORG. Set URL and token together when
switching instances.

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
  Drafts sort after ready pull requests; conflicts are marked [conflict].
`
