package forgejo

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func testClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("read-only violation: %s %s", r.Method, r.URL.Path)
			http.Error(w, "read-only", http.StatusMethodNotAllowed)
			return
		}
		if got := r.Header.Get("Authorization"); got != "token test-token" {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("Accept"); got != "application/json" {
			t.Errorf("Accept = %q", got)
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

func TestNewAllowsLoopbackHTTP(t *testing.T) {
	for _, raw := range []string{
		"http://127.0.0.1:3000",
		"http://[::1]:3000",
		"http://localhost:3000",
		"http://LOCALHOST.:3000",
		"http://dev.localhost:3000",
	} {
		if _, err := New(raw, "token", nil); err != nil {
			t.Errorf("New(%q): %v", raw, err)
		}
	}
	for _, raw := range []string{"http://localhost.example.test", "http://notlocalhost"} {
		if _, err := New(raw, "token", nil); err == nil {
			t.Errorf("New(%q) succeeded, want error", raw)
		}
	}
}

func TestNewNormalizesURL(t *testing.T) {
	client, err := New("https://example.test/", "token", nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if client.api.BaseURL() != "https://example.test/api/v1" {
		t.Fatalf("baseURL = %q", client.api.BaseURL())
	}
	client, err = New("https://example.test/api/v1/", "token", nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if client.api.BaseURL() != "https://example.test/api/v1" {
		t.Fatalf("baseURL = %q", client.api.BaseURL())
	}
	for _, invalid := range []string{"", "ftp://example.test", "not a url", "https:///missing-host"} {
		if _, err := New(invalid, "token", nil); err == nil {
			t.Errorf("New(%q) succeeded, want error", invalid)
		}
	}
}

func TestListOrgRepositoriesPaginates(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/orgs/acorn/repos" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if r.URL.Query().Get("limit") != "50" {
			t.Errorf("limit = %q", r.URL.Query().Get("limit"))
		}
		switch r.URL.Query().Get("page") {
		case "1":
			repos := make([]Repository, 50)
			for i := range repos {
				repos[i] = Repository{Name: "repo", FullName: "acorn/repo"}
			}
			writeJSON(t, w, repos)
		case "2":
			writeJSON(t, w, []Repository{{Name: "last", FullName: "acorn/last"}})
		default:
			t.Errorf("unexpected page %q", r.URL.Query().Get("page"))
		}
	})
	repos, err := client.ListOrgRepositories(context.Background(), "acorn")
	if err != nil {
		t.Fatalf("ListOrgRepositories: %v", err)
	}
	if len(repos) != 51 || repos[50].Full() != "acorn/last" {
		t.Fatalf("repos = %d, last = %v", len(repos), repos[len(repos)-1])
	}
}

func TestListTeamRepositoriesResolvesTeam(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/orgs/acorn/teams":
			writeJSON(t, w, []Team{{ID: 1, Name: "Owners"}, {ID: 7, Name: "Bots"}})
		case "/api/v1/teams/7/repos":
			writeJSON(t, w, []Repository{{Name: "alpha", FullName: "acorn/alpha"}, {Name: "beta", FullName: "acorn/beta"}})
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	repos, err := client.ListTeamRepositories(context.Background(), "acorn", "bots")
	if err != nil {
		t.Fatalf("ListTeamRepositories: %v", err)
	}
	if len(repos) != 2 || repos[0].Full() != "acorn/alpha" {
		t.Fatalf("repos = %#v", repos)
	}
}

func TestListTeamRepositoriesUnknownTeam(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, []Team{{ID: 1, Name: "Owners"}})
	})
	_, err := client.ListTeamRepositories(context.Background(), "acorn", "missing")
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("err = %v", err)
	}
}

func TestListOpenPullsParsesFieldsAndSkipsClosed(t *testing.T) {
	mergeable := true
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/repos/acorn/meta/pulls" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if r.URL.Query().Get("state") != "open" {
			t.Errorf("state = %q", r.URL.Query().Get("state"))
		}
		writeJSON(t, w, []map[string]any{
			{
				"number":                    137,
				"title":                     "feat: live board",
				"state":                     "open",
				"draft":                     false,
				"html_url":                  "https://example.test/acorn/meta/pulls/137",
				"user":                      map[string]any{"login": "alice"},
				"assignees":                 []map[string]any{{"login": "bob"}},
				"requested_reviewers":       []map[string]any{{"login": "carol"}},
				"requested_reviewers_teams": []map[string]any{{"id": 9, "name": "Reviewers"}},
				"additions":                 22,
				"deletions":                 1,
				"changed_files":             3,
				"mergeable":                 mergeable,
				"created_at":                "2026-12-18T10:00:00Z",
				"updated_at":                "2026-12-18T11:00:00Z",
				"merge_base":                "base-sha",
				"head":                      map[string]any{"sha": "head-sha"},
				"base":                      map[string]any{"sha": "base-tip"},
			},
			{"number": 138, "title": "closed", "state": "closed"},
		})
	})
	repos := Repository{Name: "meta", FullName: "acorn/meta"}
	pulls, err := client.ListOpenPulls(context.Background(), repos)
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
	if pull.Additions != 22 || pull.Deletions != 1 || pull.ChangedFiles != 3 {
		t.Fatalf("diff stats = %d/%d/%d", pull.Additions, pull.Deletions, pull.ChangedFiles)
	}
	if len(pull.Assignees) != 1 || pull.Assignees[0].Login != "bob" || len(pull.RequestedReviewers) != 1 || pull.RequestedReviewers[0].Login != "carol" {
		t.Fatalf("reviewers = %#v", pull)
	}
	if len(pull.RequestedReviewersTeams) != 1 || pull.RequestedReviewersTeams[0].Name != "Reviewers" {
		t.Fatalf("teams = %#v", pull.RequestedReviewersTeams)
	}
	if pull.Mergeable == nil || !*pull.Mergeable || pull.MergeBase != "base-sha" || pull.Head.SHA != "head-sha" {
		t.Fatalf("merge fields = %#v", pull)
	}
	if !pull.UpdatedAt.Equal(time.Date(2026, 12, 18, 11, 0, 0, 0, time.UTC)) {
		t.Fatalf("updated_at = %v", pull.UpdatedAt)
	}
}

func TestListReviewsParsesReviewFields(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/repos/acorn/meta/pulls/7/reviews" {
			t.Errorf("path = %q", r.URL.Path)
		}
		writeJSON(t, w, []map[string]any{
			{
				"id":           11,
				"user":         map[string]any{"login": "robin"},
				"state":        "APPROVED",
				"official":     true,
				"dismissed":    false,
				"submitted_at": "2026-12-18T10:00:00Z",
			},
		})
	})
	reviews, err := client.ListReviews(context.Background(), Repository{FullName: "acorn/meta"}, 7)
	if err != nil {
		t.Fatalf("ListReviews: %v", err)
	}
	if len(reviews) != 1 || reviews[0].State != "APPROVED" || !reviews[0].Official || reviews[0].SubmittedAt == nil {
		t.Fatalf("reviews = %#v", reviews)
	}
}

func TestCommitCountUsesCompare(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/repos/acorn/meta/compare/base-sha...head-sha" {
			t.Errorf("path = %q", r.URL.Path)
		}
		writeJSON(t, w, map[string]any{"total_commits": 4})
	})
	count, err := client.CommitCount(context.Background(), Repository{FullName: "acorn/meta"}, Pull{
		Number:    7,
		MergeBase: "base-sha",
		Head: struct {
			SHA string `json:"sha"`
		}{SHA: "head-sha"},
	})
	if err != nil {
		t.Fatalf("CommitCount: %v", err)
	}
	if count != 4 {
		t.Fatalf("count = %d, want 4", count)
	}
}

func TestCommitCountFallsBackToCommitsEndpoint(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/repos/acorn/meta/compare/base-sha...head-sha":
			w.WriteHeader(http.StatusNotFound)
			writeJSON(t, w, map[string]any{"message": "not found"})
		case "/api/v1/repos/acorn/meta/pulls/7/commits":
			writeJSON(t, w, []map[string]any{{"sha": "a"}, {"sha": "b"}})
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
		}
	})
	count, err := client.CommitCount(context.Background(), Repository{FullName: "acorn/meta"}, Pull{
		Number:    7,
		MergeBase: "base-sha",
		Head: struct {
			SHA string `json:"sha"`
		}{SHA: "head-sha"},
	})
	if err != nil {
		t.Fatalf("CommitCount: %v", err)
	}
	if count != 2 {
		t.Fatalf("count = %d, want 2", count)
	}
}

func TestCommitCountReturnsAuthErrorWithoutFallback(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		writeJSON(t, w, map[string]any{"message": "unauthorized"})
	})
	_, err := client.CommitCount(context.Background(), Repository{FullName: "acorn/meta"}, Pull{
		Number:    7,
		MergeBase: "base-sha",
		Head: struct {
			SHA string `json:"sha"`
		}{SHA: "head-sha"},
	})
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusUnauthorized {
		t.Fatalf("err = %v", err)
	}
}

func TestHTTP403HTMLPageIsNotEchoed(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("<!DOCTYPE html><html lang=\"en\"><head><title>Forbidden</title><style>body{color:red}</style></head><body>Access is forbidden</body></html>"))
	})
	_, err := client.ListOrgRepositories(context.Background(), "acorn")
	if err == nil {
		t.Fatalf("expected error")
	}
	text := err.Error()
	if !strings.Contains(text, "403 Forbidden") {
		t.Fatalf("error = %q", text)
	}
	if strings.Contains(text, "<html") || strings.Contains(text, "<style") || strings.Contains(text, "Access is forbidden") {
		t.Fatalf("HTML error body leaked into error: %q", text)
	}
	if !strings.Contains(text, "check token") || len(text) > 250 {
		t.Fatalf("error = %q (len %d)", text, len(text))
	}
}

func TestHTTPPlainTextErrorIsCollapsedAndBounded(t *testing.T) {
	long := strings.Repeat("upstream unavailable\n", 50)
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(long))
	})
	_, err := client.ListOpenPulls(context.Background(), Repository{FullName: "acorn/meta"})
	if err == nil {
		t.Fatalf("expected error")
	}
	text := err.Error()
	if strings.Contains(text, "\n") {
		t.Fatalf("error contains newline: %q", text)
	}
	if len([]rune(text)) > 320 {
		t.Fatalf("error is not bounded: %d runes", len([]rune(text)))
	}
}

func TestHTTPErrorIncludesStatusAndMessage(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		writeJSON(t, w, map[string]any{"message": "forbidden"})
	})
	_, err := client.ListOpenPulls(context.Background(), Repository{FullName: "acorn/meta"})
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) {
		t.Fatalf("err = %T %v", err, err)
	}
	text := err.Error()
	if !strings.Contains(text, "403") || !strings.Contains(text, "forbidden") {
		t.Fatalf("error = %q", text)
	}
	if strings.Contains(text, "test-token") {
		t.Fatalf("error leaks token: %q", text)
	}
}

func TestListPagesBuildsQueryWithoutMutatingCaller(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("state") != "open" || r.URL.Query().Get("page") != "1" {
			t.Errorf("query = %v", r.URL.Query())
		}
		writeJSON(t, w, []Pull{})
	})
	query := url.Values{"state": {"open"}}
	_, err := listPages[Pull](context.Background(), client, "/repos/acorn/meta/pulls", query)
	if err != nil {
		t.Fatalf("listPages: %v", err)
	}
	if got := query.Encode(); got != "state=open" {
		t.Fatalf("caller query mutated: %q", got)
	}
}

func TestOriginAndTokenPrivacy(t *testing.T) {
	for _, raw := range []string{"http://example.test", "https://user:test-token@example.test", "https://example.test/?key=test-token", "https://example.test/#test-token"} {
		if _, err := New(raw, "test-token", nil); err == nil || strings.Contains(err.Error(), "test-token") {
			t.Fatal("unsafe URL accepted or echoed")
		}
	}
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/next" {
			t.Error("followed redirect")
		}
		w.Header().Set("Location", "/next")
		http.Error(w, r.Header.Get("Authorization"), http.StatusFound)
	})
	_, err := client.ListOrgRepositories(context.Background(), "acorn")
	if err == nil || strings.Contains(err.Error(), "test-token") {
		t.Fatal("redirect accepted or token exposed")
	}
}

func TestCommitCountCachesOnlySuccessfulComparisons(t *testing.T) {
	var calls int
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		writeJSON(t, w, map[string]int{"total_commits": calls})
	})
	repo := Repository{FullName: "acorn/alpha"}
	pull := Pull{MergeBase: "base"}
	pull.Head.SHA = "head"
	if _, err := client.CommitCount(t.Context(), repo, pull); err == nil {
		t.Fatal("expected failure")
	}
	check := func(want int) {
		t.Helper()
		if got, err := client.CommitCount(t.Context(), repo, pull); err != nil || got != want {
			t.Fatalf("got %d, %v; want %d", got, err, want)
		}
	}
	check(2)
	check(2)
	pull.Head.SHA = "new"
	check(3)
	pull.MergeBase = "other"
	check(4)
	repo.FullName = "acorn/beta"
	check(5)
}

func TestRedactDecodedErrorBeforeTruncation(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"` + strings.Repeat("x", 195) + `test-\u0074oken"}`))
	})
	_, err := client.ListOrgRepositories(t.Context(), "acorn")
	if err == nil || strings.Contains(err.Error(), "test-") {
		t.Fatal("expected redacted error")
	}
}

func TestErrorMessagesStripTerminalControls(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		body        string
	}{
		{
			name:        "json",
			contentType: "application/json",
			body:        `{"message":"denied\nnext \u001b[31mred\u001b[0m\u009b2J"}`,
		},
		{
			name:        "plain",
			contentType: "text/plain",
			body:        "denied\nnext \x1b[31mred\x1b[0m\u009b2J",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", test.contentType)
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(test.body))
			})
			_, err := client.ListOpenPulls(t.Context(), Repository{FullName: "acorn/meta"})
			if err == nil {
				t.Fatal("expected error")
			}
			text := err.Error()
			for _, bad := range []string{"\n", "\r", "\t", "\x1b", "\u009b"} {
				if strings.Contains(text, bad) {
					t.Fatalf("error contains control %q: %q", bad, text)
				}
			}
			if !strings.Contains(text, "denied next") {
				t.Fatalf("error lost message: %q", text)
			}
		})
	}
}

func TestShortPageWithNextLink(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("page") {
		case "1":
			w.Header().Set("Link", `<https://example.test/repos?page=2>; rel="next"`)
			writeJSON(t, w, []Repository{{Name: "first"}})
		case "2":
			writeJSON(t, w, []Repository{{Name: "last"}})
		default:
			t.Errorf("unexpected page %s", r.URL)
		}
	})
	repos, err := client.ListOrgRepositories(t.Context(), "acorn")
	if err != nil || len(repos) != 2 || repos[1].Name != "last" {
		t.Fatalf("repos=%v err=%v", repos, err)
	}
}
