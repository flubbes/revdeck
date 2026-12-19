package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flubbes/revdeck/internal/board"
)

// contractHelpTokens is the public CLI surface documented in --help. These
// names must keep working; additions are allowed.
var contractHelpTokens = []string{
	"revdeck github",
	"revdeck gh",
	"revdeck forgejo",
	"revdeck fj",
	"--url",
	"--token",
	"--org",
	"--team",
	"--repo",
	"--interval",
	"--once",
	"--json",
	"--no-color",
	"--no-sound",
	"--version",
	"--help",
	"FORGEJO_URL",
	"FORGEJO_TOKEN",
	"FORGEJO_ORG",
	"FORGEJO_TEAM",
	"FORGEJO_REPOS",
	"GITHUB_URL",
	"GH_TOKEN",
	"GITHUB_TOKEN",
	"GITHUB_ORG",
	"GITHUB_TEAM",
	"GITHUB_REPOS",
}

var updateCLIContract = flag.Bool("update-cli-contract", false, "rewrite internal/cli/testdata/cli-json-contract.json")

func contractRun(t *testing.T, args []string) (int, string, string) {
	t.Helper()
	var out, errOut strings.Builder
	code := Run(context.Background(), args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func contractJSON(t *testing.T, output string) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal([]byte(output), &payload); err != nil {
		t.Fatalf("decode JSON: %v\n%s", err, output)
	}
	for _, key := range []string{"scope", "fetched_at", "items", "errors"} {
		if _, ok := payload[key]; !ok {
			t.Errorf("JSON output misses top-level key %q", key)
		}
	}
	return payload
}

func requireContractSuccess(t *testing.T, args []string) string {
	t.Helper()
	code, stdout, stderr := contractRun(t, args)
	if code != 0 || stderr != "" {
		t.Fatalf("run %v: exit=%d stderr=%q stdout=%s", args, code, stderr, stdout)
	}
	return stdout
}

func TestCLIContractHelpVersionAndUsage(t *testing.T) {
	cleanEnv(t)
	for _, args := range [][]string{{"--help"}, {"-h"}, {"help"}} {
		code, stdout, stderr := contractRun(t, args)
		if code != 0 || stderr != "" {
			t.Fatalf("%v: exit=%d stderr=%q", args, code, stderr)
		}
		for _, token := range contractHelpTokens {
			if !strings.Contains(stdout, token) {
				t.Errorf("help %v misses contract token %q", args, token)
			}
		}
	}
	for _, args := range [][]string{
		{"--version"},
		{"version"},
		{"github", "--version"},
		{"gh", "--version"},
		{"forgejo", "--version"},
		{"fj", "--version"},
	} {
		code, stdout, stderr := contractRun(t, args)
		if code != 0 || stderr != "" {
			t.Fatalf("%v: exit=%d stderr=%q", args, code, stderr)
		}
		if !strings.HasPrefix(stdout, "revdeck ") || !strings.HasSuffix(stdout, "\n") ||
			strings.Count(stdout, "\n") != 1 || len(strings.Fields(stdout)) != 2 {
			t.Fatalf("%v: version output = %q, want one revdeck version line", args, stdout)
		}
	}
	for _, subcommand := range []string{"github", "gh", "forgejo", "fj"} {
		code, stdout, stderr := contractRun(t, []string{subcommand, "--help"})
		if code != 0 || stderr != "" || !strings.Contains(stdout, "Usage:") || !strings.Contains(stdout, "--no-sound") {
			t.Fatalf("%s --help: exit=%d stderr=%q stdout=%s", subcommand, code, stderr, stdout)
		}
	}

	usage := []struct {
		name       string
		args       []string
		wantCode   int
		wantStderr string
	}{
		{"no arguments", nil, 2, "choose subcommand"},
		{"unknown subcommand", []string{"unknown"}, 2, "unknown subcommand"},
		{"unknown flag", []string{"fj", "--not-a-flag"}, 2, "flag provided but not defined"},
		{"positional argument", []string{"fj", "--once", "extra"}, 2, "unexpected positional argument"},
		{"invalid interval", []string{"fj", "--interval", "0s", "--once"}, 2, "interval must be greater than zero"},
		{"missing token", []string{"fj", "--url", "https://example.test", "--once"}, 1, "FORGEJO_TOKEN is required"},
		{"missing url", []string{"fj", "--token", "contract-token", "--org", "acorn", "--once"}, 1, "url is required"},
	}
	for _, test := range usage {
		t.Run(test.name, func(t *testing.T) {
			code, stdout, stderr := contractRun(t, test.args)
			if code != test.wantCode || !strings.Contains(stderr, test.wantStderr) || stdout != "" {
				t.Fatalf("args %v: exit=%d stdout=%q stderr=%q", test.args, code, stdout, stderr)
			}
		})
	}
}

func contractJSONFixture() board.Result {
	mergeable := true
	unmergeable := false
	created := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	updated := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	items := []board.Item{
		{Repository: "acorn/alpha", Number: 1, Title: "new", URL: "https://example.test/acorn/alpha/pulls/1", Author: "alice", Additions: 1, Deletions: 2, ChangedFiles: 3, Commits: 4, Mergeable: &mergeable, CreatedAt: created, UpdatedAt: updated},
		{Repository: "acorn/alpha", Number: 2, Title: "reviewed", URL: "https://example.test/acorn/alpha/pulls/2", Author: "bob", Reviewers: []string{"carol"}, StaleApproval: true, Draft: true, Additions: 5, Deletions: 6, ChangedFiles: 7, Commits: 8, Mergeable: &unmergeable, CreatedAt: created, UpdatedAt: updated},
		{Repository: "acorn/alpha", Number: 3, Title: "in_review_new", URL: "https://example.test/acorn/alpha/pulls/3", Author: "alice", Assignees: []string{"dave"}, ChangesRequested: true, Additions: 9, Deletions: 10, ChangedFiles: 11, Commits: 12, CreatedAt: created, UpdatedAt: updated},
		{Repository: "acorn/alpha", Number: 4, Title: "in_review_reviewed", URL: "https://example.test/acorn/alpha/pulls/4", Author: "bob", Assignees: []string{"dave"}, Reviewers: []string{"erin"}, Additions: 13, Deletions: 14, ChangedFiles: 15, Commits: 16, CreatedAt: created, UpdatedAt: updated},
		{Repository: "acorn/alpha", Number: 5, Title: "approved", URL: "https://example.test/acorn/alpha/pulls/5", Author: "alice", Approved: true, Reviewers: []string{"frank"}, Approvers: []string{"frank"}, Additions: 17, Deletions: 18, ChangedFiles: 19, Commits: 20, CreatedAt: created, UpdatedAt: updated},
		{Repository: "acorn/alpha", Number: 6, Title: "approved_in_review", URL: "https://example.test/acorn/alpha/pulls/6", Author: "bob", Approved: true, Assignees: []string{"dave"}, Reviewers: []string{"frank"}, Approvers: []string{"frank"}, Additions: 21, Deletions: 22, ChangedFiles: 23, Commits: 24, CreatedAt: created, UpdatedAt: updated},
	}
	return board.Result{
		FetchedAt: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC),
		Items:     items,
		Errors:    []board.RepoError{{Repository: "acorn/beta", Err: errors.New("502 Bad Gateway")}},
	}
}

func TestCLIContractJSONGolden(t *testing.T) {
	cleanEnv(t)
	result := contractJSONFixture()
	states := map[string]bool{}
	for _, item := range result.Items {
		states[item.State().String()] = true
	}
	for _, state := range []string{"new", "reviewed", "in_review_new", "in_review_reviewed", "approved", "approved_in_review"} {
		if !states[state] {
			t.Fatalf("contract fixture does not cover state %q", state)
		}
	}

	var output bytes.Buffer
	if err := writeJSON(&output, "acorn · 1 Repo", result); err != nil {
		t.Fatalf("writeJSON: %v", err)
	}
	path := filepath.Join("testdata", "cli-json-contract.json")
	if *updateCLIContract {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("create testdata: %v", err)
		}
		if err := os.WriteFile(path, output.Bytes(), 0o644); err != nil {
			t.Fatalf("update contract: %v", err)
		}
	}
	golden, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read contract: %v", err)
	}
	if !bytes.Equal(output.Bytes(), golden) {
		t.Fatalf("CLI JSON contract changed.\nRegenerate deliberately with:\n  go test ./internal/cli -run '^TestCLIContractJSONGolden$' -update-cli-contract")
	}
}

func TestCLIContractJSONEndToEnd(t *testing.T) {
	cleanEnv(t)
	server := newFakeServer(t)
	stdout := requireContractSuccess(t, []string{
		"fj", "--url", server.URL, "--token", "test-token", "--repo", "acorn/alpha", "--json",
	})
	payload := contractJSON(t, stdout)
	items, ok := payload["items"].([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("JSON items = %v, want 2 pull requests", payload["items"])
	}
}

func TestCLIContractProviderSurface(t *testing.T) {
	t.Run("forgejo flags and alias", func(t *testing.T) {
		cleanEnv(t)
		server := newFakeServer(t)
		stdout := requireContractSuccess(t, []string{
			"fj", "--url", server.URL, "--token", "test-token",
			"--org", "acorn", "--team", "bots", "--repo", "acorn/alpha",
			"--interval", "5s", "--once", "--json", "--no-color", "--no-sound",
		})
		if payload := contractJSON(t, stdout); len(payload["items"].([]any)) == 0 {
			t.Fatalf("JSON output has no items")
		}
	})

	t.Run("forgejo env selection", func(t *testing.T) {
		cleanEnv(t)
		server := newFakeServer(t)
		t.Setenv("FORGEJO_URL", server.URL)
		t.Setenv("FORGEJO_TOKEN", "test-token")
		t.Setenv("FORGEJO_REPOS", "acorn/alpha")
		t.Setenv("FORGEJO_TEAM", "acorn/bots")
		t.Setenv("FORGEJO_ORG", "other")
		stdout := requireContractSuccess(t, []string{"fj", "--json"})
		if payload := contractJSON(t, stdout); payload["scope"] != "acorn/alpha" {
			t.Fatalf("scope = %v, want acorn/alpha (FORGEJO_REPOS wins)", payload["scope"])
		}

		cleanEnv(t)
		server = newFakeServer(t)
		t.Setenv("FORGEJO_URL", server.URL)
		t.Setenv("FORGEJO_TOKEN", "test-token")
		t.Setenv("FORGEJO_ORG", "acorn")
		t.Setenv("FORGEJO_TEAM", "bots")
		stdout = requireContractSuccess(t, []string{"forgejo", "--json"})
		if payload := contractJSON(t, stdout); payload["scope"] != "acorn/bots · 2 Repos" {
			t.Fatalf("scope = %v, want acorn/bots · 2 Repos", payload["scope"])
		}

		cleanEnv(t)
		server = newFakeServer(t)
		t.Setenv("FORGEJO_URL", server.URL)
		t.Setenv("FORGEJO_TOKEN", "test-token")
		t.Setenv("FORGEJO_ORG", "acorn")
		stdout = requireContractSuccess(t, []string{"fj", "--json"})
		if payload := contractJSON(t, stdout); payload["scope"] != "acorn · 2 Repos" {
			t.Fatalf("scope = %v, want acorn · 2 Repos", payload["scope"])
		}
	})

	t.Run("github flags and alias", func(t *testing.T) {
		cleanEnv(t)
		server := newFakeGitHubServer(t)
		stdout := requireContractSuccess(t, []string{
			"gh", "--url", server.URL, "--token", "test-token", "--repo", "acorn/alpha", "--json",
		})
		if payload := contractJSON(t, stdout); len(payload["items"].([]any)) != 1 {
			t.Fatalf("JSON items = %v, want 1 pull request", payload["items"])
		}
	})

	t.Run("github env token and repositories", func(t *testing.T) {
		cleanEnv(t)
		server := newFakeGitHubServer(t)
		t.Setenv("GITHUB_URL", server.URL)
		t.Setenv("GITHUB_TOKEN", "test-token")
		t.Setenv("GITHUB_REPOS", "acorn/alpha")
		t.Setenv("GITHUB_TEAM", "acorn/bots")
		t.Setenv("GITHUB_ORG", "other")
		stdout := requireContractSuccess(t, []string{"github", "--json"})
		if payload := contractJSON(t, stdout); payload["scope"] != "acorn/alpha" {
			t.Fatalf("scope = %v, want acorn/alpha", payload["scope"])
		}
	})

	t.Run("github gh token takes precedence", func(t *testing.T) {
		cleanEnv(t)
		server := newFakeGitHubServer(t)
		t.Setenv("GITHUB_URL", server.URL)
		t.Setenv("GH_TOKEN", "test-token")
		t.Setenv("GITHUB_TOKEN", "wrong-token")
		t.Setenv("GITHUB_REPOS", "acorn/alpha")
		stdout := requireContractSuccess(t, []string{"github", "--json"})
		if payload := contractJSON(t, stdout); payload["scope"] != "acorn/alpha" {
			t.Fatalf("scope = %v, want acorn/alpha", payload["scope"])
		}
	})
}

func newContractFailureServer(t *testing.T) *httptest.Server {
	t.Helper()
	write := func(w http.ResponseWriter, status int, payload any) {
		w.Header().Set("Content-Type", "application/json")
		if status != http.StatusOK {
			w.WriteHeader(status)
		}
		if err := json.NewEncoder(w).Encode(payload); err != nil {
			t.Errorf("encode contract response: %v", err)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "token test-token" {
			t.Errorf("unexpected contract request %s %s auth=%q", r.Method, r.URL.Path, r.Header.Get("Authorization"))
			http.Error(w, "unexpected", http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/api/v1/orgs/acorn/repos":
			write(w, http.StatusOK, []map[string]any{
				{"id": 1, "name": "alpha", "full_name": "acorn/alpha"},
				{"id": 2, "name": "beta", "full_name": "acorn/beta"},
			})
		case "/api/v1/orgs/broken/repos":
			write(w, http.StatusOK, []map[string]any{{"id": 2, "name": "beta", "full_name": "acorn/beta"}})
		case "/api/v1/repos/acorn/alpha/pulls":
			write(w, http.StatusOK, []map[string]any{{
				"number": 1, "title": "feat: alpha", "state": "open",
				"html_url":  "https://example.test/acorn/alpha/pulls/1",
				"user":      map[string]any{"login": "alice"},
				"additions": 1, "deletions": 0, "changed_files": 1,
				"created_at": "2026-12-18T09:00:00Z", "updated_at": "2026-12-18T10:00:00Z",
				"merge_base": "base-sha", "head": map[string]any{"sha": "head-sha"},
			}})
		case "/api/v1/repos/acorn/alpha/pulls/1/reviews":
			write(w, http.StatusOK, []map[string]any{})
		case "/api/v1/repos/acorn/alpha/compare/base-sha...head-sha":
			write(w, http.StatusOK, map[string]any{"total_commits": 1})
		case "/api/v1/repos/acorn/beta/pulls":
			write(w, http.StatusBadGateway, map[string]string{"message": "upstream down"})
		default:
			t.Errorf("unexpected contract request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestCLIContractFailureExitCodes(t *testing.T) {
	cleanEnv(t)
	server := newContractFailureServer(t)
	for _, mode := range []string{"--json", "--once"} {
		t.Run("partial "+mode, func(t *testing.T) {
			code, stdout, stderr := contractRun(t, []string{
				"fj", "--url", server.URL, "--token", "test-token", "--org", "acorn", mode,
			})
			if code != 0 || stderr != "" || stdout == "" {
				t.Fatalf("partial failure %s: exit=%d stderr=%q stdout=%q", mode, code, stderr, stdout)
			}
			if mode == "--json" {
				payload := contractJSON(t, stdout)
				if errorsList := payload["errors"].([]any); len(errorsList) != 1 {
					t.Fatalf("partial errors = %v, want one error", errorsList)
				}
			}
		})

		t.Run("total "+mode, func(t *testing.T) {
			code, stdout, stderr := contractRun(t, []string{
				"fj", "--url", server.URL, "--token", "test-token", "--org", "broken", mode,
			})
			if code != 1 || !strings.Contains(stderr, "revdeck: acorn/beta:") || !strings.Contains(stderr, "502") {
				t.Fatalf("total failure %s: exit=%d stderr=%q stdout=%q", mode, code, stderr, stdout)
			}
			if mode == "--json" {
				payload := contractJSON(t, stdout)
				if items := payload["items"].([]any); len(items) != 0 {
					t.Fatalf("total failure items = %v, want []", items)
				}
				if errorsList := payload["errors"].([]any); len(errorsList) != 1 {
					t.Fatalf("total failure errors = %v, want one error", errorsList)
				}
			}
		})
	}
}
