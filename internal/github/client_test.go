package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flubbes/revdeck/internal/provider"
)

func testClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("read-only violation: %s %s", r.Method, r.URL.Path)
			http.Error(w, "read-only", http.StatusMethodNotAllowed)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("Accept"); got != "application/vnd.github+json" {
			t.Errorf("Accept = %q", got)
		}
		if got := r.Header.Get("X-GitHub-Api-Version"); got != apiVersion {
			t.Errorf("X-GitHub-Api-Version = %q", got)
		}
		if got := r.Header.Get("User-Agent"); got != "revdeck" {
			t.Errorf("User-Agent = %q", got)
		}
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	client, err := New(server.URL, "test-token", server.Client())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return client
}

func writeJSON(t *testing.T, w http.ResponseWriter, payload any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		t.Errorf("encode response: %v", err)
	}
}

func TestNewNormalizesURL(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"https://github.com", "https://api.github.com"},
		{"https://github.com/", "https://api.github.com"},
		{"https://ghe.example.test", "https://ghe.example.test/api/v3"},
		{"https://ghe.example.test/api/v3/", "https://ghe.example.test/api/v3"},
		{"http://127.0.0.1:8080", "http://127.0.0.1:8080/api/v3"},
		{"http://[::1]:8080", "http://[::1]:8080/api/v3"},
		{"http://localhost:3000", "http://localhost:3000/api/v3"},
		{"http://dev.localhost:3000", "http://dev.localhost:3000/api/v3"},
	}
	for _, test := range tests {
		client, err := New(test.input, "token", nil)
		if err != nil {
			t.Fatalf("New(%q): %v", test.input, err)
		}
		if client.api.BaseURL() != test.want {
			t.Errorf("New(%q) baseURL = %q, want %q", test.input, client.api.BaseURL(), test.want)
		}
	}
	for _, invalid := range []string{
		"", "ftp://example.test", "not a url", "https:///missing-host",
		"http://example.test", "http://localhost.example.test", "http://notlocalhost",
		"https://user:test-token@example.test",
		"https://example.test/?key=test-token", "https://example.test/#test-token",
	} {
		if _, err := New(invalid, "test-token", nil); err == nil || strings.Contains(err.Error(), "test-token") {
			t.Errorf("New(%q) = %v, want sanitized error", invalid, err)
		}
	}
}

func TestListOrgRepositoriesFallsBackToOwnUser(t *testing.T) {
	var paths []string
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		switch r.URL.Path {
		case "/api/v3/orgs/acorn/repos":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			writeJSON(t, w, map[string]any{"message": "Not Found"})
		case "/api/v3/user":
			writeJSON(t, w, map[string]any{"login": "acorn"})
		case "/api/v3/user/repos":
			if r.URL.Query().Get("affiliation") != "owner" || r.URL.Query().Get("per_page") != "100" || r.URL.Query().Get("page") != "1" {
				t.Errorf("query = %v", r.URL.Query())
			}
			writeJSON(t, w, []map[string]any{
				{"id": 1, "name": "revdeck", "full_name": "acorn/revdeck"},
			})
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	repos, err := client.ListOrgRepositories(context.Background(), "acorn")
	if err != nil {
		t.Fatalf("ListOrgRepositories: %v", err)
	}
	if len(repos) != 1 || repos[0].Full() != "acorn/revdeck" {
		t.Fatalf("repos = %#v", repos)
	}
	wantPaths := []string{"/api/v3/orgs/acorn/repos", "/api/v3/user", "/api/v3/user/repos"}
	if len(paths) != len(wantPaths) {
		t.Fatalf("paths = %v", paths)
	}
	for index := range wantPaths {
		if paths[index] != wantPaths[index] {
			t.Fatalf("paths = %v, want %v", paths, wantPaths)
		}
	}
}

func TestListOrgRepositoriesFallsBackToOtherUser(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/orgs/acorn/repos":
			w.WriteHeader(http.StatusNotFound)
			writeJSON(t, w, map[string]any{"message": "Not Found"})
		case "/api/v3/user":
			writeJSON(t, w, map[string]any{"login": "someone-else"})
		case "/api/v3/users/acorn/repos":
			writeJSON(t, w, []map[string]any{
				{"id": 1, "name": "revdeck", "full_name": "acorn/revdeck"},
			})
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	repos, err := client.ListOrgRepositories(context.Background(), "acorn")
	if err != nil || len(repos) != 1 || repos[0].Full() != "acorn/revdeck" {
		t.Fatalf("repos = %#v, err = %v", repos, err)
	}
}

func TestListOrgRepositoriesPaginatesWithLink(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/orgs/acorn/repos" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if r.URL.Query().Get("per_page") != "100" {
			t.Errorf("per_page = %q", r.URL.Query().Get("per_page"))
		}
		switch r.URL.Query().Get("page") {
		case "1":
			w.Header().Set("Link", `<https://api.github.com/orgs/acorn/repos?page=2>; rel="next"`)
			writeJSON(t, w, []map[string]any{{"name": "first", "full_name": "acorn/first"}})
		case "2":
			writeJSON(t, w, []map[string]any{{"name": "last", "full_name": "acorn/last"}})
		default:
			t.Errorf("unexpected page %q", r.URL.Query().Get("page"))
		}
	})
	repos, err := client.ListOrgRepositories(context.Background(), "acorn")
	if err != nil {
		t.Fatalf("ListOrgRepositories: %v", err)
	}
	if len(repos) != 2 || repos[0].Full() != "acorn/first" || repos[1].Full() != "acorn/last" {
		t.Fatalf("repos = %#v", repos)
	}
}

func TestListPagesRejectsEmptyNextPage(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("page") {
		case "1":
			w.Header().Set("Link", `<https://api.github.com/orgs/acorn/repos?page=2>; rel="next"`)
			writeJSON(t, w, []map[string]any{{"name": "first", "full_name": "acorn/first"}})
		case "2":
			w.Header().Set("Link", `<https://api.github.com/orgs/acorn/repos?page=3>; rel="next"`)
			writeJSON(t, w, []map[string]any{})
		default:
			t.Errorf("unexpected page %q", r.URL.Query().Get("page"))
		}
	})
	if _, err := client.ListOrgRepositories(context.Background(), "acorn"); err == nil || !strings.Contains(err.Error(), "empty intermediate page") {
		t.Fatalf("err = %v", err)
	}
}

func TestListTeamRepositoriesResolvesTeam(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/orgs/acorn/teams":
			writeJSON(t, w, []map[string]any{
				{"id": 1, "name": "Owners", "slug": "owners"},
				{"id": 2, "name": "Bots", "slug": "bots"},
			})
		case "/api/v3/orgs/acorn/teams/bots/repos":
			writeJSON(t, w, []map[string]any{
				{"name": "alpha", "full_name": "acorn/alpha"},
				{"name": "beta", "full_name": "acorn/beta"},
			})
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	repos, err := client.ListTeamRepositories(context.Background(), "acorn", "Bots")
	if err != nil {
		t.Fatalf("ListTeamRepositories: %v", err)
	}
	if len(repos) != 2 || repos[0].Full() != "acorn/alpha" || repos[1].Full() != "acorn/beta" {
		t.Fatalf("repos = %#v", repos)
	}
	if _, err := client.ListTeamRepositories(context.Background(), "acorn", "missing"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("unknown team err = %v", err)
	}
}

func TestListOpenPullsParsesFieldsAndSkipsClosed(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/repos/acorn/meta/pulls" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if r.URL.Query().Get("state") != "open" {
			t.Errorf("state = %q", r.URL.Query().Get("state"))
		}
		writeJSON(t, w, []map[string]any{
			{
				"number": 137, "title": "feat: live board", "state": "open", "draft": false,
				"html_url":            "https://example.test/acorn/meta/pull/137",
				"user":                map[string]any{"login": "alice"},
				"assignees":           []map[string]any{{"login": "bob"}},
				"assignee":            map[string]any{"login": "bob"},
				"requested_reviewers": []map[string]any{{"login": "carol"}},
				"created_at":          "2026-12-18T10:00:00Z", "updated_at": "2026-12-18T11:00:00Z",
				"head": map[string]any{"sha": "head-sha"}, "base": map[string]any{"sha": "base-sha"},
			},
			{"number": 138, "title": "closed", "state": "closed"},
		})
	})
	repo := provider.Repository{Name: "meta", FullName: "acorn/meta"}
	pulls, err := client.ListOpenPulls(context.Background(), repo)
	if err != nil {
		t.Fatalf("ListOpenPulls: %v", err)
	}
	if len(pulls) != 1 {
		t.Fatalf("pulls = %d, want 1", len(pulls))
	}
	pull := pulls[0]
	if pull.Number != 137 || pull.Title != "feat: live board" || pull.User.Login != "alice" {
		t.Fatalf("pull = %#v", pull)
	}
	if len(pull.Assignees) != 1 || pull.Assignees[0].Login != "bob" || len(pull.RequestedReviewers) != 1 || pull.RequestedReviewers[0].Login != "carol" {
		t.Fatalf("reviewers = %#v", pull)
	}
	if pull.Head.SHA != "head-sha" || pull.Base.SHA != "base-sha" || !pull.UpdatedAt.Equal(time.Date(2026, 12, 18, 11, 0, 0, 0, time.UTC)) {
		t.Fatalf("pull fields = %#v", pull)
	}
}

func TestLoadPullFetchesDetailsReviewsAndNormalizes(t *testing.T) {
	mergeable := true
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/repos/acorn/meta/pulls/7":
			writeJSON(t, w, map[string]any{
				"number": 7, "title": "feat: github", "state": "open", "draft": false,
				"html_url":  "https://example.test/acorn/meta/pull/7",
				"user":      map[string]any{"login": "author"},
				"assignees": []map[string]any{{"login": "bob"}},
				"additions": 22, "deletions": 1, "changed_files": 3,
				"mergeable": mergeable, "commits": 4,
				"created_at": "2026-12-17T10:00:00Z", "updated_at": "2026-12-18T10:00:00Z",
				"head": map[string]any{"sha": "head-sha"}, "base": map[string]any{"sha": "base-sha"},
			})
		case "/api/v3/repos/acorn/meta/pulls/7/reviews":
			writeJSON(t, w, []map[string]any{
				{"id": 1, "user": map[string]any{"login": "alice"}, "state": "APPROVED", "commit_id": "old-sha", "submitted_at": "2026-12-18T09:00:00Z"},
				{"id": 2, "user": map[string]any{"login": "bob"}, "state": "APPROVED", "commit_id": "head-sha", "submitted_at": "2026-12-18T09:10:00Z"},
				{"id": 3, "user": map[string]any{"login": "carol"}, "state": "CHANGES_REQUESTED", "commit_id": "head-sha", "submitted_at": "2026-12-18T09:20:00Z"},
				{"id": 4, "user": map[string]any{"login": "dave"}, "state": "COMMENTED", "commit_id": "head-sha", "submitted_at": "2026-12-18T09:30:00Z"},
				{"id": 5, "user": map[string]any{"login": "erin"}, "state": "DISMISSED", "commit_id": "head-sha", "submitted_at": "2026-12-18T09:40:00Z"},
				{"id": 6, "user": map[string]any{"login": "frank"}, "state": "PENDING", "commit_id": "head-sha"},
			})
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	repo := provider.Repository{Name: "meta", FullName: "acorn/meta"}
	details, err := client.LoadPull(context.Background(), repo, provider.Pull{Number: 7})
	if err != nil {
		t.Fatalf("LoadPull: %v", err)
	}
	if details.Pull.Additions != 22 || details.Pull.Deletions != 1 || details.Pull.ChangedFiles != 3 || details.Pull.Mergeable == nil || !*details.Pull.Mergeable || details.Commits != 4 {
		t.Fatalf("pull details = %#v commits=%d", details.Pull, details.Commits)
	}
	if details.Pull.Head.SHA != "head-sha" || details.Pull.Base.SHA != "base-sha" {
		t.Fatalf("refs = %#v", details.Pull)
	}
	if len(details.Reviews) != 6 {
		t.Fatalf("reviews = %d", len(details.Reviews))
	}
	byUser := map[string]provider.Review{}
	for _, review := range details.Reviews {
		byUser[review.User.Login] = review
	}
	if byUser["alice"].State != "APPROVED" || !byUser["alice"].Stale {
		t.Errorf("alice = %#v", byUser["alice"])
	}
	if byUser["bob"].State != "APPROVED" || byUser["bob"].Stale {
		t.Errorf("bob = %#v", byUser["bob"])
	}
	if byUser["carol"].State != "REQUEST_CHANGES" {
		t.Errorf("carol = %#v", byUser["carol"])
	}
	if byUser["dave"].State != "COMMENT" {
		t.Errorf("dave = %#v", byUser["dave"])
	}
	if byUser["erin"].State != "DISMISSED" || !byUser["erin"].Dismissed {
		t.Errorf("erin = %#v", byUser["erin"])
	}
	if byUser["frank"].State != "PENDING" {
		t.Errorf("frank = %#v", byUser["frank"])
	}
}

func TestHTTPErrorRedactsTokenAndControls(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"denied\nnext test-token \u001b[31mred\u001b[0m"}`))
	})
	_, err := client.ListOpenPulls(context.Background(), provider.Repository{FullName: "acorn/meta"})
	if err == nil {
		t.Fatal("expected error")
	}
	text := err.Error()
	for _, bad := range []string{"test-token", "\n", "\x1b"} {
		if strings.Contains(text, bad) {
			t.Fatalf("error contains %q: %q", bad, text)
		}
	}
	if !strings.Contains(text, "403 Forbidden") || !strings.Contains(text, "[redacted]") {
		t.Fatalf("error = %q", text)
	}
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v3/redirected" {
			t.Error("followed redirect")
		}
		w.Header().Set("Location", "/api/v3/redirected")
		http.Error(w, r.Header.Get("Authorization"), http.StatusFound)
	})
	_, err := client.ListOrgRepositories(context.Background(), "acorn")
	if err == nil || strings.Contains(err.Error(), "test-token") {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(err.Error(), "302 Found") {
		t.Fatalf("err = %v", err)
	}
}

func TestRepoPathEscapesComponents(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/api/v3/repos/acorn/meta%20repo/pulls" {
			t.Errorf("escaped path = %q", r.URL.EscapedPath())
		}
		if r.URL.Query().Get("state") != "open" {
			t.Errorf("state = %q", r.URL.Query().Get("state"))
		}
		writeJSON(t, w, []map[string]any{})
	})
	if _, err := client.ListOpenPulls(context.Background(), provider.Repository{FullName: "acorn/meta repo"}); err != nil {
		t.Fatalf("ListOpenPulls: %v", err)
	}
}
