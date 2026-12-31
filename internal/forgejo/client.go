// Package forgejo is a small read-only client for the subset of the Forgejo
// API needed by revdeck.
package forgejo

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/flubbes/revdeck/internal/apiclient"
	"github.com/flubbes/revdeck/internal/provider"
)

const (
	pageSize = 50
	maxPages = 200
)

// Repository is a Forgejo repository reference.
type Repository = provider.Repository

// User is the login-bearing subset of a Forgejo user.
type User = provider.User

// Team is the subset of a Forgejo team needed to resolve team repositories.
type Team = provider.Team

// Pull is the subset of an open pull request shown by the board.
type Pull = provider.Pull

// Review is a submitted pull request review.
type Review = provider.Review

type compareResponse struct {
	TotalCommits int `json:"total_commits"`
}

// HTTPError is a non-successful Forgejo API response.
type HTTPError = apiclient.HTTPError

// Client talks to a single Forgejo instance. It only issues GET requests.
type Client struct {
	api       *apiclient.Client
	compareMu sync.Mutex
	counts    map[string]int
}

// New creates a client. instanceURL may be the instance root or already end in
// /api/v1.
func New(instanceURL, token string, httpClient *http.Client) (*Client, error) {
	if _, err := apiclient.ParseInstanceURL("forgejo", instanceURL); err != nil {
		return nil, err
	}
	base := strings.TrimRight(strings.TrimSpace(instanceURL), "/")
	if !strings.HasSuffix(base, "/api/v1") {
		base += "/api/v1"
	}
	api := apiclient.NewClient(apiclient.Config{
		BaseURL:    base,
		Token:      token,
		AuthScheme: "token",
		Header:     map[string]string{"Accept": "application/json"},
		HTTPClient: httpClient,
	})
	return &Client{api: api, counts: make(map[string]int)}, nil
}

// ListOrgRepositories returns every repository in an organization.
func (c *Client) ListOrgRepositories(ctx context.Context, org string) ([]Repository, error) {
	return listPages[Repository](ctx, c, "/orgs/"+url.PathEscape(org)+"/repos", nil)
}

// ListTeamRepositories resolves a team by name inside org and returns its
// repositories.
func (c *Client) ListTeamRepositories(ctx context.Context, org, teamName string) ([]Repository, error) {
	teams, err := listPages[Team](ctx, c, "/orgs/"+url.PathEscape(org)+"/teams", nil)
	if err != nil {
		return nil, err
	}
	var teamID int64
	for _, team := range teams {
		if strings.EqualFold(team.Name, teamName) {
			teamID = team.ID
			break
		}
	}
	if teamID == 0 {
		return nil, fmt.Errorf("team %q not found in organization %q", teamName, org)
	}
	return listPages[Repository](ctx, c, "/teams/"+strconv.FormatInt(teamID, 10)+"/repos", nil)
}

// ListOpenPulls returns the open pull requests of a repository.
func (c *Client) ListOpenPulls(ctx context.Context, repo Repository) ([]Pull, error) {
	owner, name, err := repo.Parts()
	if err != nil {
		return nil, err
	}
	pulls, err := listPages[Pull](ctx, c, "/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(name)+"/pulls", url.Values{"state": {"open"}})
	if err != nil {
		return nil, err
	}
	open := pulls[:0]
	for _, pull := range pulls {
		if pull.State == "" || pull.State == "open" {
			open = append(open, pull)
		}
	}
	return open, nil
}

// LoadPull returns the reviews and commit count for one open pull request.
func (c *Client) LoadPull(ctx context.Context, repo Repository, pull Pull) (provider.PullDetails, error) {
	reviews, err := c.ListReviews(ctx, repo, pull.Number)
	if err != nil {
		return provider.PullDetails{}, err
	}
	commits, err := c.CommitCount(ctx, repo, pull)
	if err != nil {
		return provider.PullDetails{}, err
	}
	return provider.PullDetails{Pull: pull, Reviews: reviews, Commits: commits}, nil
}

// ListReviews returns the reviews of a pull request.
func (c *Client) ListReviews(ctx context.Context, repo Repository, number int) ([]Review, error) {
	owner, name, err := repo.Parts()
	if err != nil {
		return nil, err
	}
	path := fmt.Sprintf("/repos/%s/%s/pulls/%d/reviews", url.PathEscape(owner), url.PathEscape(name), number)
	return listPages[Review](ctx, c, path, nil)
}

// CommitCount returns the number of commits in a pull request. It uses the
// compare endpoint from the merge base to the head, which reports
// total_commits independently of diff truncation.
func (c *Client) CommitCount(ctx context.Context, repo Repository, pull Pull) (int, error) {
	owner, name, err := repo.Parts()
	if err != nil {
		return 0, err
	}
	if pull.MergeBase != "" && pull.Head.SHA != "" {
		path := fmt.Sprintf("/repos/%s/%s/compare/%s...%s",
			url.PathEscape(owner), url.PathEscape(name), url.PathEscape(pull.MergeBase), url.PathEscape(pull.Head.SHA))
		// The compare path includes the repository, merge base and head.
		c.compareMu.Lock()
		count, cached := c.counts[path]
		c.compareMu.Unlock()
		if cached {
			return count, nil
		}
		var compare compareResponse
		_, err := c.api.GetJSON(ctx, path, nil, &compare)
		if err == nil {
			c.compareMu.Lock()
			if len(c.counts) >= 4096 {
				clear(c.counts)
			}
			c.counts[path] = compare.TotalCommits
			c.compareMu.Unlock()
			return compare.TotalCommits, nil
		}
		var httpErr *HTTPError
		if !errors.As(err, &httpErr) || httpErr.StatusCode == http.StatusUnauthorized || httpErr.StatusCode == http.StatusForbidden {
			return 0, err
		}
	}
	// Fallback for responses without merge_base: count the commits endpoint.
	pullsPath := fmt.Sprintf("/repos/%s/%s/pulls/%d/commits", url.PathEscape(owner), url.PathEscape(name), pull.Number)
	commits, err := listPages[struct{}](ctx, c, pullsPath, nil)
	if err != nil {
		return 0, err
	}
	return len(commits), nil
}

func listPages[T any](ctx context.Context, c *Client, path string, query url.Values) ([]T, error) {
	var all []T
	for page := 1; ; page++ {
		if page > maxPages {
			return nil, fmt.Errorf("pagination limit reached for %s", path)
		}
		q := url.Values{}
		for key, values := range query {
			q[key] = append([]string(nil), values...)
		}
		q.Set("limit", strconv.Itoa(pageSize))
		q.Set("page", strconv.Itoa(page))
		var items []T
		headers, err := c.api.GetJSON(ctx, path, q, &items)
		if err != nil {
			return nil, err
		}
		if items == nil {
			return nil, fmt.Errorf("unexpected answer without a list for %s", path)
		}
		all = append(all, items...)
		// Use pagination metadata without forwarding credentials to a Link URL.
		total, _ := strconv.Atoi(headers.Get("X-Total-Count"))
		links := strings.Join(headers.Values("Link"), ",")
		if strings.Contains(links, `rel="next"`) || strings.Contains(links, "rel=next") || len(all) < total {
			if len(items) == 0 {
				return nil, fmt.Errorf("empty intermediate page for %s", path)
			}
			continue
		}
		if links != "" || total > 0 || len(items) < pageSize {
			return all, nil
		}
	}
}
