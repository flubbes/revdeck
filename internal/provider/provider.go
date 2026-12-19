// Package provider defines the shared pull request model and client contract.
package provider

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Repository is a repository reference.
type Repository struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	FullName string `json:"full_name"`
	Owner    struct {
		Login string `json:"login"`
	} `json:"owner"`
	Archived bool `json:"archived"`
	Empty    bool `json:"empty"`
	Mirror   bool `json:"mirror"`
	// HasPullRequests is nil when the forge does not report it.
	HasPullRequests *bool `json:"has_pull_requests"`
}

// HasBoard reports whether the repository can have open pull requests worth
// showing. Forgejo answers pull request calls on empty repositories, mirrors
// and repositories with pull requests disabled with 404.
func (r Repository) HasBoard() bool {
	return !r.Archived && !r.Empty && !r.Mirror && (r.HasPullRequests == nil || *r.HasPullRequests)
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

// Parts returns the owner and repository name.
func (r Repository) Parts() (string, string, error) {
	full := r.Full()
	parts := strings.SplitN(full, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", fmt.Errorf("invalid repository %q", full)
	}
	return parts[0], parts[1], nil
}

// User is the login-bearing subset of a user.
type User struct {
	Login string `json:"login"`
}

// Team is the subset of a team needed to resolve team repositories.
type Team struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// Pull is the subset of an open pull request shown by the board.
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
	Commits                 int       `json:"commits"`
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
	CommitID    string     `json:"commit_id"`
	SubmittedAt *time.Time `json:"submitted_at"`
	UpdatedAt   *time.Time `json:"updated_at"`
}

// PullDetails is the hydrated data needed to build one board row.
type PullDetails struct {
	Pull    Pull
	Reviews []Review
	Commits int
}

// Client is the read-only pull request source implemented by each forge.
type Client interface {
	ListOrgRepositories(ctx context.Context, org string) ([]Repository, error)
	ListTeamRepositories(ctx context.Context, org, team string) ([]Repository, error)
	ListOpenPulls(ctx context.Context, repo Repository) ([]Pull, error)
	LoadPull(ctx context.Context, repo Repository, pull Pull) (PullDetails, error)
}
