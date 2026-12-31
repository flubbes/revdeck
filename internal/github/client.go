// Package github is a small read-only client for the subset of the GitHub
// REST API needed by revdeck.
package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/flubbes/revdeck/internal/apiclient"
	"github.com/flubbes/revdeck/internal/provider"
)

const (
	pageSize   = 100
	maxPages   = 200
	apiVersion = "2022-11-28"
)

// Client talks to a single GitHub instance. It only issues GET requests.
type Client struct {
	api *apiclient.Client
}

// New creates a client from the GitHub web URL, for example
// https://github.com or a GitHub Enterprise Server URL.
func New(instanceURL, token string, httpClient *http.Client) (*Client, error) {
	parsed, err := apiclient.ParseInstanceURL("github", instanceURL)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(strings.TrimSpace(instanceURL), "/")
	if strings.EqualFold(parsed.Hostname(), "github.com") && parsed.Port() == "" {
		base = "https://api.github.com"
	} else if !strings.HasSuffix(strings.ToLower(base), "/api/v3") {
		base += "/api/v3"
	}
	return &Client{api: apiclient.NewClient(apiclient.Config{
		BaseURL:    base,
		Token:      token,
		AuthScheme: "Bearer",
		Header: map[string]string{
			"Accept":               "application/vnd.github+json",
			"X-GitHub-Api-Version": apiVersion,
		},
		HTTPClient: httpClient,
	})}, nil
}

// ListOrgRepositories returns repositories of an organization, or of a
// personal account when the organization lookup returns 404.
func (c *Client) ListOrgRepositories(ctx context.Context, org string) ([]provider.Repository, error) {
	repos, err := listPages[provider.Repository](ctx, c, "/orgs/"+url.PathEscape(org)+"/repos", nil)
	if err == nil {
		return repos, nil
	}
	var httpErr *apiclient.HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusNotFound {
		return nil, err
	}
	var viewer provider.User
	if _, viewerErr := c.api.GetJSON(ctx, "/user", nil, &viewer); viewerErr == nil && strings.EqualFold(viewer.Login, org) {
		return listPages[provider.Repository](ctx, c, "/user/repos", url.Values{"affiliation": {"owner"}})
	}
	return listPages[provider.Repository](ctx, c, "/users/"+url.PathEscape(org)+"/repos", nil)
}

// ListTeamRepositories resolves a team by name or slug inside org and returns
// its repositories.
func (c *Client) ListTeamRepositories(ctx context.Context, org, teamName string) ([]provider.Repository, error) {
	teams, err := listPages[provider.Team](ctx, c, "/orgs/"+url.PathEscape(org)+"/teams", nil)
	if err != nil {
		return nil, err
	}
	var team provider.Team
	found := false
	for _, candidate := range teams {
		if strings.EqualFold(candidate.Slug, teamName) || strings.EqualFold(candidate.Name, teamName) {
			team = candidate
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("team %q not found in organization %q", teamName, org)
	}
	slug := team.Slug
	if slug == "" {
		slug = teamName
	}
	path := "/orgs/" + url.PathEscape(org) + "/teams/" + url.PathEscape(slug) + "/repos"
	return listPages[provider.Repository](ctx, c, path, nil)
}

// ListOpenPulls returns the open pull requests of a repository.
func (c *Client) ListOpenPulls(ctx context.Context, repo provider.Repository) ([]provider.Pull, error) {
	path, err := repoPath(repo)
	if err != nil {
		return nil, err
	}
	pulls, err := listPages[provider.Pull](ctx, c, path+"/pulls", url.Values{"state": {"open"}})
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

// LoadPull fetches the detailed pull request, its reviews and commit count.
func (c *Client) LoadPull(ctx context.Context, repo provider.Repository, pull provider.Pull) (provider.PullDetails, error) {
	path, err := repoPath(repo)
	if err != nil {
		return provider.PullDetails{}, err
	}
	pullPath := fmt.Sprintf("%s/pulls/%d", path, pull.Number)
	var detailed provider.Pull
	if _, err := c.api.GetJSON(ctx, pullPath, nil, &detailed); err != nil {
		return provider.PullDetails{}, err
	}
	reviews, err := listPages[provider.Review](ctx, c, pullPath+"/reviews", nil)
	if err != nil {
		return provider.PullDetails{}, err
	}
	normalizeReviews(reviews, detailed.Head.SHA)
	return provider.PullDetails{Pull: detailed, Reviews: reviews, Commits: detailed.Commits}, nil
}

func normalizeReviews(reviews []provider.Review, headSHA string) {
	for index := range reviews {
		state := strings.ToUpper(strings.TrimSpace(reviews[index].State))
		switch state {
		case "CHANGES_REQUESTED":
			reviews[index].State = "REQUEST_CHANGES"
		case "COMMENTED":
			reviews[index].State = "COMMENT"
		case "DISMISSED":
			reviews[index].State = "DISMISSED"
			reviews[index].Dismissed = true
		default:
			reviews[index].State = state
		}
		if state == "APPROVED" && reviews[index].CommitID != "" && headSHA != "" && reviews[index].CommitID != headSHA {
			reviews[index].Stale = true
		}
	}
}

func repoPath(repo provider.Repository) (string, error) {
	owner, name, err := repo.Parts()
	if err != nil {
		return "", err
	}
	return "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name), nil
}

func hasNextLink(headers http.Header) bool {
	links := strings.Join(headers.Values("Link"), ",")
	return strings.Contains(links, `rel="next"`) || strings.Contains(links, "rel=next")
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
		q.Set("per_page", strconv.Itoa(pageSize))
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
		next := hasNextLink(headers)
		if len(items) == 0 && next {
			return nil, fmt.Errorf("empty intermediate page for %s", path)
		}
		if !next {
			return all, nil
		}
	}
}
