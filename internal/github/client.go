// Package github is a small read-only client for the subset of the GitHub
// REST API needed by revdeck.
package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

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
	baseURL string
	token   string
	http    *http.Client
}

// New creates a client from the GitHub web URL, for example
// https://github.com or a GitHub Enterprise Server URL.
func New(instanceURL, token string, httpClient *http.Client) (*Client, error) {
	instanceURL = strings.TrimSpace(instanceURL)
	if instanceURL == "" {
		return nil, errors.New("github url is required")
	}
	parsed, err := url.Parse(instanceURL)
	if err != nil {
		return nil, errors.New("invalid github url")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, errors.New("github url must use http or https")
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.ForceQuery {
		return nil, errors.New("github url must not contain credentials, query or fragment")
	}
	if parsed.Scheme == "http" && !isLoopbackHost(parsed.Hostname()) {
		return nil, errors.New("github url must use https outside loopback")
	}
	if parsed.Hostname() == "" {
		return nil, errors.New("github url has no host")
	}
	base := strings.TrimRight(instanceURL, "/")
	if strings.EqualFold(parsed.Hostname(), "github.com") && parsed.Port() == "" {
		base = "https://api.github.com"
	} else if !strings.HasSuffix(strings.ToLower(base), "/api/v3") {
		base += "/api/v3"
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 20 * time.Second}
	}
	transport := *httpClient
	transport.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{baseURL: base, token: token, http: &transport}, nil
}

func isLoopbackHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	return host == "localhost" || strings.HasSuffix(host, ".localhost") || net.ParseIP(host).IsLoopback()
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
	if _, viewerErr := c.getJSON(ctx, "/user", nil, &viewer); viewerErr == nil && strings.EqualFold(viewer.Login, org) {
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
	if _, err := c.getJSON(ctx, pullPath, nil, &detailed); err != nil {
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
		headers, err := c.getJSON(ctx, path, q, &items)
		if err != nil {
			return nil, err
		}
		all = append(all, items...)
		next := hasNextLink(headers)
		if len(items) == 0 && (page > 1 || next) {
			return nil, fmt.Errorf("empty intermediate page for %s", path)
		}
		if !next {
			return all, nil
		}
	}
}

func (c *Client) getJSON(ctx context.Context, path string, query url.Values, out any) (http.Header, error) {
	endpoint := c.baseURL + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("User-Agent", "revdeck")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, apiclient.MaxErrorBody))
		return nil, apiclient.NewError(http.MethodGet, path, resp.StatusCode, resp.Header.Get("Content-Type"), body, c.token)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	return resp.Header, nil
}
