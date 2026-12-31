package e2e

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
)

// service is a real public server that the simulated one must resemble.
type service struct {
	kind, api, owner, repo string
	pageSize               string
	reviewStates           []string
}

// TestSimulationMatchesRealServices reads public pull requests from GitHub and
// Codeberg and fails when they no longer look like the simulated answers. It
// needs the internet, so it only runs with REVDECK_DRIFT=1. Team lists are not
// covered because no service shows them without a login.
func TestSimulationMatchesRealServices(t *testing.T) {
	if os.Getenv("REVDECK_DRIFT") == "" {
		t.Skip("set REVDECK_DRIFT=1 to compare with GitHub and Codeberg")
	}
	for _, s := range []service{
		{"github", "https://api.github.com", "cli", "cli/cli", "per_page=100",
			[]string{"APPROVED", "CHANGES_REQUESTED", "COMMENTED", "DISMISSED", "PENDING"}},
		{"forgejo", "https://codeberg.org/api/v1", "forgejo", "forgejo/forgejo", "limit=50",
			[]string{"APPROVED", "REQUEST_CHANGES", "COMMENT", "PENDING", "REQUEST_REVIEW"}},
	} {
		t.Run(s.kind, func(t *testing.T) {
			f := newForge(t, s.kind, &repo{name: "acorn/alpha"})
			p := &pull{number: 1, author: "ann", assignees: []string{"bob"}}

			repos, _ := s.list(t, "/orgs/"+s.owner+"/repos?"+s.pageSize+"&page=1")
			s.compare(t, "repository", f.repoJSON(f.repos[0]), repos[0])

			listPath := "/repos/" + s.repo + "/pulls?state=open&" + s.pageSize
			pulls, header := s.list(t, listPath+"&page=1")
			s.compare(t, "pull request in a list", f.pullJSON(f.repos[0], p, false), pulls[0])
			if len(pulls) == 50 || len(pulls) == 100 {
				if !strings.Contains(header.Get("Link"), `rel="next"`) {
					t.Errorf("a full page has no next link: %q", header.Get("Link"))
				}
			}
			if s.kind == "forgejo" && header.Get("X-Total-Count") == "" {
				t.Error("no X-Total-Count")
			}
			if s.kind == "github" && header.Get("ETag") == "" {
				t.Error("no ETag")
			}
			if beyond, header := s.list(t, listPath+"&page=150"); len(beyond) != 0 || strings.Contains(header.Get("Link"), `rel="next"`) {
				t.Errorf("a page after the end has %d entries and Link %q", len(beyond), header.Get("Link"))
			}

			reviewed := false
			for _, entry := range pulls[:min(len(pulls), 15)] {
				path := fmt.Sprintf("/repos/%s/pulls/%v", s.repo, entry.(object)["number"])
				reviews, _ := s.list(t, path+"/reviews?"+s.pageSize+"&page=1")
				for _, r := range reviews {
					if state, _ := r.(object)["state"].(string); !slices.Contains(s.reviewStates, state) {
						t.Errorf("unknown review state %q in %s", state, path)
					}
				}
				if len(reviews) == 0 {
					continue
				}
				reviewed = true
				s.compare(t, "review", f.reviewJSON(1, review{user: "bob", state: "APPROVED", commit: "c"}), reviews[0])
				var single any
				s.get(t, path, &single)
				s.compare(t, "single pull request", f.pullJSON(f.repos[0], p, true), single)
				if s.kind == "forgejo" {
					detail := single.(object)
					var compare any
					s.get(t, fmt.Sprintf("/repos/%s/compare/%v...%v", s.repo, detail["merge_base"], detail["head"].(object)["sha"]), &compare)
					s.compare(t, "comparison", object{"total_commits": 1}, compare)
				}
				break
			}
			if !reviewed {
				t.Error("no reviewed pull request found, choose another repository")
			}
		})
	}
}

// TestRealGitHub runs the program against github.com when a token is available.
func TestRealGitHub(t *testing.T) {
	real := os.Getenv("GITHUB_TOKEN")
	if os.Getenv("REVDECK_DRIFT") == "" || real == "" {
		t.Skip("set REVDECK_DRIFT=1 and GITHUB_TOKEN to use github.com")
	}
	result := run(t, newSandbox(t, nil, "GITHUB_TOKEN="+real), "github", "--json", "--repo", "flubbes/revdeck")
	if result.code != 0 || !strings.Contains(result.stdout, `"errors": []`) {
		t.Errorf("exit %d: %s", result.code, strings.ReplaceAll(result.stderr, real, "[redacted]"))
	}
}

func (s service) get(t *testing.T, path string, out any) http.Header {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, s.api+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("User-Agent", "revdeck")
	if real := os.Getenv("GITHUB_TOKEN"); s.kind == "github" && real != "" {
		request.Header.Set("Authorization", "Bearer "+real)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %s, %v", path, response.Status, err)
	}
	if err := json.Unmarshal(body, out); err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	return response.Header
}

// list reads one page. Revdeck treats null instead of a list as an error.
func (s service) list(t *testing.T, path string) ([]any, http.Header) {
	t.Helper()
	var entries []any
	header := s.get(t, path, &entries)
	if entries == nil {
		t.Fatalf("GET %s: null instead of a list", path)
	}
	return entries, header
}

// compare checks that every simulated field exists for real with the same type.
func (s service) compare(t *testing.T, what string, simulated, real any) {
	t.Helper()
	data, err := json.Marshal(simulated)
	if err != nil {
		t.Fatal(err)
	}
	var plain any
	if err := json.Unmarshal(data, &plain); err != nil {
		t.Fatal(err)
	}
	for _, difference := range differences(what, plain, real) {
		t.Error(difference)
	}
}

func differences(path string, simulated, real any) []string {
	if simulated == nil || real == nil {
		return nil // optional values, such as the assignee
	}
	if fmt.Sprintf("%T", simulated) != fmt.Sprintf("%T", real) {
		return []string{fmt.Sprintf("%s: simulated as %T, really %T", path, simulated, real)}
	}
	var found []string
	switch value := simulated.(type) {
	case object:
		for key, inner := range value {
			actual, ok := real.(object)[key]
			if !ok {
				found = append(found, path+"."+key+": does not exist")
				continue
			}
			found = append(found, differences(path+"."+key, inner, actual)...)
		}
	case []any:
		if actual := real.([]any); len(value) > 0 && len(actual) > 0 {
			found = differences(path+"[0]", value[0], actual[0])
		}
	}
	return found
}
