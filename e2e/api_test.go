package e2e

import (
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestBoardShowsEveryState(t *testing.T) {
	bothForges(t, func(t *testing.T, kind string) {
		f := newForge(t, kind, &repo{name: "acorn/alpha", pulls: []*pull{
			{number: 1, title: "approved", author: "ann", commits: 3, additions: 10, deletions: 5, files: 2, reviews: []review{{user: "bob", state: "APPROVED", commit: "head1"}}},
			{number: 2, title: "assigned", author: "ann", assignees: []string{"cat", "bob"}},
			{number: 3, title: "new", author: "ann", conflict: true},
			{number: 4, title: "draft", author: "ann", draft: true},
			{number: 5, title: "commented", author: "ann", reviews: []review{{user: "bob", state: "COMMENTED", commit: "head5"}}},
			{number: 6, title: "stale approval", author: "ann", reviews: []review{{user: "bob", state: "APPROVED", commit: "old"}}},
			{number: 7, title: "changes", author: "ann", reviews: []review{
				{user: "bob", state: "APPROVED", commit: "head7"}, {user: "cat", state: "CHANGES_REQUESTED", commit: "head7"}}},
			{number: 8, title: "changed mind", author: "ann", reviews: []review{
				{user: "bob", state: "CHANGES_REQUESTED", commit: "old", at: "2026-12-01T10:00:00Z"}, {user: "bob", state: "APPROVED", commit: "head8", at: "2026-12-02T10:00:00Z"}}},
			{number: 9, title: "own comment", author: "ann", reviews: []review{{user: "ann", state: "COMMENTED", commit: "head9"}}},
			{number: 10, title: "dismissed", author: "ann", reviews: []review{{user: "bob", state: "DISMISSED", commit: "head10"}}},
			{number: 11, title: "approved and assigned", author: "ann", assignees: []string{"cat"}, reviews: []review{{user: "bob", state: "APPROVED", commit: "head11"}}},
			{number: 12, title: "author is gone"},
		}})
		board, result := runJSON(t, f, "--repo", "acorn/alpha")
		if result.code != 0 || result.stderr != "" || len(board.Errors) != 0 {
			t.Fatalf("%+v", result)
		}
		want := []string{
			"12 new", "9 new", "3 new",
			"10 reviewed", "7 reviewed changes", "6 reviewed stale", "5 reviewed",
			"2 in_review_new", "8 approved", "1 approved", "11 approved_in_review", "4 new draft",
		}
		got := []string{}
		for _, item := range board.Items {
			line := fmt.Sprintf("%d %s", item.Number, item.State)
			for name, set := range map[string]bool{" changes": item.Changes, " stale": item.Stale, " draft": item.Draft} {
				if set {
					line += name
				}
			}
			got = append(got, line)
			switch item.Number {
			case 1:
				if item.Commits != 3 || item.Additions != 10 || item.Deletions != 5 || item.Files != 2 || item.Author != "ann" || !slices.Equal(item.Approvers, []string{"bob"}) {
					t.Errorf("details of #1: %+v", item)
				}
			case 2:
				if !slices.Equal(item.Assignees, []string{"bob", "cat"}) {
					t.Errorf("assignees of #2: %v", item.Assignees)
				}
			case 3:
				if item.Mergeable == nil || *item.Mergeable {
					t.Errorf("#3 hides its conflict")
				}
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("board\n got %q\nwant %q", got, want)
		}
	})
}

// Forgejo knows that a rebase without other changes leaves a review valid, and
// it marks dismissed reviews with a flag instead of a state.
func TestForgejoDecidesAboutReviews(t *testing.T) {
	t.Parallel()
	f := newForge(t, "forgejo", &repo{name: "acorn/alpha", pulls: []*pull{
		{number: 1, title: "rebased", author: "ann", reviews: []review{{user: "bob", state: "APPROVED", commit: "another"}}},
		{number: 2, title: "stale", author: "ann", reviews: []review{{user: "bob", state: "APPROVED", commit: "old"}}},
		{number: 3, title: "dismissed approval", author: "ann", reviews: []review{{user: "bob", state: "APPROVED", dismissed: true}}},
		{number: 4, title: "dismissed refusal", author: "ann", reviews: []review{{user: "bob", state: "CHANGES_REQUESTED", dismissed: true}}},
		{number: 5, title: "only asked", author: "ann", reviews: []review{{user: "bob", state: "REQUEST_REVIEW"}}},
	}})
	board, result := runJSON(t, f, "--repo", "acorn/alpha")
	got := map[int]string{}
	for _, item := range board.Items {
		got[item.Number] = fmt.Sprintf("%s stale=%v changes=%v", item.State, item.Stale, item.Changes)
	}
	want := map[int]string{
		1: "approved stale=false changes=false", 2: "reviewed stale=true changes=false", 3: "reviewed stale=false changes=false",
		4: "reviewed stale=false changes=false", 5: "new stale=false changes=false",
	}
	if result.code != 0 || !maps.Equal(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
}

// Forgejo's pull requests have no number of commits. If the two ends cannot be
// compared, the commits are counted, but never after a refused token.
func TestForgejoCommitCount(t *testing.T) {
	t.Parallel()
	for status, want := range map[int]struct{ commits, lists, errors int }{200: {120, 0, 0}, 404: {120, 3, 0}, 403: {0, 0, 1}} {
		f := newForge(t, "forgejo", &repo{name: "acorn/alpha", pulls: []*pull{{number: 1, title: "x", commits: 120}}})
		f.hook = func(w http.ResponseWriter, r *http.Request) bool {
			if status == 200 || !strings.Contains(r.URL.Path, "/compare/") {
				return false
			}
			w.WriteHeader(status)
			return true
		}
		board, result := runJSON(t, f, "--repo", "acorn/alpha")
		commits := 0
		for _, item := range board.Items {
			commits = item.Commits
		}
		if commits != want.commits || len(board.Errors) != want.errors || f.count("/commits") != want.lists {
			t.Errorf("status %d: %d commits, %d lists, %+v", status, commits, f.count("/commits"), result)
		}
	}
}

// A proxy may remove the headers that announce the next page.
func TestForgejoPagesWithoutHeaders(t *testing.T) {
	t.Parallel()
	f := newForge(t, "forgejo", &repo{name: "acorn/alpha", pulls: numbered(120)})
	f.hook = func(w http.ResponseWriter, r *http.Request) bool {
		recorder := httptest.NewRecorder()
		path, _ := strings.CutPrefix(r.URL.EscapedPath(), "/api/v1")
		f.mu.Lock()
		f.route(recorder, r, path)
		f.mu.Unlock()
		w.WriteHeader(recorder.Code)
		_, _ = w.Write(recorder.Body.Bytes())
		return true
	}
	if board, result := runJSON(t, f, "--repo", "acorn/alpha"); len(board.Items) != 120 {
		t.Errorf("%d pull requests, %q", len(board.Items), result.stderr)
	}
}

func TestEveryPageIsRead(t *testing.T) {
	bothForges(t, func(t *testing.T, kind string) {
		pulls := numbered(230)
		// The approval is the last of 120 reviews, on a later page.
		for range 119 {
			pulls[0].reviews = append(pulls[0].reviews, review{user: "bob", state: "COMMENTED", commit: "head1"})
		}
		pulls[0].reviews = append(pulls[0].reviews, review{user: "cat", state: "APPROVED", commit: "head1"})
		f := newForge(t, kind, &repo{name: "acorn/alpha", pulls: pulls})
		board, _ := runJSON(t, f, "--repo", "acorn/alpha")
		numbers := board.numbers()
		slices.Sort(numbers)
		if len(numbers) != 230 || len(slices.Compact(numbers)) != 230 {
			t.Fatalf("got %d pull requests, want 230 different ones", len(board.Items))
		}
		if last := board.Items[len(board.Items)-1]; last.Number != 1 || last.State != "approved" {
			t.Errorf("approval on a later page was missed: %+v", last)
		}
	})
}

// A pull request that moves to the next page while the list is read is there twice.
func TestPullOnTwoPagesIsShownOnce(t *testing.T) {
	bothForges(t, func(t *testing.T, kind string) {
		f := newForge(t, kind, &repo{name: "acorn/alpha", pulls: numbered(130)})
		f.hook = func(_ http.ResponseWriter, r *http.Request) bool {
			if strings.HasSuffix(r.URL.Path, "/pulls") && r.URL.Query().Get("page") == "2" {
				f.change(func() {
					f.repos[0].pulls = append([]*pull{{number: 500, title: "brand new", author: "ann"}}, f.repos[0].pulls...)
				})
			}
			return false
		}
		board, _ := runJSON(t, f, "--repo", "acorn/alpha")
		numbers := board.numbers()
		slices.Sort(numbers)
		if len(slices.Compact(numbers)) != len(board.Items) || len(board.Items) != 130 || len(board.Errors) != 0 {
			t.Errorf("got %d rows and %v", len(board.Items), board.Errors)
		}
	})
}

// The pull request on the last page can be merged before that page is read.
func TestLastPageMayBecomeEmpty(t *testing.T) {
	bothForges(t, func(t *testing.T, kind string) {
		size := map[string]int{"github": 100, "forgejo": 50}[kind]
		f := newForge(t, kind, &repo{name: "acorn/alpha", pulls: numbered(size + 1)})
		f.hook = func(_ http.ResponseWriter, r *http.Request) bool {
			if strings.HasSuffix(r.URL.Path, "/pulls") && r.URL.Query().Get("page") == "2" {
				f.change(func() { f.repos[0].pulls[size].merged = true })
			}
			return false
		}
		board, _ := runJSON(t, f, "--repo", "acorn/alpha")
		if len(board.Items) != size || len(board.Errors) != 0 {
			t.Errorf("got %d rows and %v, want %d rows", len(board.Items), board.Errors, size)
		}
	})
}

func TestPullMergedWhileLoadingDisappears(t *testing.T) {
	t.Parallel()
	f := newForge(t, "github", &repo{name: "acorn/alpha", pulls: numbered(3)})
	f.hook = func(_ http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(r.URL.Path, "/pulls/2") {
			f.change(func() { f.repos[0].pulls[1].merged = true })
		}
		return false
	}
	board, _ := runJSON(t, f, "--repo", "acorn/alpha")
	if !slices.Equal(board.numbers(), []int{3, 1}) || len(board.Errors) != 0 {
		t.Errorf("got %v and %v", board.numbers(), board.Errors)
	}
}

func TestShortOutageIsRetried(t *testing.T) {
	failures := map[string]func(http.ResponseWriter){
		"502":               func(w http.ResponseWriter) { w.WriteHeader(502) },
		"503":               func(w http.ResponseWriter) { w.WriteHeader(503) },
		"504":               func(w http.ResponseWriter) { w.WriteHeader(504) },
		"broken connection": func(http.ResponseWriter) { panic(http.ErrAbortHandler) },
		"broken answer": func(w http.ResponseWriter) {
			w.Header().Set("Content-Length", "500")
			_, _ = fmt.Fprint(w, `[{"number"`)
			panic(http.ErrAbortHandler)
		},
	}
	bothForges(t, func(t *testing.T, kind string) {
		for name, fail := range failures {
			for _, permanent := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s permanent=%v", name, permanent), func(t *testing.T) {
					t.Parallel()
					f := newForge(t, kind, &repo{name: "acorn/alpha", pulls: numbered(2)})
					var failed atomic.Int32
					f.hook = func(w http.ResponseWriter, r *http.Request) bool {
						if strings.HasSuffix(r.URL.Path, "/pulls/2/reviews") && (failed.Add(1) == 1 || permanent) {
							fail(w)
							return true
						}
						return false
					}
					board, result := runJSON(t, f, "--repo", "acorn/alpha")
					if permanent {
						if result.code != 1 || len(board.Items) != 0 || len(board.Errors) != 1 {
							t.Errorf("a permanent failure must fail the repository: %+v", result)
						}
						// Three tries; Go repeats each one itself while it reuses old connections.
						if tries := failed.Load(); tries < 2 || tries > 9 {
							t.Errorf("%d tries", tries)
						}
						return
					}
					if len(board.Items) != 2 || len(board.Errors) != 0 {
						t.Errorf("got %v and %v", board.numbers(), board.Errors)
					}
				})
			}
		}
	})
}

func TestRefusedRequestsAreNotRepeated(t *testing.T) {
	tests := []struct {
		status int
		header map[string]string
		want   string
	}{
		{401, nil, "check token"},
		{403, map[string]string{"X-RateLimit-Remaining": "40"}, "check token"},
		{403, map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "1798729200"}, "rate limit reached, retry after 15:00"},
		{403, map[string]string{"Retry-After": "60"}, "rate limit reached, retry after"},
		{429, nil, "rate limit reached"},
		{404, nil, "404 Not Found"},
		{500, nil, "500 Internal Server Error"},
	}
	bothForges(t, func(t *testing.T, kind string) {
		for _, test := range tests {
			t.Run(fmt.Sprint(test.status, test.header), func(t *testing.T) {
				t.Parallel()
				f := newForge(t, kind)
				f.hook = func(w http.ResponseWriter, _ *http.Request) bool {
					for key, value := range test.header {
						w.Header().Set(key, value)
					}
					w.WriteHeader(test.status)
					// Servers may repeat the credentials in an error.
					_, _ = fmt.Fprintf(w, `{"message":"refused %s \u001b[31m"}`, token)
					return true
				}
				_, result := runJSON(t, f, "--repo", "acorn/alpha")
				if result.code != 1 || !strings.Contains(result.stderr, test.want) || strings.Contains(result.stderr, "\x1b") {
					t.Errorf("%+v", result)
				}
				if f.count("") != 1 {
					t.Errorf("%d requests, want 1", f.count(""))
				}
			})
		}
	})
}

// Whatever a server or proxy sends, it must never look like a healthy board.
func TestGarbageIsAnError(t *testing.T) {
	answers := map[string]string{
		"login page": "<html>please log in</html>", "empty": "", "null": "null", "cut off": `[{"number": 1,`,
		"object": "{}", "wrong types": `[{"number":"one","id":"one"}]`, "no number": `[{"title":"x","state":"open"}]`, "text": `"hello"`,
	}
	bothForges(t, func(t *testing.T, kind string) {
		for _, part := range []string{"/pulls", "/pulls/1", "/pulls/1/reviews"} {
			if part == "/pulls/1" && kind == "forgejo" {
				continue // Forgejo's list already has all details.
			}
			for name, answer := range answers {
				if part == "/pulls/1/reviews" && name == "no number" {
					continue // Reviews have no number.
				}
				t.Run(name+" for "+part, func(t *testing.T) {
					t.Parallel()
					f := newForge(t, kind, &repo{name: "acorn/alpha", pulls: numbered(1)}, &repo{name: "acorn/beta", pulls: numbered(1)})
					f.hook = func(w http.ResponseWriter, r *http.Request) bool {
						if !strings.HasSuffix(r.URL.Path, "/alpha"+part) {
							return false
						}
						_, _ = fmt.Fprint(w, answer)
						return true
					}
					board, result := runJSON(t, f, "--repo", "acorn/alpha,acorn/beta")
					if len(board.Errors) != 1 || board.Errors[0].Repository != "acorn/alpha" {
						t.Errorf("no error for alpha: %+v", result)
					}
					if len(board.Items) != 1 || board.Items[0].Repository != "acorn/beta" || result.code != 0 {
						t.Errorf("beta must still be shown: %+v", result)
					}
				})
			}
		}
	})
}

func TestSilentServerTimesOut(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the 20 second timeout")
	}
	bothForges(t, func(t *testing.T, kind string) {
		f := newForge(t, kind)
		f.hook = hang
		_, result := runJSON(t, f, "--repo", "acorn/alpha")
		if result.code != 1 || !strings.Contains(result.stderr, "acorn/alpha") || result.took > 30*time.Second {
			t.Errorf("%+v", result)
		}
	})
}

func hang(_ http.ResponseWriter, r *http.Request) bool {
	<-r.Context().Done()
	return true
}

func TestSignalStopsWaitingProgram(t *testing.T) {
	bothForges(t, func(t *testing.T, kind string) {
		f := newForge(t, kind)
		f.hook = hang
		cmd := exec.Command(binary, kind, "--json", "--repo", "acorn/alpha")
		box := newSandbox(t, f)
		box.ready()
		cmd.Env = box.env
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		eventually(t, "the first request", func() bool { return f.count("") > 0 })
		_ = cmd.Process.Signal(syscall.SIGTERM)
		done := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(done)
		}()
		select {
		case <-done:
			if cmd.ProcessState.ExitCode() != 1 {
				t.Errorf("exit %d, want 1", cmd.ProcessState.ExitCode())
			}
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			t.Error("still running 5 seconds after SIGTERM")
		}
	})
}

func TestRedirectNeverCarriesTheTokenAway(t *testing.T) {
	bothForges(t, func(t *testing.T, kind string) {
		var visits atomic.Int32
		other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { visits.Add(1) }))
		t.Cleanup(other.Close)
		f := newForge(t, kind)
		f.hook = func(w http.ResponseWriter, r *http.Request) bool {
			http.Redirect(w, r, other.URL, http.StatusFound)
			return true
		}
		_, result := runJSON(t, f, "--repo", "acorn/alpha")
		if result.code != 1 || visits.Load() != 0 {
			t.Errorf("%d visits, %+v", visits.Load(), result)
		}
	})
}

// Without a certificate that the computer trusts, the token must stay here.
func TestUntrustedCertificateIsRefused(t *testing.T) {
	bothForges(t, func(t *testing.T, kind string) {
		var visits atomic.Int32
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { visits.Add(1) }))
		server.Config.ErrorLog = log.New(io.Discard, "", 0)
		server.StartTLS()
		t.Cleanup(server.Close)
		result := run(t, newSandbox(t, nil), kind, "--json", "--repo", "acorn/alpha", "--url", server.URL, "--token", token)
		if result.code != 1 || visits.Load() != 0 || !strings.Contains(result.stderr, "acorn/alpha") {
			t.Errorf("%d visits, %+v", visits.Load(), result)
		}
	})
}

func TestDiscovery(t *testing.T) {
	bothForges(t, func(t *testing.T, kind string) {
		f := newForge(t, kind,
			&repo{name: "acorn/alpha", pulls: numbered(1)}, &repo{name: "acorn/beta", pulls: numbered(1)},
			&repo{name: "acorn/old", archived: true, pulls: numbered(1)}, &repo{name: "other/one", pulls: numbered(1)})
		if kind == "forgejo" {
			f.repos = append(f.repos, &repo{name: "acorn/mirror", mirror: true}, &repo{name: "acorn/empty", empty: true}, &repo{name: "acorn/issues", noPulls: true})
		}
		f.teams = map[string][]string{"Owners": {"acorn/alpha", "acorn/beta"}, "Bots": {"acorn/beta"}}
		tests := []struct {
			args  []string
			scope string
			repos []string
		}{
			{[]string{"--org", "acorn"}, "acorn · 2 Repos", []string{"acorn/alpha", "acorn/beta"}},
			{[]string{"--team", "acorn/bots"}, "acorn/bots · 1 Repo", []string{"acorn/beta"}},
			{[]string{"--org", "acorn", "--team", "Bots"}, "acorn/Bots · 1 Repo", []string{"acorn/beta"}},
			{[]string{"--org", "acorn", "--repo", "other/one"}, "3 Repositories", []string{"acorn/alpha", "acorn/beta", "other/one"}},
			{[]string{"--repo", "acorn/beta,acorn/beta"}, "acorn/beta", []string{"acorn/beta"}},
		}
		for _, test := range tests {
			board, result := runJSON(t, f, test.args...)
			repos := []string{}
			for _, item := range board.Items {
				repos = append(repos, item.Repository)
			}
			if board.Scope != test.scope || !slices.Equal(repos, test.repos) || result.code != 0 {
				t.Errorf("%v: scope %q, repositories %v, %+v", test.args, board.Scope, repos, result)
			}
		}
		for _, args := range [][]string{{"--team", "acorn/nobody"}, {"--org", "missing"}} {
			if _, result := runJSON(t, f, args...); result.code != 1 || result.stderr == "" || result.stdout != "" {
				t.Errorf("%v: %+v", args, result)
			}
		}
	})
}

func TestGitHubPersonalAccounts(t *testing.T) {
	t.Parallel()
	f := newForge(t, "github", &repo{name: "ann/tool", pulls: numbered(1)}, &repo{name: "viewer/mine", pulls: numbered(1)})
	f.users = []string{"ann", "viewer"}
	for owner, want := range map[string]string{"ann": "/users/ann/repos", "viewer": "/user/repos"} {
		if board, result := runJSON(t, f, "--org", owner); len(board.Items) != 1 || f.count(want) != 1 {
			t.Errorf("%s: %+v", owner, result)
		}
	}
}

func TestOneBrokenRepositoryDoesNotHideOthers(t *testing.T) {
	bothForges(t, func(t *testing.T, kind string) {
		f := newForge(t, kind, &repo{name: "acorn/alpha", pulls: numbered(2)}, &repo{name: "acorn/gone", gone: true})
		board, result := runJSON(t, f, "--repo", "acorn/alpha,acorn/gone")
		if result.code != 0 || len(board.Items) != 2 || len(board.Errors) != 1 || board.Errors[0].Repository != "acorn/gone" {
			t.Errorf("%+v", result)
		}
	})
}

// A title can contain anything; it must not control the user's terminal.
func TestTitlesCannotControlTheTerminal(t *testing.T) {
	bothForges(t, func(t *testing.T, kind string) {
		title := "evil \x1b]0;owned\x07\x1b[2J\u202eabc\r\nnew line 日本語 👩‍👩‍👧"
		f := newForge(t, kind, &repo{name: "acorn/alpha", pulls: []*pull{{number: 1, title: title, author: "a\x1b[31mnn"}}})
		result := run(t, newSandbox(t, f), kind, "--once", "--repo", "acorn/alpha")
		if result.code != 0 || strings.ContainsAny(result.stdout, "\x1b\x07\r\u202e") || !strings.Contains(result.stdout, "evil") {
			t.Errorf("%q", result.stdout)
		}
		if lines := strings.Count(result.stdout, "\n"); lines != 5 {
			t.Errorf("%d lines, want 5:\n%s", lines, result.stdout)
		}
	})
}

func TestMisuseSendsNoRequest(t *testing.T) {
	bothForges(t, func(t *testing.T, kind string) {
		f := newForge(t, kind)
		prefix := strings.ToUpper(kind)
		tests := []struct {
			args []string
			env  []string
			code int
			want string
		}{
			{[]string{"--repo", "a/b"}, nil, 1, "needs a terminal"},
			{[]string{"--json"}, nil, 1, "specify --org"},
			{[]string{"--json", "--org", ""}, nil, 1, "specify --org"},
			{[]string{"--json", "--team", "bots"}, nil, 1, "specify --org"},
			{[]string{"--json", "--team", "acorn/"}, nil, 1, "team name is empty"},
			{[]string{"--json", "--repo", "a/b/c"}, nil, 1, "invalid repository"},
			{[]string{"--json", "--repo", "b"}, nil, 1, "invalid repository"},
			{[]string{"--json", "--repo", "a/b", "--interval", "0s"}, nil, 2, "interval must be greater"},
			{[]string{"--json", "--repo", "a/b", "--interval=-1m30s"}, nil, 2, "interval must be greater"},
			{[]string{"--json", "--repo", "a/b", "--interval", "soon"}, nil, 2, "-interval"},
			{[]string{"--json", "--repo"}, nil, 2, "flag needs an argument: -repo"},
			{[]string{"--json=maybe", "--repo", "a/b"}, nil, 2, "-json"},
			{[]string{"--nonsense"}, nil, 2, "flag provided but not defined: -nonsense"},
			{[]string{"--json", "extra"}, nil, 2, "unexpected positional argument"},
			{[]string{"--json", "--", "extra"}, nil, 2, "unexpected positional argument"},
			{[]string{"--json", "--repo", "a/b", "--url", "https://other.test"}, nil, 1, "--url differs"},
			{[]string{"--json", "--repo", "a/b"}, []string{prefix + "_TOKEN= "}, 1, "_TOKEN"},
			{[]string{"--json", "--repo", "a/b"}, []string{prefix + "_URL=http://forge.test"}, 1, "must use https"},
			{[]string{"--json", "--repo", "a/b"}, []string{prefix + "_URL=http://127.0.0.1.forge.test"}, 1, "must use https"},
			{[]string{"--json", "--repo", "a/b"}, []string{prefix + "_URL=ftp://forge.test"}, 1, "must use http or https"},
			{[]string{"--json", "--repo", "a/b"}, []string{prefix + "_URL=https://me:secret@forge.test"}, 1, "must not contain credentials"},
			{[]string{"--json", "--repo", "a/b"}, []string{prefix + "_URL=https://forge.test/?secret"}, 1, "must not contain credentials"},
		}
		for _, test := range tests {
			result := run(t, newSandbox(t, f, test.env...), append([]string{kind}, test.args...)...)
			if result.code != test.code || !strings.Contains(result.stderr, test.want) || strings.Contains(result.stderr, "secret") || result.stdout != "" {
				t.Errorf("%v %v: %+v", test.args, test.env, result)
			}
		}
		if f.count("") > 0 {
			t.Errorf("requests: %v", f.requests)
		}
	})
}

func TestHelpAndVersion(t *testing.T) {
	t.Parallel()
	box := newSandbox(t, nil)
	help := run(t, box, "--help").stdout
	for _, want := range []string{"revdeck github", "revdeck forgejo", "--repo", "--json", "GITHUB_REPOS", "FORGEJO_REPOS"} {
		if !strings.Contains(help, want) {
			t.Errorf("the help does not mention %s", want)
		}
	}
	tests := []struct {
		args []string
		code int
		want string
	}{
		{[]string{"help"}, 0, help}, {[]string{"-h"}, 0, help}, {[]string{"github", "--help"}, 0, help}, {[]string{"fj", "-h"}, 0, help},
		{[]string{"--version"}, 0, "revdeck "}, {[]string{"version"}, 0, "revdeck "}, {[]string{"gh", "--version"}, 0, "revdeck "}, {[]string{"forgejo", "-version"}, 0, "revdeck "},
		{nil, 2, "choose subcommand"}, {[]string{"gitlab"}, 2, "unknown subcommand"}, {[]string{""}, 2, "unknown subcommand"},
	}
	for _, test := range tests {
		if result := run(t, box, test.args...); result.code != test.code || !strings.Contains(result.stdout+result.stderr, test.want) {
			t.Errorf("%v: %+v", test.args, result)
		}
	}
}

// Flags replace the environment; there, repositories win over a team and a team over the organization.
func TestSelectionFromTheEnvironment(t *testing.T) {
	bothForges(t, func(t *testing.T, kind string) {
		f := newForge(t, kind, &repo{name: "acorn/alpha"}, &repo{name: "acorn/beta"}, &repo{name: "other/one"})
		f.teams = map[string][]string{"Bots": {"acorn/beta"}}
		prefix := strings.ToUpper(kind)
		org, team, repos := prefix+"_ORG=acorn", prefix+"_TEAM=Bots", prefix+"_REPOS= alpha, other/one ,"
		for _, test := range []struct {
			env, args []string
			scope     string
		}{
			{[]string{org}, nil, "acorn · 2 Repos"},
			{[]string{org, team}, nil, "acorn/Bots · 1 Repo"},
			{[]string{org, team, repos}, nil, "2 Repositories"},
			{[]string{org, team, repos}, []string{"--repo", "beta"}, "acorn/beta"},
			{[]string{org, team, repos}, []string{"--team", "bots"}, "acorn/bots · 1 Repo"},
			{[]string{team, repos}, []string{"--org", "acorn"}, "acorn · 2 Repos"},
			{[]string{org}, []string{"--repo", "Other/One,other/one", "--repo", "acorn/alpha"}, "2 Repositories"},
		} {
			result := run(t, newSandbox(t, f, test.env...), append([]string{kind, "--json"}, test.args...)...)
			if result.code != 0 || !strings.Contains(result.stdout, fmt.Sprintf("%q", test.scope)) {
				t.Errorf("%v %v, want scope %q: %+v", test.env, test.args, test.scope, result)
			}
		}
	})
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if done() {
			return
		}
	}
	t.Fatalf("still waiting for %s after 10 seconds", what)
}

// Error messages can repeat names and values that the server made up.
func TestErrorsCannotControlTheTerminal(t *testing.T) {
	const evil = "\x1b]0;owned\x07\x1b[2J\x7f\u202e"
	bothForges(t, func(t *testing.T, kind string) {
		for name, answer := range map[string]object{
			"repository": {"name": "x", "full_name": "acorn/x" + evil},
			"value":      {"name": "x", "full_name": "acorn/x", "id": evil},
		} {
			f := newForge(t, kind)
			f.hook = func(w http.ResponseWriter, r *http.Request) bool {
				if !strings.HasSuffix(r.URL.Path, "/orgs/acorn/repos") {
					notFound(w)
					return true
				}
				f.answer(w, r, []any{answer})
				return true
			}
			result := run(t, newSandbox(t, f), kind, "--once", "--org", "acorn")
			if result.code != 1 || result.stderr == "" || strings.ContainsAny(result.stderr, evil[:1]+"\x07\x7f\u202e") {
				t.Errorf("%s: %+v", name, result)
			}
		}
	})
}
