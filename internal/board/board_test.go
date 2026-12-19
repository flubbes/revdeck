package board

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/flubbes/revdeck/internal/forgejo"
)

func TestClassifyReviews(t *testing.T) {
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	at := func(minutes int) *time.Time {
		value := base.Add(time.Duration(minutes) * time.Minute)
		return &value
	}
	tests := []struct {
		name         string
		reviews      []forgejo.Review
		wantReviewed bool
		wantApproved bool
		wantRev      []string
		wantApp      []string
	}{
		{
			name: "no reviews",
		},
		{
			name:         "request only is not a review",
			reviews:      []forgejo.Review{{ID: 1, User: forgejo.User{Login: "alice"}, State: "REQUEST_REVIEW"}},
			wantReviewed: false,
		},
		{
			name:         "pending is not a review",
			reviews:      []forgejo.Review{{ID: 1, User: forgejo.User{Login: "alice"}, State: "PENDING"}},
			wantReviewed: false,
		},
		{
			name:         "comment reviews but does not approve",
			reviews:      []forgejo.Review{{ID: 1, User: forgejo.User{Login: "alice"}, State: "COMMENT", SubmittedAt: at(1)}},
			wantReviewed: true,
			wantRev:      []string{"alice"},
		},
		{
			name:         "approved",
			reviews:      []forgejo.Review{{ID: 1, User: forgejo.User{Login: "alice"}, State: "APPROVED", SubmittedAt: at(1)}},
			wantReviewed: true,
			wantApproved: true,
			wantRev:      []string{"alice"},
			wantApp:      []string{"alice"},
		},
		{
			name: "comment after approval keeps approval",
			reviews: []forgejo.Review{
				{ID: 1, User: forgejo.User{Login: "alice"}, State: "APPROVED", SubmittedAt: at(1)},
				{ID: 2, User: forgejo.User{Login: "alice"}, State: "COMMENT", SubmittedAt: at(2)},
			},
			wantReviewed: true,
			wantApproved: true,
			wantRev:      []string{"alice"},
			wantApp:      []string{"alice"},
		},
		{
			name: "request changes after approval wins",
			reviews: []forgejo.Review{
				{ID: 1, User: forgejo.User{Login: "alice"}, State: "APPROVED", SubmittedAt: at(1)},
				{ID: 2, User: forgejo.User{Login: "alice"}, State: "REQUEST_CHANGES", SubmittedAt: at(2)},
			},
			wantReviewed: true,
			wantApproved: false,
			wantRev:      []string{"alice"},
		},
		{
			name: "approval after request changes wins",
			reviews: []forgejo.Review{
				{ID: 1, User: forgejo.User{Login: "alice"}, State: "REQUEST_CHANGES", SubmittedAt: at(1)},
				{ID: 2, User: forgejo.User{Login: "alice"}, State: "APPROVED", SubmittedAt: at(2)},
			},
			wantReviewed: true,
			wantApproved: true,
			wantRev:      []string{"alice"},
			wantApp:      []string{"alice"},
		},
		{
			name: "out of order timestamps use newer review",
			reviews: []forgejo.Review{
				{ID: 1, User: forgejo.User{Login: "alice"}, State: "REQUEST_CHANGES", SubmittedAt: at(5)},
				{ID: 2, User: forgejo.User{Login: "alice"}, State: "APPROVED", SubmittedAt: at(1)},
			},
			wantReviewed: true,
			wantApproved: false,
			wantRev:      []string{"alice"},
		},
		{
			name: "dismissed approval is not an approval",
			reviews: []forgejo.Review{{
				ID: 1, User: forgejo.User{Login: "alice"}, State: "APPROVED", Dismissed: true, SubmittedAt: at(1),
			}},
			wantReviewed: true,
			wantApproved: false,
			wantRev:      []string{"alice"},
		},
		{
			name: "approval plus request changes from another reviewer is not approved",
			reviews: []forgejo.Review{
				{ID: 1, User: forgejo.User{Login: "alice"}, State: "APPROVED", SubmittedAt: at(1)},
				{ID: 2, User: forgejo.User{Login: "bob"}, State: "REQUEST_CHANGES", SubmittedAt: at(2)},
			},
			wantReviewed: true,
			wantApproved: false,
			wantRev:      []string{"alice", "bob"},
			wantApp:      []string{"alice"},
		},
		{
			name: "two approvals",
			reviews: []forgejo.Review{
				{ID: 1, User: forgejo.User{Login: "bob"}, State: "APPROVED", SubmittedAt: at(1)},
				{ID: 2, User: forgejo.User{Login: "alice"}, State: "APPROVED", SubmittedAt: at(2)},
			},
			wantReviewed: true,
			wantApproved: true,
			wantRev:      []string{"alice", "bob"},
			wantApp:      []string{"alice", "bob"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			item := NewItem(forgejo.Repository{}, forgejo.Pull{}, test.reviews, 0)
			reviewers, approvers, approved, reviewed := item.Reviewers, item.Approvers, item.Approved, item.Reviewed()
			if reviewed != test.wantReviewed || approved != test.wantApproved {
				t.Fatalf("reviewed=%v approved=%v, want %v/%v", reviewed, approved, test.wantReviewed, test.wantApproved)
			}
			if !reflect.DeepEqual(reviewers, test.wantRev) {
				t.Errorf("reviewers = %v, want %v", reviewers, test.wantRev)
			}
			if !reflect.DeepEqual(approvers, test.wantApp) {
				t.Errorf("approvers = %v, want %v", approvers, test.wantApp)
			}
		})
	}
}

func TestNewItemCollectsAssigneesAndState(t *testing.T) {
	mergeable := false
	repo := forgejo.Repository{Name: "meta", FullName: "acorn/meta"}
	pull := forgejo.Pull{
		Number:    137,
		Title:     "feat: board",
		HTMLURL:   "https://example.test/acorn/meta/pulls/137",
		User:      forgejo.User{Login: "author"},
		Additions: 22,
		Deletions: 1,
		Mergeable: &mergeable,
		Assignee:  &forgejo.User{Login: "bob"},
		Assignees: []forgejo.User{{Login: "alice"}, {Login: "bob"}, {Login: "alice"}},
		RequestedReviewers: []forgejo.User{
			{Login: "carol"},
			{Login: "alice"},
		},
		RequestedReviewersTeams: []forgejo.Team{{ID: 1, Name: "Reviewers"}},
		UpdatedAt:               time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC),
	}
	item := NewItem(repo, pull, nil, 4)
	if item.Owner != "acorn" || item.RepoName != "meta" || item.Repository != "acorn/meta" {
		t.Fatalf("repo fields = %#v", item)
	}
	if !reflect.DeepEqual(item.Assignees, []string{"alice", "bob"}) {
		t.Errorf("assignees = %v (requested reviewers must be ignored)", item.Assignees)
	}
	if !item.Assigned() || item.Reviewed() || item.Approved || item.State() != InReviewNew {
		t.Errorf("flags/state = assigned:%v reviewed:%v approved:%v state:%v", item.Assigned(), item.Reviewed(), item.Approved, item.State())
	}
	if item.LinesChanged() != 23 || item.Commits != 4 {
		t.Errorf("lines=%d commits=%d", item.LinesChanged(), item.Commits)
	}
	if item.Mergeable == nil || *item.Mergeable {
		t.Errorf("mergeable = %v", item.Mergeable)
	}
	if item.Key() != "acorn/meta#137" {
		t.Errorf("key = %q", item.Key())
	}
}

func TestNewItemStates(t *testing.T) {
	repo := forgejo.Repository{FullName: "acorn/meta"}
	comment := []forgejo.Review{{ID: 1, User: forgejo.User{Login: "alice"}, State: "COMMENT"}}
	approval := []forgejo.Review{{ID: 1, User: forgejo.User{Login: "alice"}, State: "APPROVED"}}
	assigned := []forgejo.User{{Login: "bob"}}
	requested := []forgejo.User{{Login: "carol"}}
	requestedTeams := []forgejo.Team{{ID: 1, Name: "Reviewers"}}
	tests := []struct {
		name    string
		pull    forgejo.Pull
		reviews []forgejo.Review
		want    State
	}{
		{name: "fresh", want: New},
		{name: "reviewed", reviews: comment, want: Reviewed},
		{name: "own comment is not a review", pull: forgejo.Pull{User: forgejo.User{Login: "Alice"}}, reviews: comment, want: New},
		{name: "own comment while assigned", pull: forgejo.Pull{User: forgejo.User{Login: "alice"}, Assignees: assigned}, reviews: comment, want: InReviewNew},
		{name: "in review new", pull: forgejo.Pull{Assignees: assigned}, want: InReviewNew},
		{name: "in review reviewed", pull: forgejo.Pull{Assignees: assigned}, reviews: comment, want: InReviewReviewed},
		{name: "approved", reviews: approval, want: Approved},
		{name: "approved in review", pull: forgejo.Pull{Assignees: assigned}, reviews: approval, want: ApprovedInReview},
		{
			name: "requested reviewers are not assigned",
			pull: forgejo.Pull{RequestedReviewers: requested, RequestedReviewersTeams: requestedTeams},
			want: New,
		},
		{
			name:    "approved with requested reviewers stays approved",
			pull:    forgejo.Pull{RequestedReviewers: requested, RequestedReviewersTeams: requestedTeams},
			reviews: approval,
			want:    Approved,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			item := NewItem(repo, test.pull, test.reviews, 0)
			if item.State() != test.want {
				t.Fatalf("state = %v, want %v", item.State(), test.want)
			}
		})
	}
}

func TestSortPriorityOrder(t *testing.T) {
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	items := []Item{
		{RepoName: "approved-assigned", Approved: true, Assignees: []string{"a"}},
		{RepoName: "draft-fresh", Draft: true},
		{RepoName: "approved", Approved: true},
		{RepoName: "assigned-reviewed", Assignees: []string{"a"}, Reviewers: []string{"b"}},
		{RepoName: "assigned-new", Assignees: []string{"a"}},
		{RepoName: "reviewed", Reviewers: []string{"b"}},
		{RepoName: "fresh"},
	}
	for i := range items {
		items[i].UpdatedAt = base
	}
	Sort(items)
	got := make([]string, len(items))
	for index, item := range items {
		got[index] = item.RepoName
	}
	want := []string{"fresh", "reviewed", "assigned-new", "assigned-reviewed", "approved", "approved-assigned", "draft-fresh"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

func TestSortTieBreakers(t *testing.T) {
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	items := []Item{
		{Repository: "acorn/b", Number: 2, UpdatedAt: base},
		{Repository: "acorn/a", Number: 3, UpdatedAt: base},
		{Repository: "acorn/a", Number: 1, UpdatedAt: base},
		{Repository: "acorn/c", Number: 1, UpdatedAt: base.Add(time.Minute)},
		{Repository: "acorn/d", Number: 1, UpdatedAt: base.Add(-time.Minute)},
	}
	Sort(items)
	got := make([]string, len(items))
	for index, item := range items {
		got[index] = item.Key()
	}
	want := []string{"acorn/c#1", "acorn/a#1", "acorn/a#3", "acorn/b#2", "acorn/d#1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

func TestStateString(t *testing.T) {
	want := map[State]string{
		New:              "new",
		Reviewed:         "reviewed",
		InReviewNew:      "in_review_new",
		InReviewReviewed: "in_review_reviewed",
		Approved:         "approved",
		ApprovedInReview: "approved_in_review",
		State(99):        "unknown",
	}
	for state, text := range want {
		if got := state.String(); got != text {
			t.Errorf("State(%d).String() = %q, want %q", state, got, text)
		}
	}
}

func TestLoaderFetchesReposAndKeepsPartialFailure(t *testing.T) {
	mergeable := true
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("read-only violation: %s %s", r.Method, r.URL.Path)
			http.Error(w, "read-only", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/repos/acorn/alpha/pulls":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"number": 7, "title": "assigned", "state": "open",
					"html_url":  "https://example.test/acorn/alpha/pulls/7",
					"user":      map[string]any{"login": "author"},
					"assignees": []map[string]any{{"login": "reviewer"}},
					"additions": 5, "deletions": 2, "changed_files": 1,
					"mergeable":  mergeable,
					"created_at": "2026-12-17T10:00:00Z", "updated_at": "2026-12-18T10:00:00Z",
					"merge_base": "base", "head": map[string]any{"sha": "head"},
				},
				{
					"number": 8, "title": "fresh", "state": "open",
					"html_url":  "https://example.test/acorn/alpha/pulls/8",
					"user":      map[string]any{"login": "author2"},
					"additions": 1, "deletions": 0, "changed_files": 1,
					"mergeable":  mergeable,
					"created_at": "2026-12-17T11:00:00Z", "updated_at": "2026-12-18T11:00:00Z",
					"merge_base": "base2", "head": map[string]any{"sha": "head2"},
				},
			})
		case "/api/v1/repos/acorn/alpha/pulls/7/reviews":
			_ = json.NewEncoder(w).Encode([]map[string]any{})
		case "/api/v1/repos/acorn/alpha/pulls/8/reviews":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": 1, "user": map[string]any{"login": "alice"}, "state": "COMMENT"},
			})
		case "/api/v1/repos/acorn/alpha/compare/base...head":
			_ = json.NewEncoder(w).Encode(map[string]any{"total_commits": 3})
		case "/api/v1/repos/acorn/alpha/compare/base2...head2":
			_ = json.NewEncoder(w).Encode(map[string]any{"total_commits": 1})
		case "/api/v1/repos/acorn/broken/pulls":
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"message":"upstream down"}`))
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := forgejo.New(server.URL, "token", server.Client())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	loader := Loader{
		Client: client,
		Repos: []forgejo.Repository{
			{Name: "alpha", FullName: "acorn/alpha"},
			{Name: "broken", FullName: "acorn/broken"},
		},
		Concurrency: 2,
		Now:         func() time.Time { return now },
	}
	result := loader.Load(context.Background())
	if !result.FetchedAt.Equal(now) {
		t.Fatalf("FetchedAt = %v", result.FetchedAt)
	}
	if len(result.Errors) != 1 || result.Errors[0].Repository != "acorn/broken" {
		t.Fatalf("errors = %#v", result.Errors)
	}
	if len(result.Items) != 2 {
		t.Fatalf("items = %d", len(result.Items))
	}
	// Reviewed-but-unassigned sorts above assigned, even though its update is newer.
	if result.Items[0].Number != 8 || result.Items[0].State() != Reviewed || result.Items[0].Commits != 1 {
		t.Errorf("first item = %#v", result.Items[0])
	}
	if result.Items[1].Number != 7 || result.Items[1].State() != InReviewNew || result.Items[1].Commits != 3 {
		t.Errorf("second item = %#v", result.Items[1])
	}
}

func TestLoaderEmptyRepos(t *testing.T) {
	loader := Loader{Now: func() time.Time { return time.Unix(0, 0) }}
	result := loader.Load(context.Background())
	if len(result.Items) != 0 || len(result.Errors) != 0 || result.FetchedAt.IsZero() {
		t.Fatalf("result = %#v", result)
	}
}

func TestLoaderFetchesPullRequestsConcurrently(t *testing.T) {
	var active, peak atomic.Int32
	release := make(chan struct{})
	var releaseOnce sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("read-only violation: %s %s", r.Method, r.URL.Path)
			http.Error(w, "read-only", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		encode := func(payload any) {
			if err := json.NewEncoder(w).Encode(payload); err != nil {
				t.Errorf("encode response: %v", err)
			}
		}
		switch r.URL.Path {
		case "/api/v1/repos/acorn/alpha/pulls":
			encode([]map[string]any{
				{"number": 1, "title": "one", "merge_base": "base1", "head": map[string]any{"sha": "head1"}},
				{"number": 2, "title": "two", "merge_base": "base2", "head": map[string]any{"sha": "head2"}},
			})
		case "/api/v1/repos/acorn/alpha/pulls/1/reviews", "/api/v1/repos/acorn/alpha/pulls/2/reviews":
			now := active.Add(1)
			for {
				old := peak.Load()
				if now <= old || peak.CompareAndSwap(old, now) {
					break
				}
			}
			if now >= 2 {
				releaseOnce.Do(func() { close(release) })
			}
			select {
			case <-release:
			case <-time.After(2 * time.Second):
			}
			active.Add(-1)
			encode([]map[string]any{})
		case "/api/v1/repos/acorn/alpha/compare/base1...head1", "/api/v1/repos/acorn/alpha/compare/base2...head2":
			encode(map[string]any{"total_commits": 1})
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	client, err := forgejo.New(server.URL, "token", server.Client())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	result := Loader{
		Client:      client,
		Repos:       []forgejo.Repository{{Name: "alpha", FullName: "acorn/alpha"}},
		Concurrency: 1,
	}.Load(t.Context())
	if len(result.Errors) != 0 || len(result.Items) != 2 {
		t.Fatalf("items=%d errors=%v", len(result.Items), result.Errors)
	}
	if peak.Load() < 2 {
		t.Fatalf("peak concurrent review fetches = %d, want at least 2", peak.Load())
	}
}

func TestLoaderRejectsRepositoryWhenOnePullFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("read-only violation: %s %s", r.Method, r.URL.Path)
			http.Error(w, "read-only", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		encode := func(payload any) {
			if err := json.NewEncoder(w).Encode(payload); err != nil {
				t.Errorf("encode response: %v", err)
			}
		}
		switch r.URL.Path {
		case "/api/v1/repos/acorn/alpha/pulls":
			encode([]map[string]any{
				{"number": 1, "title": "one", "merge_base": "base1", "head": map[string]any{"sha": "head1"}},
				{"number": 2, "title": "two", "merge_base": "base2", "head": map[string]any{"sha": "head2"}},
			})
		case "/api/v1/repos/acorn/alpha/pulls/1/reviews":
			http.Error(w, "reviews down", http.StatusBadGateway)
		case "/api/v1/repos/acorn/alpha/pulls/2/reviews":
			encode([]map[string]any{})
		case "/api/v1/repos/acorn/alpha/compare/base1...head1", "/api/v1/repos/acorn/alpha/compare/base2...head2":
			encode(map[string]any{"total_commits": 1})
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	client, err := forgejo.New(server.URL, "token", server.Client())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	result := Loader{
		Client:      client,
		Repos:       []forgejo.Repository{{Name: "alpha", FullName: "acorn/alpha"}},
		Concurrency: 1,
	}.Load(t.Context())
	if len(result.Items) != 0 || len(result.Errors) != 1 || result.Errors[0].Repository != "acorn/alpha" {
		t.Fatalf("items=%d errors=%v", len(result.Items), result.Errors)
	}
}

func TestStaleApprovalSupersedesEarlierDecision(t *testing.T) {
	reviews := []forgejo.Review{{User: forgejo.User{Login: "alice"}, State: "APPROVED"}, {User: forgejo.User{Login: "alice"}, State: "APPROVED", Stale: true}}
	item := NewItem(forgejo.Repository{}, forgejo.Pull{}, reviews, 0)
	if item.Approved || !item.StaleApproval || item.State() != Reviewed || len(item.Approvers) != 0 {
		t.Fatalf("%+v", item)
	}
	reviews = append(reviews, forgejo.Review{User: forgejo.User{Login: "alice"}, State: "REQUEST_CHANGES"})
	item = NewItem(forgejo.Repository{}, forgejo.Pull{}, reviews, 0)
	if item.StaleApproval || !item.ChangesRequested {
		t.Fatalf("%+v", item)
	}
}
