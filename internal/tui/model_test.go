package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/flubbes/revdeck/internal/board"
	"github.com/flubbes/revdeck/internal/forgejo"
)

func repo(full string) forgejo.Repository {
	parts := strings.SplitN(full, "/", 2)
	if len(parts) != 2 {
		return forgejo.Repository{Name: full, FullName: full}
	}
	return forgejo.Repository{Name: parts[1], FullName: full}
}

func sampleBoard(t *testing.T, now time.Time) []board.Item {
	t.Helper()
	pull := func(number int, title string, additions, deletions int, updated time.Time) forgejo.Pull {
		return forgejo.Pull{
			Number:       number,
			Title:        title,
			HTMLURL:      fmt.Sprintf("https://example.test/acorn/repo/pulls/%d", number),
			User:         forgejo.User{Login: "acorn-bot"},
			Additions:    additions,
			Deletions:    deletions,
			ChangedFiles: 1,
			UpdatedAt:    updated,
		}
	}
	items := []board.Item{
		board.NewItem(repo("acorn/meta"), pull(137, "feat: allow filtering the catalog by release year", 22, 1, now.Add(-35*time.Minute)), nil, 1),
		board.NewItem(repo("acorn/docs"), pull(22, "docs: add a very long title that needs enough room in the board", 10, 0, now.Add(-2*time.Hour)), []forgejo.Review{
			{ID: 1, User: forgejo.User{Login: "robin"}, State: "COMMENT", SubmittedAt: ptrTime(now.Add(-time.Hour))},
		}, 2),
		func() board.Item {
			p := pull(44, "feat: preview saved themes", 120, 30, now.Add(-5*time.Minute))
			p.Assignees = []forgejo.User{{Login: "alice"}}
			return board.NewItem(repo("acorn/gitops"), p, nil, 4)
		}(),
		board.NewItem(repo("acorn/ci"), pull(12, "ci: verify packages", 3, 1, now.Add(-3*time.Hour)), []forgejo.Review{
			{ID: 2, User: forgejo.User{Login: "bob"}, State: "APPROVED", SubmittedAt: ptrTime(now.Add(-time.Hour))},
		}, 3),
		func() board.Item {
			p := pull(140, "wip: draft pull request", 1, 0, now.Add(-time.Minute))
			p.Draft = true
			return board.NewItem(repo("acorn/meta"), p, nil, 1)
		}(),
	}
	board.Sort(items)
	return items
}

func ptrTime(value time.Time) *time.Time { return &value }

func lineWith(t *testing.T, rendered, needle string) (int, string) {
	t.Helper()
	for index, line := range strings.Split(rendered, "\n") {
		if strings.Contains(ansi.Strip(line), needle) {
			return index, ansi.Strip(line)
		}
	}
	t.Fatalf("no line contains %q in:\n%s", needle, ansi.Strip(rendered))
	return -1, ""
}

func rowContent(line string) string {
	line = strings.TrimPrefix(line, "│ ")
	line = strings.TrimPrefix(line, "▌ ")
	return line
}

func rowFields(line string) map[string]bool {
	fields := map[string]bool{}
	for _, field := range strings.Fields(rowContent(line)) {
		fields[field] = true
	}
	return fields
}

func requireRowFields(t *testing.T, line string, wants ...string) {
	t.Helper()
	fields := rowFields(line)
	for _, want := range wants {
		if !fields[want] {
			t.Errorf("row misses field %q: %q", want, line)
		}
	}
}

func TestRenderViewSortsAndShowsIndicatorsAndStats(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	items := sampleBoard(t, now)
	state := ViewState{
		Scope:     "acorn · 4 Repos",
		Items:     items,
		FetchedAt: now,
	}
	rendered := renderTestView(state, 120, 30, false, now)
	if strings.Contains(rendered, "\x1b[") {
		t.Fatalf("plain render contains ANSI escapes")
	}
	header, headerLine := lineWith(t, rendered, "revdeck")
	if header != 0 || !strings.Contains(headerLine, "acorn · 4 Repos") || !strings.Contains(headerLine, "5 open") {
		t.Fatalf("header line = %q", headerLine)
	}
	_, tableHeader := lineWith(t, rendered, "STATUS")
	for _, column := range []string{"STATUS", "REPO", "PR", "TITLE", "ADD", "DEL", "LINES", "COMMITS", "WHO", "AGE"} {
		if !strings.Contains(tableHeader, column) {
			t.Errorf("table header misses %q: %q", column, tableHeader)
		}
	}

	idxMeta, metaLine := lineWith(t, rendered, "#137")
	idxDocs, docsLine := lineWith(t, rendered, "#22")
	idxGitops, gitopsLine := lineWith(t, rendered, "#44")
	idxCI, ciLine := lineWith(t, rendered, "#12")
	idxDraft, draftLine := lineWith(t, rendered, "#140")
	if idxMeta >= idxDocs || idxDocs >= idxGitops || idxGitops >= idxCI || idxCI >= idxDraft {
		t.Fatalf("unexpected order: meta=%d docs=%d gitops=%d ci=%d draft=%d\n%s", idxMeta, idxDocs, idxGitops, idxCI, idxDraft, ansi.Strip(rendered))
	}
	if !strings.HasPrefix(rowContent(metaLine), "● new") {
		t.Errorf("fresh indicator = %q", metaLine)
	}
	if !strings.HasPrefix(rowContent(docsLine), "◐ reviewed") {
		t.Errorf("reviewed indicator = %q", docsLine)
	}
	if !strings.HasPrefix(rowContent(gitopsLine), "⠋ in review") {
		t.Errorf("assigned indicator = %q", gitopsLine)
	}
	if !strings.HasPrefix(rowContent(ciLine), "✓ approved") {
		t.Errorf("approved indicator = %q", ciLine)
	}
	if !strings.HasPrefix(rowContent(draftLine), "● new") || !strings.Contains(draftLine, "[draft]") {
		t.Errorf("draft row = %q", draftLine)
	}

	requireRowFields(t, metaLine, "+22", "−1", "23", "1", "@acorn-bot", "35m")
	requireRowFields(t, docsLine, "+10", "−0", "10", "2", "@robin", "2h")
	requireRowFields(t, gitopsLine, "+120", "−30", "150", "4", "→", "@alice", "5m")
	requireRowFields(t, ciLine, "+3", "−1", "4", "3", "✓", "@bob", "3h")
	requireRowFields(t, draftLine, "+1", "−0", "[draft]", "@acorn-bot", "1m")
}

func TestAnimationAdvancesSpinnerForAssignedRows(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	model := New(Options{Scope: "acorn", Color: false, Now: func() time.Time { return now }})
	result := board.Result{Items: sampleBoard(t, now), FetchedAt: now}
	updated, _ := model.Update(loadResultMsg{result: result})
	model = updated.(Model)
	_, before := lineWith(t, model.View().Content, "#44")
	if !strings.HasPrefix(rowContent(before), "⠋ in review") {
		t.Fatalf("initial assigned indicator = %q", before)
	}
	updated, cmd := model.Update(animTickMsg(now))
	model = updated.(Model)
	if cmd == nil {
		t.Fatalf("animation tick did not schedule the next frame")
	}
	_, after := lineWith(t, model.View().Content, "#44")
	if !strings.HasPrefix(rowContent(after), "⠙ in review") {
		t.Fatalf("ticked assigned indicator = %q", after)
	}
}

func TestNavigationSelectionAndScrolling(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	items := make([]board.Item, 10)
	for index := range items {
		items[index] = board.Item{
			Repository: "acorn/repo",
			Owner:      "acorn",
			RepoName:   "repo",
			Number:     index + 1,
			Title:      fmt.Sprintf("pull request %d", index+1),
			URL:        fmt.Sprintf("https://example.test/acorn/repo/pulls/%d", index+1),
			Additions:  1,
			Deletions:  0,
			Commits:    1,
			UpdatedAt:  now.Add(-time.Duration(index) * time.Minute),
		}
	}
	model := New(Options{Scope: "acorn", Color: false, Now: func() time.Time { return now }})
	updated, _ := model.Update(tea.WindowSizeMsg{Width: 80, Height: 12})
	model = updated.(Model)
	updated, _ = model.Update(loadResultMsg{result: board.Result{Items: items, FetchedAt: now}})
	model = updated.(Model)
	if model.state.SelectedKey != "acorn/repo#1" {
		t.Fatalf("initial selection = %q", model.state.SelectedKey)
	}
	updated, _ = model.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	model = updated.(Model)
	if model.state.SelectedKey != "acorn/repo#2" {
		t.Fatalf("after j selection = %q", model.state.SelectedKey)
	}
	updated, _ = model.Update(tea.KeyPressMsg{Code: 'G'})
	model = updated.(Model)
	if model.state.SelectedKey != "acorn/repo#10" {
		t.Fatalf("after G selection = %q", model.state.SelectedKey)
	}
	if model.state.Offset == 0 {
		t.Fatalf("selection at end did not scroll the view")
	}
	updated, _ = model.Update(tea.KeyPressMsg{Code: 'g', Text: "g"})
	model = updated.(Model)
	if model.state.SelectedKey != "acorn/repo#1" || model.state.Offset != 0 {
		t.Fatalf("after g selection=%q offset=%d", model.state.SelectedKey, model.state.Offset)
	}
}

func TestOpenSelectedAndErrorMessage(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	items := sampleBoard(t, now)
	var opened string
	openErr := error(nil)
	model := New(Options{
		Scope: "acorn",
		Color: false,
		Now:   func() time.Time { return now },
		Open: func(url string) error {
			opened = url
			return openErr
		},
	})
	updated, _ := model.Update(loadResultMsg{result: board.Result{Items: items, FetchedAt: now}})
	model = updated.(Model)
	updated, cmd := model.Update(tea.KeyPressMsg{Code: 'o', Text: "o"})
	model = updated.(Model)
	if cmd == nil {
		t.Fatalf("open did not return a command")
	}
	if msg := cmd(); msg == nil {
		t.Fatalf("open command returned nil")
	} else {
		updated, _ = model.Update(msg)
		model = updated.(Model)
	}
	if _, line := lineWith(t, model.View().Content, "#137"); line == "" {
		t.Fatalf("selected item missing")
	}
	if opened != items[0].URL || !strings.Contains(opened, "/pulls/137") {
		t.Fatalf("opened URL = %q, want selected item %q", opened, items[0].URL)
	}

	openErr = errors.New("xdg-open missing")
	updated, cmd = model.Update(tea.KeyPressMsg{Code: 'o', Text: "o"})
	model = updated.(Model)
	updated, _ = model.Update(cmd())
	model = updated.(Model)
	if !strings.Contains(model.state.Message, "Open failed") {
		t.Fatalf("message = %q", model.state.Message)
	}

	// The browser of an earlier page can take longer than the next failure.
	updated, _ = model.Update(openResultMsg{})
	model = updated.(Model)
	if !strings.Contains(model.state.Message, "Open failed") {
		t.Fatalf("a late success removed the error: %q", model.state.Message)
	}
}

func TestRefreshAndPartialFailureKeepsItems(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	items := sampleBoard(t, now)
	loadCalls := 0
	model := New(Options{
		Scope: "acorn",
		Color: false,
		Now:   func() time.Time { return now },
		Load: func(_ context.Context, manual bool) board.Result {
			if !manual {
				t.Error("expected manual refresh")
			}
			loadCalls++
			return board.Result{Items: items, FetchedAt: now}
		},
	})
	updated, _ := model.Update(loadResultMsg{result: board.Result{Items: items, FetchedAt: now}})
	model = updated.(Model)

	updated, cmd := model.Update(tea.KeyPressMsg{Code: 'r', Text: "r"})
	model = updated.(Model)
	if !model.state.Loading || cmd == nil {
		t.Fatalf("refresh did not start: loading=%v cmd=%v", model.state.Loading, cmd == nil)
	}
	msg := cmd()
	updated, _ = model.Update(msg)
	model = updated.(Model)
	if loadCalls != 1 || model.state.Loading {
		t.Fatalf("load calls=%d loading=%v", loadCalls, model.state.Loading)
	}

	failedRepo := items[0].Repository
	updated, _ = model.Update(loadResultMsg{result: board.Result{
		Items:     items[1:],
		Errors:    []board.RepoError{{Repository: failedRepo, Err: errors.New("502 Bad Gateway")}},
		FetchedAt: now.Add(time.Minute),
	}})
	model = updated.(Model)
	found := false
	for _, item := range model.state.Items {
		if item.Repository == failedRepo {
			found = true
		}
	}
	if !found {
		t.Fatalf("item from failed repo disappeared: %#v", model.state.Items)
	}
	if len(model.state.Errors) != 1 || !strings.Contains(model.View().Content, "1 error") {
		t.Fatalf("error not shown: %#v", model.state.Errors)
	}
}

func TestNarrowLayoutAndMonochromeSelection(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	items := sampleBoard(t, now)
	state := ViewState{
		Scope:       "acorn · 4 Repos",
		Items:       items,
		FetchedAt:   now,
		SelectedKey: items[0].Key(),
	}
	rendered := renderTestView(state, 80, 24, false, now)
	if strings.Contains(rendered, "\x1b[") {
		t.Fatalf("plain render contains ANSI escapes")
	}
	_, selectedLine := lineWith(t, rendered, "#137")
	if !strings.HasPrefix(selectedLine, "▌ ") || !strings.HasPrefix(rowContent(selectedLine), "● new") {
		t.Fatalf("monochrome selected row = %q", selectedLine)
	}
	if _, tableHeader := lineWith(t, rendered, "STATUS"); strings.Contains(tableHeader, "WHO") || strings.Contains(tableHeader, "AGE") {
		t.Fatalf("narrow table header should hide WHO/AGE: %q", tableHeader)
	}
	if !strings.Contains(rendered, "Selected:") || !strings.Contains(rendered, "https://example.test/acorn/repo/pulls/") {
		t.Fatalf("selection info missing:\n%s", rendered)
	}
	// Every row keeps its status indicator at the start of its content.
	for _, item := range items {
		_, line := lineWith(t, rendered, fmt.Sprintf("#%d", item.Number))
		if line == "" {
			t.Fatalf("missing row for %s", item.Key())
		}
		if !strings.HasPrefix(line, "│ ") && !strings.HasPrefix(line, "▌ ") {
			t.Fatalf("row is not framed: %q", line)
		}
		content := rowContent(line)
		if !strings.HasPrefix(content, "●") && !strings.HasPrefix(content, "◐") &&
			!strings.HasPrefix(content, "⠋") && !strings.HasPrefix(content, "✓") {
			t.Fatalf("row misses status indicator: %q", line)
		}
	}
}

func TestColorIsDecorativeOnly(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	items := sampleBoard(t, now)
	state := ViewState{
		Scope:       "acorn",
		Items:       items,
		FetchedAt:   now,
		SelectedKey: items[0].Key(),
		Errors:      []board.RepoError{{Repository: "acorn/broken", Err: errors.New("upstream down")}},
	}
	plain := renderTestView(state, 120, 30, false, now)
	colored := renderTestView(state, 120, 30, true, now)
	if !strings.Contains(colored, "\x1b[") {
		t.Fatalf("colored render has no ANSI escapes")
	}
	if ansi.Strip(colored) != plain {
		t.Fatalf("colors changed the rendered text:\nplain:\n%s\nstripped:\n%s", plain, ansi.Strip(colored))
	}
}

func TestRenderStaticOmitsInteractiveChrome(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	state := ViewState{
		Scope:     "acorn",
		Items:     sampleBoard(t, now),
		FetchedAt: now,
	}
	rendered := RenderStatic(state, 120, false, now)
	if strings.Contains(rendered, "q quit") || strings.Contains(rendered, "Selected:") {
		t.Fatalf("static render contains interactive chrome:\n%s", rendered)
	}
	for _, want := range []string{"revdeck", "STATUS", "LINES", "COMMITS", "#137", "+22", "−1", "→ @alice", "#44", "[draft]"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("static render misses %q:\n%s", want, rendered)
		}
	}
	for _, line := range strings.Split(rendered, "\n") {
		if got := ansi.StringWidth(line); got != 120 {
			t.Fatalf("static line width = %d, want 120: %q", got, line)
		}
	}
}

func TestAllLinesMatchTerminalWidth(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	items := sampleBoard(t, now)
	for _, width := range []int{40, 80, 100, 120, 160} {
		for _, height := range []int{12, 24, 30} {
			state := ViewState{
				Scope:       "acorn · 4 Repos",
				Items:       items,
				FetchedAt:   now,
				SelectedKey: items[2].Key(),
				Errors:      []board.RepoError{{Repository: "acorn/broken", Err: errors.New("502 Bad Gateway")}},
			}
			rendered := renderTestView(state, width, height, false, now)
			if colored := renderTestView(state, width, height, true, now); ansi.Strip(colored) != rendered {
				t.Fatalf("color changed text at %dx%d", width, height)
			}
			lines := strings.Split(rendered, "\n")
			if len(lines) != height {
				t.Fatalf("width %d height %d: %d lines, want %d:\n%s", width, height, len(lines), height, rendered)
			}
			for index, line := range lines {
				if got := ansi.StringWidth(line); got != width {
					t.Fatalf("width %d height %d line %d: width %d: %q", width, height, index, got, line)
				}
			}
		}
	}
}

func TestEmptyStateRendering(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	rendered := renderTestView(ViewState{Scope: "acorn", Loading: true, FetchedAt: now}, 100, 24, false, now)
	if !strings.Contains(rendered, "Loading pull requests") {
		t.Fatalf("loading state missing:\n%s", rendered)
	}
	rendered = renderTestView(ViewState{Scope: "acorn", FetchedAt: now}, 100, 24, false, now)
	if !strings.Contains(rendered, "No open pull requests.") {
		t.Fatalf("empty state missing:\n%s", rendered)
	}
}

func renderTestView(state ViewState, width, height int, color bool, now time.Time) string {
	return renderView(state, width, height, color, now, computeTableLayout(state.Items, width, now))
}

func TestReviewDecisionLabels(t *testing.T) {
	for _, tc := range []struct {
		item board.Item
		want string
	}{
		{board.Item{StaleApproval: true}, "↻ re-review"},
		{board.Item{StaleApproval: true, ChangesRequested: true}, "✗ changes"},
		{board.Item{ChangesRequested: true, Assignees: []string{"alice"}}, "⠋ changes"},
		{board.Item{StaleApproval: true, Approved: true}, "✓ approved"},
	} {
		if label, _ := statusInfo(tc.item, 0); label != tc.want {
			t.Errorf("%q, want %q", label, tc.want)
		}
	}
}

func TestRefreshSelectionAndStaleRows(t *testing.T) {
	now := time.Now()
	m := New(Options{})
	items := []board.Item{{Repository: "a/b", Number: 1}, {Repository: "a/b", Number: 2}, {Repository: "a/b", Number: 3}}
	m.applyResult(board.Result{Items: items, FetchedAt: now})
	m.selectIndex(1)
	m.applyResult(board.Result{Items: []board.Item{items[0], items[2]}, FetchedAt: now})
	if m.state.SelectedKey != items[2].Key() {
		t.Fatal(m.state.SelectedKey)
	}
	m.applyResult(board.Result{Errors: []board.RepoError{{Repository: "a/b", Err: errors.New("offline")}}, FetchedAt: now.Add(time.Minute)})
	m.applyResult(board.Result{Errors: []board.RepoError{{Repository: "a/b", Err: errors.New("offline")}}, FetchedAt: now.Add(2 * time.Minute)})
	if !m.state.Stale["a/b"].Equal(now) || strings.Count(m.View().Content, "! stale") != 3 {
		t.Fatal(m.View().Content)
	}
	m.applyResult(board.Result{Items: items[:1], FetchedAt: now.Add(time.Hour)})
	if len(m.state.Stale) > 0 || m.state.SelectedKey != items[0].Key() {
		t.Fatal(m.state)
	}
}

func TestNewPullRequestSound(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	items := sampleBoard(t, now)
	plays := 0
	var callbackErr error
	model := New(Options{
		Scope: "acorn",
		Color: false,
		Now:   func() time.Time { return now },
		OnNewPR: func() error {
			plays++
			return callbackErr
		},
	})
	update := func(result board.Result) {
		t.Helper()
		updated, _ := model.Update(loadResultMsg{result: result})
		model = updated.(Model)
	}

	// A repository without pull requests counts as loaded, so its first one rings.
	update(board.Result{Items: items, Loaded: []string{"acorn/new"}, FetchedAt: now})
	update(board.Result{Items: items, FetchedAt: now.Add(time.Minute)})
	if plays != 0 {
		t.Fatalf("initial and unchanged refreshes played %d times", plays)
	}

	firstNew := board.Item{Repository: "acorn/new", Number: 1, Title: "feat: fresh"}
	secondNew := board.Item{Repository: "acorn/new", Number: 2, Title: "feat: also fresh"}
	update(board.Result{Items: append(append([]board.Item{}, items...), firstNew, secondNew), FetchedAt: now.Add(2 * time.Minute)})
	if plays != 1 {
		t.Fatalf("refresh with two new pull requests played %d times, want 1", plays)
	}

	update(board.Result{Items: append(append([]board.Item{}, items...), firstNew, secondNew), FetchedAt: now.Add(3 * time.Minute)})
	if plays != 1 {
		t.Fatalf("unchanged refresh after new pull requests played %d times", plays)
	}

	update(board.Result{
		Items:     items,
		Errors:    []board.RepoError{{Repository: items[0].Repository, Err: errors.New("502 Bad Gateway")}},
		FetchedAt: now.Add(4 * time.Minute),
	})
	if plays != 1 {
		t.Fatalf("partial failure with preserved rows played %d times", plays)
	}

	callbackErr = errors.New("no audio player found")
	thirdNew := board.Item{Repository: "acorn/new", Number: 3, Title: "feat: another"}
	update(board.Result{Items: append(append([]board.Item{}, items...), firstNew, thirdNew), FetchedAt: now.Add(5 * time.Minute)})
	if plays != 2 || !strings.Contains(model.state.Message, "Sound failed: no audio player found") {
		t.Fatalf("sound error: plays=%d message=%q", plays, model.state.Message)
	}
}

func TestNoSoundForExistingPullRequestsOfRecoveredRepository(t *testing.T) {
	plays := 0
	m := New(Options{OnNewPR: func() error { plays++; return nil }})
	first := board.Item{Repository: "a/b", Number: 1}
	second := board.Item{Repository: "a/b", Number: 2}
	m.applyResult(board.Result{Errors: []board.RepoError{{Repository: "a/b", Err: errors.New("offline")}}})
	m.applyResult(board.Result{Items: []board.Item{first}, Loaded: []string{"a/b"}})
	if plays != 0 {
		t.Fatal("existing pull request rang after the repository recovered")
	}
	m.applyResult(board.Result{Items: []board.Item{first, second}, Loaded: []string{"a/b"}})
	if plays != 1 {
		t.Fatalf("new pull request rang %d times, want 1", plays)
	}
}

func TestAssignedPullRequestIsInReviewEvenWhenReviewed(t *testing.T) {
	item := board.Item{Assignees: []string{"alice"}, Reviewers: []string{"bob"}}
	if label, _ := statusInfo(item, 0); !strings.HasSuffix(label, " in review") {
		t.Fatalf("label = %q", label)
	}
}

func TestCompactStats(t *testing.T) {
	item := board.Item{Repository: "acorn/alpha", Number: 123, Title: "A long change", Commits: 37, Additions: 200, Deletions: 23}
	view := RenderStatic(ViewState{Items: []board.Item{item}}, 40, false, time.Now())
	for _, want := range []string{"LINES", "COMMITS", "#123", "223", "37"} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %q in %s", want, view)
		}
	}
}

func TestCleanTextStripsControlAndFormatCharacters(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"whitespace", "  title\nwith\ttabs\r", "title with tabs"},
		{"ansi and del", "a\x1b[31mb\x7fc", "a[31mbc"},
		{"c1 controls", "safe\u009b31mred\u0085next", "safe31mrednext"},
		{"bidi format", "ok\u202eabc\u200e", "okabc"},
	}
	for _, test := range tests {
		if got := cleanText(test.in); got != test.want {
			t.Errorf("%s: cleanText(%q) = %q, want %q", test.name, test.in, got, test.want)
		}
	}
}
