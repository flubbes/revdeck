// Package board classifies, sorts and formats open pull requests.
package board

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/flubbes/revdeck/internal/provider"
)

// State values are ordered by review priority, highest priority first.
type State int

const (
	// New means open, unassigned, not approved and without any review yet.
	New State = iota
	// Reviewed means unassigned and not approved, but someone reviewed it.
	Reviewed
	// InReviewNew means assigned, not approved and without a review yet.
	InReviewNew
	// InReviewReviewed means assigned, not approved and already reviewed.
	InReviewReviewed
	// Approved means approved and not assigned.
	Approved
	// ApprovedInReview means approved while someone is still assigned.
	ApprovedInReview
)

func (s State) String() string {
	switch s {
	case New:
		return "new"
	case Reviewed:
		return "reviewed"
	case InReviewNew:
		return "in_review_new"
	case InReviewReviewed:
		return "in_review_reviewed"
	case Approved:
		return "approved"
	case ApprovedInReview:
		return "approved_in_review"
	default:
		return "unknown"
	}
}

// Item is one open pull request on the board.
type Item struct {
	Repository   string
	Owner        string
	RepoName     string
	Number       int
	Title        string
	URL          string
	Author       string
	Draft        bool
	Mergeable    *bool
	Additions    int
	Deletions    int
	ChangedFiles int
	Commits      int

	Assignees []string
	Reviewers []string
	Approvers []string

	Approved         bool
	StaleApproval    bool
	ChangesRequested bool

	CreatedAt time.Time
	UpdatedAt time.Time
}

// Key identifies a pull request across refreshes.
func (i Item) Key() string {
	return fmt.Sprintf("%s#%d", i.Repository, i.Number)
}

// LinesChanged is the total number of added and removed lines.
func (i Item) LinesChanged() int {
	return i.Additions + i.Deletions
}

// NewItem builds a board item from a pull request and its reviews.
func NewItem(repo provider.Repository, pull provider.Pull, reviews []provider.Review, commits int) Item {
	owner, name := splitRepoName(repo.Full())
	assignees := collectAssignees(pull)
	reviewers, approvers, stale, changes := classifyReviews(reviews, pull.User.Login)

	return Item{
		Repository:       repo.Full(),
		Owner:            owner,
		RepoName:         name,
		Number:           pull.Number,
		Title:            pull.Title,
		URL:              pull.HTMLURL,
		Author:           pull.User.Login,
		Draft:            pull.Draft,
		Mergeable:        pull.Mergeable,
		Additions:        pull.Additions,
		Deletions:        pull.Deletions,
		ChangedFiles:     pull.ChangedFiles,
		Commits:          commits,
		Assignees:        assignees,
		Reviewers:        reviewers,
		Approvers:        approvers,
		Approved:         len(approvers) > 0 && !changes,
		StaleApproval:    stale,
		ChangesRequested: changes,
		CreatedAt:        pull.CreatedAt,
		UpdatedAt:        pull.UpdatedAt,
	}
}

func (item Item) Assigned() bool { return len(item.Assignees) > 0 }
func (item Item) Reviewed() bool { return len(item.Reviewers) > 0 }
func (item Item) State() State {
	switch {
	case item.Approved && item.Assigned():
		return ApprovedInReview
	case item.Approved:
		return Approved
	case item.Assigned() && item.Reviewed():
		return InReviewReviewed
	case item.Assigned():
		return InReviewNew
	case item.Reviewed():
		return Reviewed
	default:
		return New
	}
}

func splitRepoName(full string) (string, string) {
	parts := strings.SplitN(full, "/", 2)
	if len(parts) != 2 {
		return "", full
	}
	return parts[0], parts[1]
}

// collectAssignees returns only explicit assignees. Requested reviewers and
// reviewer teams mean that a review was requested, not that someone is
// assigned to the pull request, so they do not mark it as in review.
func collectAssignees(pull provider.Pull) []string {
	seen := map[string]bool{}
	var out []string
	add := func(login string) {
		login = strings.TrimSpace(login)
		if login == "" || seen[login] {
			return
		}
		seen[login] = true
		out = append(out, login)
	}
	for _, user := range pull.Assignees {
		add(user.Login)
	}
	if pull.Assignee != nil {
		add(pull.Assignee.Login)
	}
	sort.Strings(out)
	return out
}

type reviewRecord struct {
	state     string
	dismissed bool
	stale     bool
	at        time.Time
	hasTime   bool
}

// The latest decisive review per reviewer wins; comments mark a pull
// request as reviewed but do not replace an approval or change request. The
// author commenting on their own pull request is not a review.
func classifyReviews(reviews []provider.Review, author string) (reviewers, approvers []string, stale, changesRequested bool) {
	reviewerSet := map[string]bool{}
	latest := map[string]reviewRecord{}

	for _, review := range reviews {
		state := strings.ToUpper(strings.TrimSpace(review.State))
		if state == "" || state == "REQUEST_REVIEW" || state == "PENDING" {
			continue
		}
		login := strings.TrimSpace(review.User.Login)
		if login != "" && strings.EqualFold(login, strings.TrimSpace(author)) {
			continue
		}
		if login == "" {
			login = fmt.Sprintf("review-%d", review.ID)
		}

		reviewerSet[login] = true

		at, hasTime := reviewTime(review)
		record := reviewRecord{state: state, dismissed: review.Dismissed, stale: review.Stale, at: at, hasTime: hasTime}
		previous, ok := latest[login]
		if ok && !isNewerReview(record, previous) {
			continue
		}
		switch state {
		case "APPROVED", "REQUEST_CHANGES", "DISMISSED":
			latest[login] = record
		}
	}

	for login, record := range latest {
		if record.dismissed {
			continue
		}
		switch record.state {
		case "APPROVED":
			if record.stale {
				stale = true
			} else {
				approvers = append(approvers, login)
			}
		case "REQUEST_CHANGES":
			changesRequested = true
		}
	}
	for login := range reviewerSet {
		reviewers = append(reviewers, login)
	}
	sort.Strings(reviewers)
	sort.Strings(approvers)
	return reviewers, approvers, stale, changesRequested
}

func reviewTime(review provider.Review) (time.Time, bool) {
	if review.SubmittedAt != nil && !review.SubmittedAt.IsZero() {
		return *review.SubmittedAt, true
	}
	if review.UpdatedAt != nil && !review.UpdatedAt.IsZero() {
		return *review.UpdatedAt, true
	}
	return time.Time{}, false
}

func isNewerReview(next, previous reviewRecord) bool {
	if next.hasTime && previous.hasTime {
		if next.at.Equal(previous.at) {
			return true
		}
		return next.at.After(previous.at)
	}
	// API lists are ordered oldest first; fall back to that order when a
	// timestamp is missing.
	return true
}

// Sort orders items by review priority, then newest update, repository and
// number.
func Sort(items []Item) {
	sort.SliceStable(items, func(i, j int) bool {
		left, right := items[i], items[j]
		if left.Draft != right.Draft {
			return !left.Draft
		}
		lRank, rRank := left.State(), right.State()
		if lRank != rRank {
			return lRank < rRank
		}
		if !left.UpdatedAt.Equal(right.UpdatedAt) {
			return left.UpdatedAt.After(right.UpdatedAt)
		}
		if left.Repository != right.Repository {
			return left.Repository < right.Repository
		}
		return left.Number < right.Number
	})
}
