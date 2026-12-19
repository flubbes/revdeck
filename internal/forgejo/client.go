// Package forgejo is a small read-only client for the subset of the Forgejo
// API needed by revdeck.
package forgejo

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
	"sync"
	"time"
	"unicode"
)

const (
	pageSize = 50
	maxPages = 200
)

// Repository is a Forgejo repository reference.
type Repository struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	FullName string `json:"full_name"`
	Owner    struct {
		Login string `json:"login"`
	} `json:"owner"`
	Archived bool `json:"archived"`
}

// Full returns owner/name.
func (r Repository) Full() string {
	if r.FullName != "" {
		return r.FullName
	}
	if r.Owner.Login != "" {
		return r.Owner.Login + "/" + r.Name
	}
	return r.Name
}

// User is the login-bearing subset of a Forgejo user.
type User struct {
	Login string `json:"login"`
}

// Team is the subset of a Forgejo team needed to resolve team repositories.
type Team struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Pull is the subset of an open pull request shown by the board. Forgejo
// already includes additions, deletions and changed_files in list responses.
type Pull struct {
	Number                  int       `json:"number"`
	Title                   string    `json:"title"`
	State                   string    `json:"state"`
	Draft                   bool      `json:"draft"`
	HTMLURL                 string    `json:"html_url"`
	User                    User      `json:"user"`
	Assignee                *User     `json:"assignee"`
	Assignees               []User    `json:"assignees"`
	RequestedReviewers      []User    `json:"requested_reviewers"`
	RequestedReviewersTeams []Team    `json:"requested_reviewers_teams"`
	Additions               int       `json:"additions"`
	Deletions               int       `json:"deletions"`
	ChangedFiles            int       `json:"changed_files"`
	Mergeable               *bool     `json:"mergeable"`
	CreatedAt               time.Time `json:"created_at"`
	UpdatedAt               time.Time `json:"updated_at"`
	MergeBase               string    `json:"merge_base"`
	Head                    struct {
		SHA string `json:"sha"`
	} `json:"head"`
	Base struct {
		SHA string `json:"sha"`
	} `json:"base"`
}

// Review is a submitted pull request review.
type Review struct {
	ID          int64      `json:"id"`
	User        User       `json:"user"`
	State       string     `json:"state"`
	Official    bool       `json:"official"`
	Dismissed   bool       `json:"dismissed"`
	Stale       bool       `json:"stale"`
	SubmittedAt *time.Time `json:"submitted_at"`
	UpdatedAt   *time.Time `json:"updated_at"`
}

type compareResponse struct {
	TotalCommits int `json:"total_commits"`
}

// HTTPError is a non-successful Forgejo API response.
type HTTPError struct {
	Method     string
	Path       string
	StatusCode int
	Status     string
	Message    string
}

func (e *HTTPError) Error() string {
	msg := fmt.Sprintf("%s %s: %s", e.Method, e.Path, e.Status)
	if e.Message != "" {
		msg += ": " + e.Message
	}
	if e.StatusCode == http.StatusUnauthorized || e.StatusCode == http.StatusForbidden {
		msg += " (check token, scopes and instance url)"
	}
	return msg
}

// Client talks to a single Forgejo instance. It only issues GET requests.
type Client struct {
	baseURL   string
	token     string
	http      *http.Client
	compareMu sync.Mutex
	counts    map[string]int
}

// New creates a client. baseURL may be the instance root or already end in
// /api/v1.
func New(baseURL, token string, httpClient *http.Client) (*Client, error) {
	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		return nil, errors.New("forgejo url is required")
	}
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return nil, errors.New("invalid forgejo url")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, errors.New("forgejo url must use http or https")
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.ForceQuery {
		return nil, errors.New("forgejo url must not contain credentials, query or fragment")
	}
	if parsed.Scheme == "http" && !net.ParseIP(parsed.Hostname()).IsLoopback() {
		return nil, errors.New("forgejo url must use https outside loopback")
	}
	if parsed.Hostname() == "" {
		return nil, errors.New("forgejo url has no host")
	}
	base := strings.TrimRight(baseURL, "/")
	if !strings.HasSuffix(base, "/api/v1") {
		base += "/api/v1"
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 20 * time.Second}
	}
	transport := *httpClient
	transport.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{baseURL: base, token: token, http: &transport, counts: make(map[string]int)}, nil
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
	owner, name, err := splitRepo(repo)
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

// ListReviews returns the reviews of a pull request.
func (c *Client) ListReviews(ctx context.Context, repo Repository, number int) ([]Review, error) {
	owner, name, err := splitRepo(repo)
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
	owner, name, err := splitRepo(repo)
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
		_, err := c.getJSON(ctx, path, nil, &compare)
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

func cleanMessage(message string) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, message)
	return strings.Join(strings.Fields(cleaned), " ")
}

// errorMessage extracts a short human-readable message from an API error.
// HTML error pages (for example a proxy or login 403) are not echoed; the
// HTTP status line is enough and a full page would bury the CLI error.
func errorMessage(body []byte, contentType string) string {
	var payload struct {
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(body, &payload) == nil {
		message := cleanMessage(payload.Message)
		if message == "" {
			message = cleanMessage(payload.Error)
		}
		if message != "" {
			return message
		}
	}
	text := strings.TrimSpace(string(body))
	if text == "" {
		return ""
	}
	lower := strings.ToLower(text)
	if strings.Contains(contentType, "text/html") || strings.HasPrefix(lower, "<!doctype html") || strings.HasPrefix(lower, "<html") {
		return ""
	}
	return cleanMessage(text)
}

func truncateMessage(message string) string {
	const maxRunes = 200
	runes := []rune(message)
	if len(runes) <= maxRunes {
		return message
	}
	return string(runes[:maxRunes]) + "…"
}

func splitRepo(repo Repository) (string, string, error) {
	full := repo.Full()
	parts := strings.SplitN(full, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", fmt.Errorf("invalid repository %q", full)
	}
	return parts[0], parts[1], nil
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
		headers, err := c.getJSON(ctx, path, q, &items)
		if err != nil {
			return nil, err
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
		req.Header.Set("Authorization", "token "+c.token)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "revdeck")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		message := errorMessage(body, resp.Header.Get("Content-Type"))
		if c.token != "" {
			message = strings.ReplaceAll(message, c.token, "[redacted]")
		}
		message = truncateMessage(message)
		status := fmt.Sprintf("%d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
		return nil, &HTTPError{Method: http.MethodGet, Path: path, StatusCode: resp.StatusCode, Status: status, Message: message}
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	return resp.Header, nil
}
