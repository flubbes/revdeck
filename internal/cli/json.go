package cli

import (
	"encoding/json"
	"io"
	"time"

	"github.com/flubbes/revdeck/internal/board"
)

type jsonItem struct {
	StaleApproval    bool      `json:"stale_approval"`
	ChangesRequested bool      `json:"changes_requested"`
	Repository       string    `json:"repository"`
	Number           int       `json:"number"`
	Title            string    `json:"title"`
	URL              string    `json:"url"`
	Author           string    `json:"author"`
	State            string    `json:"state"`
	Assigned         bool      `json:"assigned"`
	Reviewed         bool      `json:"reviewed"`
	Approved         bool      `json:"approved"`
	Draft            bool      `json:"draft"`
	Mergeable        *bool     `json:"mergeable,omitempty"`
	Additions        int       `json:"additions"`
	Deletions        int       `json:"deletions"`
	LinesChanged     int       `json:"lines_changed"`
	ChangedFiles     int       `json:"changed_files"`
	Commits          int       `json:"commits"`
	Assignees        []string  `json:"assignees"`
	Reviewers        []string  `json:"reviewers"`
	Approvers        []string  `json:"approvers"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

type jsonError struct {
	Repository string `json:"repository"`
	Error      string `json:"error"`
}

type jsonOutput struct {
	Scope     string      `json:"scope"`
	FetchedAt time.Time   `json:"fetched_at"`
	Items     []jsonItem  `json:"items"`
	Errors    []jsonError `json:"errors"`
}

func writeJSON(out io.Writer, scope string, result board.Result) error {
	payload := jsonOutput{
		Scope:     scope,
		FetchedAt: result.FetchedAt,
		Items:     make([]jsonItem, 0, len(result.Items)),
		Errors:    make([]jsonError, 0, len(result.Errors)),
	}
	for _, item := range result.Items {
		payload.Items = append(payload.Items, jsonItem{
			Repository:       item.Repository,
			Number:           item.Number,
			Title:            item.Title,
			URL:              item.URL,
			Author:           item.Author,
			State:            item.State().String(),
			Assigned:         item.Assigned(),
			Reviewed:         item.Reviewed(),
			Approved:         item.Approved,
			StaleApproval:    item.StaleApproval,
			ChangesRequested: item.ChangesRequested,
			Draft:            item.Draft,
			Mergeable:        item.Mergeable,
			Additions:        item.Additions,
			Deletions:        item.Deletions,
			LinesChanged:     item.LinesChanged(),
			ChangedFiles:     item.ChangedFiles,
			Commits:          item.Commits,
			Assignees:        nonNil(item.Assignees),
			Reviewers:        nonNil(item.Reviewers),
			Approvers:        nonNil(item.Approvers),
			CreatedAt:        item.CreatedAt,
			UpdatedAt:        item.UpdatedAt,
		})
	}
	for _, repoErr := range result.Errors {
		payload.Errors = append(payload.Errors, jsonError{Repository: repoErr.Repository, Error: repoErr.Err.Error()})
	}
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(payload)
}

func nonNil(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
