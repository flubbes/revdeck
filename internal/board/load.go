package board

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/flubbes/revdeck/internal/forgejo"
)

// RepoError is a per-repository fetch failure. Other repositories still load.
type RepoError struct {
	Repository string
	Err        error
}

func (e RepoError) Error() string {
	return e.Repository + ": " + e.Err.Error()
}

// Result is one snapshot of the board.
type Result struct {
	Scope          string
	DiscoveryError error
	Items          []Item
	Errors         []RepoError
	FetchedAt      time.Time
}

// Loader fetches open pull requests for a fixed repository set.
type Loader struct {
	Client      *forgejo.Client
	Repos       []forgejo.Repository
	Concurrency int
	Now         func() time.Time
}

// Load fetches all repositories concurrently. A repository only contributes
// items when all its requests succeed, so a transient error never makes a pull
// request look less reviewed than it is.
func (l Loader) Load(ctx context.Context) Result {
	result := Result{FetchedAt: time.Now()}
	if l.Now != nil {
		result.FetchedAt = l.Now()
	}
	if len(l.Repos) == 0 {
		return result
	}
	concurrency := l.Concurrency
	if concurrency < 1 {
		concurrency = 6
	}
	if concurrency > len(l.Repos) {
		concurrency = len(l.Repos)
	}

	type repoResult struct {
		items []Item
		err   error
	}
	results := make([]repoResult, len(l.Repos))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range concurrency {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for index := range jobs {
				items, err := l.loadRepo(ctx, l.Repos[index])
				results[index] = repoResult{items: items, err: err}
			}
		}()
	}
dispatch:
	for index := range l.Repos {
		select {
		case jobs <- index:
		case <-ctx.Done():
			break dispatch
		}
	}
	close(jobs)
	wg.Wait()

	if ctx.Err() != nil {
		return result
	}
	for index, repo := range l.Repos {
		outcome := results[index]
		if outcome.err != nil {
			result.Errors = append(result.Errors, RepoError{Repository: repo.Full(), Err: outcome.err})
			continue
		}
		result.Items = append(result.Items, outcome.items...)
	}
	sort.SliceStable(result.Errors, func(i, j int) bool {
		return result.Errors[i].Repository < result.Errors[j].Repository
	})
	Sort(result.Items)
	return result
}

// pullConcurrency bounds parallel review and commit requests for one
// repository's open pull requests.
const pullConcurrency = 4

func (l Loader) loadRepo(ctx context.Context, repo forgejo.Repository) ([]Item, error) {
	pulls, err := l.Client.ListOpenPulls(ctx, repo)
	if err != nil {
		return nil, err
	}
	if len(pulls) == 0 {
		return nil, nil
	}
	items := make([]Item, len(pulls))
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	workers := min(pullConcurrency, len(pulls))
	jobs := make(chan int)
	var wg sync.WaitGroup
	var firstErr error
	var errOnce sync.Once
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for index := range jobs {
				pull := pulls[index]
				reviews, err := l.Client.ListReviews(runCtx, repo, pull.Number)
				if err != nil {
					errOnce.Do(func() {
						firstErr = err
						cancel()
					})
					return
				}
				commits, err := l.Client.CommitCount(runCtx, repo, pull)
				if err != nil {
					errOnce.Do(func() {
						firstErr = err
						cancel()
					})
					return
				}
				items[index] = NewItem(repo, pull, reviews, commits)
			}
		}()
	}
dispatch:
	for index := range pulls {
		select {
		case jobs <- index:
		case <-runCtx.Done():
			break dispatch
		}
	}
	close(jobs)
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return items, nil
}
