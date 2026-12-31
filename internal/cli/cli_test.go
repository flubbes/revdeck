package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/flubbes/revdeck/internal/board"
	"github.com/flubbes/revdeck/internal/forgejo"
)

func cleanEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"FORGEJO_URL", "FORGEJO_TOKEN", "FORGEJO_ORG", "FORGEJO_TEAM", "FORGEJO_REPOS",
		"GITHUB_URL", "GITHUB_TOKEN", "GH_TOKEN", "GITHUB_ORG", "GITHUB_TEAM", "GITHUB_REPOS",
	} {
		t.Setenv(key, "")
	}
}

type fakeForgejo struct {
	t *testing.T
}

func (f fakeForgejo) write(w http.ResponseWriter, payload any) {
	f.t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		f.t.Errorf("encode response: %v", err)
	}
}

func (f fakeForgejo) handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			f.t.Errorf("read-only violation: %s %s", r.Method, r.URL.Path)
			http.Error(w, "read-only", http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("Authorization") != "token test-token" {
			f.t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		switch r.URL.Path {
		case "/api/v1/orgs/acorn/repos":
			f.write(w, []map[string]any{
				{"id": 1, "name": "alpha", "full_name": "acorn/alpha", "owner": map[string]any{"login": "acorn"}},
				{"id": 2, "name": "beta", "full_name": "acorn/beta", "owner": map[string]any{"login": "acorn"}},
				{"id": 3, "name": "archived", "full_name": "acorn/archived", "owner": map[string]any{"login": "acorn"}, "archived": true},
			})
		case "/api/v1/orgs/acorn/teams":
			f.write(w, []map[string]any{{"id": 7, "name": "Owners"}, {"id": 9, "name": "bots"}})
		case "/api/v1/teams/9/repos":
			f.write(w, []map[string]any{
				{"id": 1, "name": "alpha", "full_name": "acorn/alpha"},
				{"id": 2, "name": "beta", "full_name": "acorn/beta"},
			})
		case "/api/v1/repos/acorn/alpha/pulls":
			if r.URL.Query().Get("state") != "open" {
				f.t.Errorf("state query = %q", r.URL.Query().Get("state"))
			}
			f.write(w, []map[string]any{
				{
					"number": 1, "title": "feat: first", "state": "open",
					"html_url":  "https://example.test/acorn/alpha/pulls/1",
					"user":      map[string]any{"login": "alice"},
					"additions": 10, "deletions": 5, "changed_files": 2,
					"created_at": "2026-12-18T09:00:00Z", "updated_at": "2026-12-18T10:00:00Z",
					"merge_base": "base1", "head": map[string]any{"sha": "head1"},
				},
				{
					"number": 2, "title": "feat: assigned", "state": "open",
					"html_url":            "https://example.test/acorn/alpha/pulls/2",
					"user":                map[string]any{"login": "alice"},
					"assignees":           []map[string]any{{"login": "bob"}},
					"requested_reviewers": []map[string]any{{"login": "carol"}},
					"additions":           2, "deletions": 1, "changed_files": 1,
					"created_at": "2026-12-18T09:30:00Z", "updated_at": "2026-12-18T11:00:00Z",
					"merge_base": "base2", "head": map[string]any{"sha": "head2"},
				},
				{"number": 3, "title": "closed", "state": "closed"},
			})
		case "/api/v1/repos/acorn/beta/pulls":
			f.write(w, []map[string]any{})
		case "/api/v1/repos/acorn/archived/pulls":
			f.t.Errorf("archived repository was queried")
			http.NotFound(w, r)
		case "/api/v1/repos/acorn/alpha/pulls/1/reviews", "/api/v1/repos/acorn/alpha/pulls/2/reviews":
			f.write(w, []map[string]any{})
		case "/api/v1/repos/acorn/alpha/compare/base1...head1":
			f.write(w, map[string]any{"total_commits": 3})
		case "/api/v1/repos/acorn/alpha/compare/base2...head2":
			f.write(w, map[string]any{"total_commits": 1})
		default:
			f.t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}
}

func newFakeServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(fakeForgejo{t: t}.handler())
	t.Cleanup(server.Close)
	return server
}

func newFakeGitHubServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("read-only violation: %s %s", r.Method, r.URL.Path)
			http.Error(w, "read-only", http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		write := func(payload any) {
			if err := json.NewEncoder(w).Encode(payload); err != nil {
				t.Errorf("encode response: %v", err)
			}
		}
		switch r.URL.Path {
		case "/api/v3/repos/acorn/alpha/pulls":
			if r.URL.Query().Get("state") != "open" {
				t.Errorf("state query = %q", r.URL.Query().Get("state"))
			}
			write([]map[string]any{{
				"number": 7, "title": "feat: github support", "state": "open",
				"html_url":   "https://example.test/acorn/alpha/pull/7",
				"user":       map[string]any{"login": "alice"},
				"updated_at": "2026-12-18T10:00:00Z", "head": map[string]any{"sha": "head7"},
			}})
		case "/api/v3/repos/acorn/alpha/pulls/7":
			write(map[string]any{
				"number": 7, "title": "feat: github support", "state": "open",
				"html_url":  "https://example.test/acorn/alpha/pull/7",
				"user":      map[string]any{"login": "alice"},
				"additions": 10, "deletions": 5, "changed_files": 2,
				"mergeable": true, "commits": 3,
				"updated_at": "2026-12-18T10:00:00Z", "created_at": "2026-12-17T10:00:00Z",
				"head": map[string]any{"sha": "head7"}, "base": map[string]any{"sha": "base7"},
			})
		case "/api/v3/repos/acorn/alpha/pulls/7/reviews":
			write([]map[string]any{{
				"id": 1, "user": map[string]any{"login": "bob"}, "state": "APPROVED",
				"commit_id": "head7", "submitted_at": "2026-12-18T09:00:00Z",
			}})
		default:
			t.Errorf("unexpected GitHub request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestOnceOrgOutput(t *testing.T) {
	cleanEnv(t)
	server := newFakeServer(t)
	var out, errOut strings.Builder
	code := Run(context.Background(), []string{
		"fj", "--url", server.URL, "--token", "test-token", "--org", "acorn", "--once", "--no-color",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errOut.String())
	}
	text := out.String()
	if strings.Contains(text, "\x1b[") {
		t.Fatalf("plain output contains ANSI escapes")
	}
	if !strings.Contains(text, "2 open") || !strings.Contains(text, "acorn · 2 Repos") {
		t.Fatalf("header missing in:\n%s", text)
	}
	if strings.Contains(text, "2 Repositories") {
		t.Fatalf("scope duplicated count:\n%s", text)
	}
	if strings.Contains(text, "archived") {
		t.Fatalf("archived repository leaked into output:\n%s", text)
	}
	firstIndex := strings.Index(text, "#1")
	assignedIndex := strings.Index(text, "#2")
	if firstIndex < 0 || assignedIndex < 0 || firstIndex > assignedIndex {
		t.Fatalf("sort order wrong:\n%s", text)
	}
	for _, column := range []string{"STATUS", "REPO", "PR", "TITLE", "ADD", "DEL", "LINES", "COMMITS"} {
		if !strings.Contains(text, column) {
			t.Errorf("header misses %q:\n%s", column, text)
		}
	}
	row := func(needle string) map[string]bool {
		for _, line := range strings.Split(text, "\n") {
			if strings.Contains(line, needle) && !strings.Contains(line, "revdeck") {
				fields := map[string]bool{}
				for _, field := range strings.Fields(line) {
					fields[field] = true
				}
				return fields
			}
		}
		t.Fatalf("no row contains %q:\n%s", needle, text)
		return nil
	}
	row1 := row("#1")
	for _, want := range []string{"●", "new", "+10", "−5", "15", "3", "@alice"} {
		if !row1[want] {
			t.Errorf("row #1 misses %q: %v", want, row1)
		}
	}
	row2 := row("#2")
	for _, want := range []string{"⠋", "in", "review", "+2", "−1", "3", "1", "→", "@bob"} {
		if !row2[want] {
			t.Errorf("row #2 misses %q: %v", want, row2)
		}
	}
	if row2["@carol"] || strings.Contains(text, "@carol") {
		t.Errorf("requested reviewer was treated as assignee:\n%s", text)
	}
}

func TestJSONOutput(t *testing.T) {
	cleanEnv(t)
	server := newFakeServer(t)
	var out, errOut strings.Builder
	code := Run(context.Background(), []string{
		"fj", "--url", server.URL, "--token", "test-token", "--repo", "acorn/alpha", "--json",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errOut.String())
	}
	if strings.Contains(out.String(), "test-token") {
		t.Fatalf("token leaked into output")
	}
	var payload jsonOutput
	if err := json.Unmarshal([]byte(out.String()), &payload); err != nil {
		t.Fatalf("decode JSON: %v\n%s", err, out.String())
	}
	if payload.Scope != "acorn/alpha" || len(payload.Items) != 2 || len(payload.Errors) != 0 {
		t.Fatalf("payload = %+v", payload)
	}
	first := payload.Items[0]
	if first.Number != 1 || first.State != "new" || first.Additions != 10 || first.Deletions != 5 || first.LinesChanged != 15 || first.Commits != 3 {
		t.Errorf("first item = %+v", first)
	}
	second := payload.Items[1]
	if second.Number != 2 || second.State != "in_review_new" || !second.Assigned || second.LinesChanged != 3 || second.Commits != 1 {
		t.Errorf("second item = %+v", second)
	}
	if strings.Join(second.Assignees, ",") != "bob" {
		t.Errorf("assignees = %v (requested reviewer must not count)", second.Assignees)
	}
}

func TestGitHubJSONOutput(t *testing.T) {
	cleanEnv(t)
	server := newFakeGitHubServer(t)
	var out, errOut strings.Builder
	code := Run(context.Background(), []string{
		"gh", "--url", server.URL, "--token", "test-token", "--repo", "acorn/alpha", "--json",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errOut.String())
	}
	var payload jsonOutput
	if err := json.Unmarshal([]byte(out.String()), &payload); err != nil {
		t.Fatalf("decode JSON: %v\n%s", err, out.String())
	}
	if payload.Scope != "acorn/alpha" || len(payload.Items) != 1 || len(payload.Errors) != 0 {
		t.Fatalf("payload = %+v", payload)
	}
	item := payload.Items[0]
	if item.Number != 7 || item.State != "approved" || !item.Approved || item.LinesChanged != 15 || item.Commits != 3 {
		t.Fatalf("item = %+v", item)
	}
	if strings.Join(item.Reviewers, ",") != "bob" || strings.Join(item.Approvers, ",") != "bob" {
		t.Fatalf("reviews = %+v", item)
	}
}

func TestGitHubEnvTokenAndRepositories(t *testing.T) {
	cleanEnv(t)
	server := newFakeGitHubServer(t)
	t.Setenv("GITHUB_URL", server.URL)
	t.Setenv("GH_TOKEN", "test-token")
	t.Setenv("GITHUB_REPOS", "acorn/alpha")
	t.Setenv("GITHUB_ORG", "acorn")
	t.Setenv("GITHUB_TEAM", "acorn/bots")
	var out, errOut strings.Builder
	code := Run(context.Background(), []string{"github", "--once", "--no-color"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "acorn/alpha") || !strings.Contains(out.String(), "#7") || !strings.Contains(out.String(), "✓ approved") {
		t.Fatalf("output:\n%s", out.String())
	}
}

func TestGitHubConnection(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		urlFlag string
		token   string
		wantURL string
		wantTok string
		wantErr string
	}{
		{
			name:    "default github with flag token",
			token:   "flag-token",
			wantURL: "https://github.com",
			wantTok: "flag-token",
		},
		{
			name:    "github token environment",
			env:     map[string]string{"GITHUB_TOKEN": "github-token"},
			wantURL: "https://github.com",
			wantTok: "github-token",
		},
		{
			name:    "gh token takes precedence",
			env:     map[string]string{"GH_TOKEN": "gh-token", "GITHUB_TOKEN": "github-token"},
			wantURL: "https://github.com",
			wantTok: "gh-token",
		},
		{
			name:    "gh token environment",
			env:     map[string]string{"GH_TOKEN": "gh-token"},
			wantURL: "https://github.com",
			wantTok: "gh-token",
		},
		{
			name:    "enterprise url with matching environment token",
			env:     map[string]string{"GITHUB_URL": "https://ghe.example.test", "GH_TOKEN": "env-token"},
			wantURL: "https://ghe.example.test",
			wantTok: "env-token",
		},
		{
			name:    "flag url with flag token",
			urlFlag: "https://ghe.example.test",
			token:   "flag-token",
			wantURL: "https://ghe.example.test",
			wantTok: "flag-token",
		},
		{
			name:    "url differs from configured url",
			env:     map[string]string{"GITHUB_URL": "https://ghe.example.test", "GITHUB_TOKEN": "env-token"},
			urlFlag: "https://evil.example.test",
			wantErr: "differs",
		},
		{
			name:    "inherited token refuses implicit instance switch",
			env:     map[string]string{"GITHUB_TOKEN": "env-token"},
			urlFlag: "https://ghe.example.test",
			wantErr: "differs",
		},
		{
			name:    "missing token",
			wantErr: "GH_TOKEN (or GITHUB_TOKEN) is required",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cleanEnv(t)
			for key, value := range test.env {
				t.Setenv(key, value)
			}
			instance, token, err := connection(githubSpec, test.urlFlag, test.token)
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("instance=%q token=%q err=%v, want error %q", instance, token, err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("connection: %v", err)
			}
			if instance != test.wantURL || token != test.wantTok {
				t.Fatalf("instance=%q token=%q, want %q/%q", instance, token, test.wantURL, test.wantTok)
			}
		})
	}
}

func TestTeamSelection(t *testing.T) {
	cleanEnv(t)
	server := newFakeServer(t)
	var out, errOut strings.Builder
	code := Run(context.Background(), []string{
		"fj", "--url", server.URL, "--token", "test-token", "--org", "acorn", "--team", "bots", "--once", "--no-color",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errOut.String())
	}
	text := out.String()
	if !strings.Contains(text, "acorn/bots · 2 Repos") || !strings.Contains(text, "#1") || !strings.Contains(text, "#2") {
		t.Fatalf("team output:\n%s", text)
	}
}

func TestTeamWithOrgPrefix(t *testing.T) {
	cleanEnv(t)
	server := newFakeServer(t)
	var out, errOut strings.Builder
	code := Run(context.Background(), []string{
		"fj", "--url", server.URL, "--token", "test-token", "--team", "acorn/bots", "--once", "--no-color",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "acorn/bots · 2 Repos") {
		t.Fatalf("output:\n%s", out.String())
	}
}

func TestSelectionFromEnvironmentAndFlags(t *testing.T) {
	tests := []struct {
		name      string
		env       map[string]string
		set       map[string]bool
		orgFlag   string
		teamFlag  string
		repoFlags []string
		want      selection
	}{
		{
			name:    "environment repositories win over team and organization",
			env:     map[string]string{"FORGEJO_REPOS": " acorn/alpha , acorn/beta ", "FORGEJO_TEAM": "acorn/bots", "FORGEJO_ORG": "acorn"},
			orgFlag: "acorn",
			want:    selection{org: "acorn", repos: []string{"acorn/alpha", "acorn/beta"}},
		},
		{
			name:    "environment team uses configured organization",
			env:     map[string]string{"FORGEJO_TEAM": "bots", "FORGEJO_ORG": "acorn"},
			orgFlag: "acorn",
			want:    selection{org: "acorn", team: "bots", teamSelected: true, teamOrg: "acorn"},
		},
		{
			name:    "qualified environment team overrides organization",
			env:     map[string]string{"FORGEJO_TEAM": "other/bots", "FORGEJO_ORG": "acorn"},
			orgFlag: "acorn",
			want:    selection{org: "acorn", team: "bots", teamSelected: true, teamOrg: "other"},
		},
		{
			name:    "environment organization is the default scope",
			env:     map[string]string{"FORGEJO_ORG": "acorn"},
			orgFlag: "acorn",
			set:     map[string]bool{},
			want:    selection{org: "acorn", orgSelected: true},
		},
		{
			name:    "organization flag overrides environment selection",
			env:     map[string]string{"FORGEJO_REPOS": "acorn/alpha", "FORGEJO_TEAM": "acorn/bots", "FORGEJO_ORG": "acorn"},
			set:     map[string]bool{"org": true},
			orgFlag: "acorn",
			want:    selection{org: "acorn", orgSelected: true},
		},
		{
			name:     "team flag overrides environment repositories",
			env:      map[string]string{"FORGEJO_REPOS": "acorn/alpha", "FORGEJO_TEAM": "acorn/bots", "FORGEJO_ORG": "other"},
			set:      map[string]bool{"org": true, "team": true},
			orgFlag:  "acorn",
			teamFlag: "platform",
			want:     selection{org: "acorn", team: "platform", teamSelected: true, teamOrg: "acorn"},
		},
		{
			name:      "repository flags override environment team",
			env:       map[string]string{"FORGEJO_TEAM": "acorn/bots", "FORGEJO_ORG": "acorn"},
			set:       map[string]bool{"repo": true},
			orgFlag:   "acorn",
			repoFlags: []string{"acorn/alpha"},
			want:      selection{org: "acorn", repos: []string{"acorn/alpha"}},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cleanEnv(t)
			for key, value := range test.env {
				t.Setenv(key, value)
			}
			orgFlag := test.orgFlag
			if orgFlag == "" {
				orgFlag = envOrFlag("", "FORGEJO_ORG")
			}
			got := selectionFromFlags("FORGEJO", test.set, orgFlag, test.teamFlag, test.repoFlags)
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("selection = %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestGitHubEnvironmentSelection(t *testing.T) {
	cleanEnv(t)
	t.Setenv("GITHUB_REPOS", " acorn/alpha , acorn/beta ")
	t.Setenv("GITHUB_TEAM", "acorn/bots")
	t.Setenv("GITHUB_ORG", "other")
	got := selectionFromFlags("GITHUB", nil, "acorn", "", nil)
	want := selection{org: "acorn", repos: []string{"acorn/alpha", "acorn/beta"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("selection = %+v, want %+v", got, want)
	}
	cleanEnv(t)
	t.Setenv("GITHUB_TEAM", "bots")
	t.Setenv("GITHUB_ORG", "acorn")
	got = selectionFromFlags("GITHUB", nil, "acorn", "", nil)
	want = selection{org: "acorn", team: "bots", teamSelected: true, teamOrg: "acorn"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("team selection = %+v, want %+v", got, want)
	}
}

func TestEnvRepositoriesWinOverTeam(t *testing.T) {
	cleanEnv(t)
	server := newFakeServer(t)
	t.Setenv("FORGEJO_URL", server.URL)
	t.Setenv("FORGEJO_TOKEN", "test-token")
	t.Setenv("FORGEJO_REPOS", "acorn/alpha")
	t.Setenv("FORGEJO_TEAM", "acorn/bots")
	t.Setenv("FORGEJO_ORG", "acorn")
	var out, errOut strings.Builder
	code := Run(t.Context(), []string{"fj", "--once", "--no-color"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "acorn/alpha") || !strings.Contains(out.String(), "#1") {
		t.Fatalf("output:\n%s", out.String())
	}
}

func TestEnvTeamUsesOrganization(t *testing.T) {
	cleanEnv(t)
	server := newFakeServer(t)
	t.Setenv("FORGEJO_URL", server.URL)
	t.Setenv("FORGEJO_TOKEN", "test-token")
	t.Setenv("FORGEJO_ORG", "acorn")
	t.Setenv("FORGEJO_TEAM", "bots")
	var out, errOut strings.Builder
	code := Run(t.Context(), []string{"fj", "--once", "--no-color"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "acorn/bots · 2 Repos") || !strings.Contains(out.String(), "#1") {
		t.Fatalf("output:\n%s", out.String())
	}
}

func TestExplicitRepositoryOverridesEnvironment(t *testing.T) {
	cleanEnv(t)
	server := newFakeServer(t)
	t.Setenv("FORGEJO_URL", server.URL)
	t.Setenv("FORGEJO_TOKEN", "test-token")
	t.Setenv("FORGEJO_REPOS", "acorn/beta")
	t.Setenv("FORGEJO_TEAM", "acorn/bots")
	t.Setenv("FORGEJO_ORG", "acorn")
	var out, errOut strings.Builder
	code := Run(t.Context(), []string{"fj", "--repo", "acorn/alpha", "--once", "--no-color"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "acorn/alpha") || !strings.Contains(out.String(), "#1") {
		t.Fatalf("output:\n%s", out.String())
	}
}

func TestMissingToken(t *testing.T) {
	cleanEnv(t)
	var out, errOut strings.Builder
	code := Run(context.Background(), []string{"fj", "--once", "--url", "https://example.test"}, &out, &errOut)
	if code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "FORGEJO_TOKEN") {
		t.Fatalf("stderr = %q", errOut.String())
	}
}

func TestUnknownTeam(t *testing.T) {
	cleanEnv(t)
	server := newFakeServer(t)
	var out, errOut strings.Builder
	code := Run(context.Background(), []string{
		"fj", "--url", server.URL, "--token", "test-token", "--team", "acorn/missing", "--once",
	}, &out, &errOut)
	if code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "not found") {
		t.Fatalf("stderr = %q", errOut.String())
	}
}

func TestHelpAndVersion(t *testing.T) {
	cleanEnv(t)
	var out, errOut strings.Builder
	if code := Run(context.Background(), []string{"--help"}, &out, &errOut); code != 0 {
		t.Fatalf("help code = %d", code)
	}
	if !strings.Contains(out.String(), "Usage:") || !strings.Contains(out.String(), "revdeck github") || !strings.Contains(out.String(), "--team") || !strings.Contains(out.String(), "--no-sound") {
		t.Fatalf("help output = %q", out.String())
	}
	for _, subcommand := range []string{"github", "gh", "forgejo", "fj"} {
		out.Reset()
		if code := Run(context.Background(), []string{subcommand, "--help"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "Usage:") {
			t.Fatalf("%s --help: code=%d output=%q", subcommand, code, out.String())
		}
	}
	out.Reset()
	if code := Run(context.Background(), []string{"--version"}, &out, &errOut); code != 0 {
		t.Fatalf("version code = %d", code)
	}
	if !strings.Contains(out.String(), "revdeck "+Version) {
		t.Fatalf("version output = %q", out.String())
	}
	for _, subcommand := range []string{"github", "fj"} {
		out.Reset()
		if code := Run(context.Background(), []string{subcommand, "--version"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "revdeck "+Version) {
			t.Fatalf("%s --version: code=%d output=%q", subcommand, code, out.String())
		}
	}
}

func TestBuildVersionOverride(t *testing.T) {
	old := Version
	t.Cleanup(func() { Version = old })
	Version = "1.2.3"
	if got := buildVersion(); got != "1.2.3" {
		t.Fatalf("buildVersion = %q, want 1.2.3", got)
	}
}

func TestUnexpectedArgument(t *testing.T) {
	cleanEnv(t)
	var out, errOut strings.Builder
	if code := Run(context.Background(), []string{"extra"}, &out, &errOut); code != 2 {
		t.Fatalf("code = %d, want 2", code)
	}
	for _, args := range [][]string{{}, {"--org", "acorn", "--once"}} {
		out.Reset()
		errOut.Reset()
		if code := Run(context.Background(), args, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "subcommand") {
			t.Fatalf("args %v: code=%d stderr=%q", args, code, errOut.String())
		}
	}
}

func TestUsageDoesNotLeakEnvironmentToken(t *testing.T) {
	cleanEnv(t)
	const secret = "do-not-print-this-token"
	t.Setenv("FORGEJO_TOKEN", secret)
	t.Setenv("GITHUB_TOKEN", secret)
	t.Setenv("GH_TOKEN", secret)
	for _, args := range [][]string{{"--help"}, {"--unknown-flag"}, {"gh", "--unknown-flag"}, {"fj", "--unknown-flag"}} {
		var out, errOut strings.Builder
		_ = Run(context.Background(), args, &out, &errOut)
		if strings.Contains(out.String(), secret) || strings.Contains(errOut.String(), secret) {
			t.Fatalf("args %v leaked environment token:\nstdout: %s\nstderr: %s", args, out.String(), errOut.String())
		}
	}
}

func TestDevNullIsNotTerminal(t *testing.T) {
	file, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatalf("open %s: %v", os.DevNull, err)
	}
	defer func() { _ = file.Close() }()
	if isTerminal(file) {
		t.Fatalf("%s must not be treated as a terminal", os.DevNull)
	}
}

func TestStaticWidthFallsBackWithoutTerminalSize(t *testing.T) {
	var out strings.Builder
	if got := staticWidth(&out); got != 120 {
		t.Fatalf("buffer width = %d, want 120", got)
	}
	file, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	defer func() { _ = file.Close() }()
	if got := staticWidth(file); got != 120 {
		t.Fatalf("file width = %d, want 120", got)
	}
}

func TestRunsFromAnyDirectoryWithoutWritingFiles(t *testing.T) {
	cleanEnv(t)
	server := newFakeServer(t)
	dir := t.TempDir()
	t.Chdir(dir)
	var out, errOut strings.Builder
	code := Run(context.Background(), []string{
		"fj", "--url", server.URL, "--token", "test-token", "--org", "acorn", "--once", "--no-color",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "#1") {
		t.Fatalf("output missing pull request:\n%s", out.String())
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("revdeck wrote local files: %v", entries)
	}
}

func TestNoImplicitInstanceOrOrganization(t *testing.T) {
	cleanEnv(t)
	t.Setenv("FORGEJO_TOKEN", "test-token")
	server := newFakeServer(t)
	for _, args := range [][]string{{"fj", "--once", "--org", "acorn"}, {"fj", "--once", "--url", server.URL}} {
		var out, stderr strings.Builder
		if Run(context.Background(), args, &out, &stderr) == 0 || !strings.Contains(stderr.String(), "url is required") && !strings.Contains(stderr.String(), "specify --org") {
			t.Fatalf("unexpected result: %s", stderr.String())
		}
	}
}

func TestCanceledSnapshotIsNotAnEmptySuccess(t *testing.T) {
	cleanEnv(t)
	server := newFakeServer(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, mode := range []string{"--json", "--once"} {
		var out, stderr strings.Builder
		code := Run(ctx, []string{"fj", mode, "--url", server.URL, "--token", "test-token", "--repo", "acorn/alpha"}, &out, &stderr)
		if code == 0 || out.Len() != 0 || !strings.Contains(stderr.String(), "context canceled") {
			t.Fatalf("%s: code=%d stdout=%q stderr=%q", mode, code, out.String(), stderr.String())
		}
	}
}

func TestHelpDoesNotMaskInvalidFlags(t *testing.T) {
	var out, stderr strings.Builder
	if code := Run(t.Context(), []string{"fj", "--interval", "invalid", "--help"}, &out, &stderr); code != 2 {
		t.Fatalf("code = %d, want 2", code)
	}
}

func TestInstanceBoundCredentials(t *testing.T) {
	cleanEnv(t)
	t.Setenv("FORGEJO_URL", "https://example.test")
	t.Setenv("FORGEJO_TOKEN", "dummy")
	t.Setenv("GITHUB_TOKEN", "gh-dummy")
	t.Setenv("GH_TOKEN", "gh-fallback-dummy")
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unexpected request") }))
	defer server.Close()
	var out, stderr strings.Builder
	if Run(t.Context(), []string{"fj", "--url", server.URL, "--org", "acorn", "--once"}, &out, &stderr) == 0 || !strings.Contains(stderr.String(), "differs") {
		t.Fatal(stderr.String())
	}
	for _, target := range []string{"file:///tmp/x", "-a", "https://evil.test", "https://example.test:444", "http://example.test", "https://user@example.test"} {
		if _, err := browserCommand("https://example.test", target); err == nil {
			t.Errorf("accepted %s", target)
		}
	}
	cmd, err := browserCommand("https://example.test", "https://example.test/org/repo/pulls/1")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range cmd.Environ() {
		if strings.HasPrefix(entry, "FORGEJO_TOKEN=") || strings.HasPrefix(entry, "GITHUB_TOKEN=") || strings.HasPrefix(entry, "GH_TOKEN=") {
			t.Fatal("opener inherited token")
		}
	}
}

func TestLiveRepositoryDiscovery(t *testing.T) {
	now := time.Now()
	requests, pullRequests := 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/orgs/acorn/repos":
			requests++
			switch requests {
			case 1:
				_, _ = w.Write([]byte(`[{"full_name":"acorn/new"}]`))
			case 2:
				w.WriteHeader(http.StatusInternalServerError)
			default:
				_, _ = w.Write([]byte("[]"))
			}
		case "/api/v1/repos/acorn/new/pulls":
			pullRequests++
			_, _ = w.Write([]byte("[]"))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()
	client, err := forgejo.New(server.URL, "dummy", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	load := liveLoader(board.Loader{Client: client}, selection{org: "acorn", orgSelected: true}, func() time.Time { return now })
	if got := load(t.Context(), true); got.Scope != "acorn · 1 Repo" || len(got.Errors) > 0 {
		t.Fatal(got)
	}
	if got := load(t.Context(), false); got.Scope != "acorn · 1 Repo" {
		t.Fatal(got)
	}
	now = now.Add(6 * time.Minute)
	if got := load(t.Context(), false); len(got.Errors) != 1 || got.Errors[0].Repository != "discovery" || pullRequests != 3 || got.Scope != "acorn · 1 Repo" {
		t.Fatal(got)
	}
	if got := load(t.Context(), true); got.Scope != "acorn · 0 Repos" {
		t.Fatal(got)
	}
}

func TestDiscoverySkipsRepositoriesWithoutPullRequests(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[
			{"full_name":"acorn/active","has_pull_requests":true},
			{"full_name":"acorn/unreported"},
			{"full_name":"acorn/archived","archived":true},
			{"full_name":"acorn/disabled","has_pull_requests":false},
			{"full_name":"acorn/empty","empty":true,"has_pull_requests":true},
			{"full_name":"acorn/mirror","mirror":true,"has_pull_requests":true}
		]`))
	}))
	defer server.Close()
	client, err := forgejo.New(server.URL, "dummy", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	names := func(sel selection) string {
		repos, _, err := resolveRepositories(t.Context(), client, sel)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, repo := range repos {
			out = append(out, repo.Full())
		}
		return strings.Join(out, " ")
	}
	if got := names(selection{org: "acorn", orgSelected: true}); got != "acorn/active acorn/unreported" {
		t.Errorf("discovered = %q", got)
	}
	if got := names(selection{org: "acorn", orgSelected: true, repos: []string{"disabled"}}); got != "acorn/active acorn/disabled acorn/unreported" {
		t.Errorf("explicit repository must not be filtered: %q", got)
	}
}
