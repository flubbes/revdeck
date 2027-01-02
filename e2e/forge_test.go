package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type object = map[string]any

// Forgejo says itself whether a review is stale; on GitHub that follows from its commit.
type review struct {
	user, state, commit, at string
	dismissed               bool
}

type pull struct {
	number, additions, deletions, files, commits int
	title, author, updated                       string
	draft, conflict                              bool
	assignees                                    []string
	reviews                                      []review
	// merged pulls are gone from the list but can still be fetched by number.
	merged bool
	// url overrides the web address of the pull request.
	url string
}

type repo struct {
	name                    string
	pulls                   []*pull
	archived, noPulls, gone bool
	empty, mirror           bool
}

// forge simulates one GitHub or Forgejo server. It is strict: anything but an
// authenticated GET request for a known address fails the test. drift_test.go
// compares the shape of its answers with the real services.
type forge struct {
	t      *testing.T
	kind   string
	server *httptest.Server

	mu       sync.Mutex
	repos    []*repo
	teams    map[string][]string
	users    []string // owners that are personal accounts
	viewer   string
	requests []string
	// hook may answer a request itself; it returns true when it did.
	hook        func(w http.ResponseWriter, r *http.Request) bool
	notModified int
	// damaged forges invent names and numbers, so requests for them are expected.
	damaged bool
}

func newForge(t *testing.T, kind string, repos ...*repo) *forge {
	t.Helper()
	f := &forge{t: t, kind: kind, repos: repos, viewer: "viewer"}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	return f
}

// change edits the forge while the program is running.
func (f *forge) change(edit func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	edit()
}

func (f *forge) count(part string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(slices.DeleteFunc(slices.Clone(f.requests), func(r string) bool { return !strings.Contains(r, part) }))
}

func (f *forge) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r.URL.String())
	hook := f.hook
	f.mu.Unlock()
	scheme, prefix := "Bearer ", "/api/v3"
	if f.kind == "forgejo" {
		scheme, prefix = "token ", "/api/v1"
	}
	if r.Method != http.MethodGet || r.Header.Get("Authorization") != scheme+token {
		f.t.Errorf("unexpected request %s %s, authorization %q", r.Method, r.URL, r.Header.Get("Authorization"))
	}
	if hook != nil && hook(w, r) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	path, ok := strings.CutPrefix(r.URL.EscapedPath(), prefix)
	if !ok && !f.damaged {
		f.t.Errorf("request outside the API: %s", r.URL)
	}
	f.route(w, r, path)
}

var (
	pullPath    = regexp.MustCompile(`^/repos/([^/]+/[^/]+)/pulls(?:/(\d+)(/reviews|/commits)?)?$`)
	comparePath = regexp.MustCompile(`^/repos/([^/]+/[^/]+)/compare/base(\d+)\.\.\.head\d+$`)
	ownerPath   = regexp.MustCompile(`^/(orgs|users)/([^/]+)/repos$`)
	teamPath    = regexp.MustCompile(`^(?:/orgs/[^/]+)?/teams/([^/]+)/repos$`)
)

func (f *forge) route(w http.ResponseWriter, r *http.Request, path string) {
	if m := pullPath.FindStringSubmatch(path); m != nil {
		target := f.find(m[1])
		if target == nil || target.gone || target.noPulls {
			notFound(w)
			return
		}
		if m[2] == "" {
			if r.URL.Query().Get("state") != "open" {
				f.t.Errorf("pull requests listed without state=open: %s", r.URL)
			}
			list := []any{}
			for _, p := range target.pulls {
				if !p.merged {
					list = append(list, f.pullJSON(target, p, false))
				}
			}
			f.page(w, r, list)
			return
		}
		number, _ := strconv.Atoi(m[2])
		index := slices.IndexFunc(target.pulls, func(p *pull) bool { return p.number == number })
		if index < 0 {
			notFound(w)
			return
		}
		p := target.pulls[index]
		switch m[3] {
		case "/reviews":
			list := []any{}
			for id, entry := range p.reviews {
				list = append(list, f.reviewJSON(id+1, entry))
			}
			f.page(w, r, list)
		case "/commits":
			f.page(w, r, slices.Repeat([]any{object{"sha": "c"}}, p.commits))
		default:
			f.answer(w, r, f.pullJSON(target, p, true))
		}
		return
	}
	if m := comparePath.FindStringSubmatch(path); m != nil && f.kind == "forgejo" {
		if target := f.find(m[1]); target != nil {
			number, _ := strconv.Atoi(m[2])
			for _, p := range target.pulls {
				if p.number == number {
					f.answer(w, r, object{"total_commits": p.commits})
					return
				}
			}
		}
		notFound(w)
		return
	}
	if path == "/user" {
		f.answer(w, r, object{"login": f.viewer})
		return
	}
	if path == "/user/repos" {
		f.page(w, r, f.reposOf(f.viewer))
		return
	}
	if strings.HasPrefix(path, "/orgs/") && strings.HasSuffix(path, "/teams") {
		list := []any{}
		for _, name := range slices.Sorted(func(yield func(string) bool) {
			for name := range f.teams {
				if !yield(name) {
					return
				}
			}
		}) {
			list = append(list, object{"id": len(name), "name": name, "slug": strings.ToLower(name)})
		}
		f.page(w, r, list)
		return
	}
	if m := ownerPath.FindStringSubmatch(path); m != nil {
		personal := slices.Contains(f.users, m[2])
		list := f.reposOf(m[2])
		if (m[1] == "users") != personal || len(list) == 0 {
			notFound(w)
			return
		}
		f.page(w, r, list)
		return
	}
	if m := teamPath.FindStringSubmatch(path); m != nil {
		for name, repos := range f.teams {
			if m[1] == strings.ToLower(name) || m[1] == strconv.Itoa(len(name)) {
				list := []any{}
				for _, full := range repos {
					list = append(list, f.repoJSON(f.find(full)))
				}
				f.page(w, r, list)
				return
			}
		}
	}
	if !f.damaged {
		f.t.Errorf("unexpected request %s", r.URL)
	}
	notFound(w)
}

func notFound(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotFound)
	_, _ = fmt.Fprint(w, `{"message":"Not Found"}`)
}

func (f *forge) find(full string) *repo {
	full, _ = url.PathUnescape(full)
	for _, candidate := range f.repos {
		if candidate.name == full {
			return candidate
		}
	}
	return nil
}

func (f *forge) reposOf(owner string) []any {
	list := []any{}
	for _, candidate := range f.repos {
		if strings.HasPrefix(candidate.name, owner+"/") && !candidate.gone {
			list = append(list, f.repoJSON(candidate))
		}
	}
	return list
}

func (f *forge) repoJSON(r *repo) object {
	owner, name, _ := strings.Cut(r.name, "/")
	out := object{"id": 1, "name": name, "full_name": r.name, "owner": object{"login": owner}, "archived": r.archived}
	if f.kind == "forgejo" {
		out["empty"], out["mirror"], out["has_pull_requests"] = r.empty, r.mirror, !r.noPulls
	}
	return out
}

func users(names []string) []any {
	list := []any{}
	for _, name := range names {
		list = append(list, object{"login": name})
	}
	return list
}

// pullJSON follows the services: GitHub reports sizes, commits and conflicts
// only for a single pull request, Forgejo reports sizes in the list too.
func (f *forge) pullJSON(r *repo, p *pull, single bool) object {
	state, updated, web := "open", p.updated, p.url
	if p.merged {
		state = "closed"
	}
	if updated == "" {
		updated = fmt.Sprintf("2026-12-%02dT10:00:00Z", 1+p.number%28)
	}
	if web == "" {
		web = fmt.Sprintf("%s/%s/pull/%d", f.server.URL, r.name, p.number)
	}
	out := object{
		"number": p.number, "title": p.title, "state": state, "draft": p.draft, "html_url": web,
		"user": object{"login": p.author}, "assignee": nil, "assignees": users(p.assignees), "requested_reviewers": []any{},
		"created_at": "2026-11-01T10:00:00Z", "updated_at": updated,
		"head": object{"sha": fmt.Sprintf("head%d", p.number)}, "base": object{"sha": fmt.Sprintf("base%d", p.number)},
	}
	if p.author == "" {
		out["user"] = nil
	}
	if f.kind == "forgejo" {
		out["merge_base"] = fmt.Sprintf("base%d", p.number)
	}
	if f.kind == "forgejo" || single {
		out["additions"], out["deletions"], out["changed_files"], out["mergeable"] = p.additions, p.deletions, p.files, !p.conflict
	}
	if f.kind == "github" && single {
		out["commits"] = p.commits
	}
	return out
}

func (f *forge) reviewJSON(id int, r review) object {
	at := r.at
	if at == "" {
		at = "2026-12-01T10:00:00Z"
	}
	out := object{"id": id, "user": object{"login": r.user}, "state": r.state, "commit_id": r.commit, "submitted_at": at}
	if f.kind == "forgejo" {
		out["state"] = map[string]string{"CHANGES_REQUESTED": "REQUEST_CHANGES", "COMMENTED": "COMMENT"}[r.state]
		if out["state"] == "" {
			out["state"] = r.state
		}
		out["stale"], out["dismissed"] = strings.HasPrefix(r.commit, "old"), r.dismissed || r.state == "DISMISSED"
	}
	return out
}

// page serves one page of a list with the pagination headers of the service.
func (f *forge) page(w http.ResponseWriter, r *http.Request, list []any) {
	query := r.URL.Query()
	sizeKey, limit := "per_page", 100
	if f.kind == "forgejo" {
		sizeKey, limit = "limit", 50
	}
	size, _ := strconv.Atoi(query.Get(sizeKey))
	number, _ := strconv.Atoi(query.Get("page"))
	if size < 1 || number < 1 {
		f.t.Errorf("request without page or size: %s", r.URL)
		size, number = max(size, 1), max(number, 1)
	}
	size = min(size, limit)
	start, end := min((number-1)*size, len(list)), min(number*size, len(list))
	if f.kind == "forgejo" {
		w.Header().Set("X-Total-Count", strconv.Itoa(len(list)))
	}
	if end < len(list) {
		query.Set("page", strconv.Itoa(number+1))
		w.Header().Set("Link", fmt.Sprintf(`<%s%s?%s>; rel="next"`, f.server.URL, r.URL.Path, query.Encode()))
	}
	f.answer(w, r, list[start:end])
}

func (f *forge) answer(w http.ResponseWriter, r *http.Request, payload any) {
	body, err := json.Marshal(payload)
	if err != nil {
		f.t.Error(err)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if f.kind == "github" {
		etag := fmt.Sprintf("%q", strconv.Itoa(len(body))+"-"+strconv.FormatUint(hash(body), 16))
		if r.Header.Get("If-None-Match") == etag {
			f.notModified++
			w.Header().Del("Link") // GitHub leaves it out here
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etag)
	}
	_, _ = w.Write(body)
}

func hash(data []byte) uint64 {
	sum := uint64(14695981039346656037)
	for _, b := range data {
		sum = (sum ^ uint64(b)) * 1099511628211
	}
	return sum
}

// bothForges runs a scenario against each service.
func bothForges(t *testing.T, scenario func(t *testing.T, kind string)) {
	for _, kind := range []string{"github", "forgejo"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			scenario(t, kind)
		})
	}
}

func numbered(count int) []*pull {
	list := make([]*pull, count)
	for index := range list {
		list[index] = &pull{number: index + 1, title: fmt.Sprintf("Change %d", index+1), author: "ann", commits: 1}
	}
	return list
}
