package app

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
)

// Copy jobs (R80, owner 2026-12-02: "It failed copying the watch list and themes, change it so
// it runs as a background process in case the user browses away from the watch list page").
// Every share of a copy is checked with eToro (and on Trading 212 with its match), so a long
// list outlives a request: the copy runs in the background and is followed by polling.

// CopyTimeout ends a copy that has not finished (the shares and themes merged so far stay).
const CopyTimeout = 15 * time.Minute

// maxCopyJobs is how many copies per account are remembered (in memory; a restart forgets
// them, the event stays in the feed).
const maxCopyJobs = 5

// The states of a copy job.
const (
	CopyRunning = "running"
	CopyDone    = "done"
	CopyFailed  = "failed"
)

// CopyJob is one copy of another account's watchlist and themes into an account. Checked
// counts the shares looked at so far of Shares; Result is filled when it has ended, Error
// says why a failed one failed.
type CopyJob struct {
	ID         string
	FromID     string
	FromName   string
	IntoName   string
	By         string
	State      string
	Shares     int
	Checked    int
	StartedAt  time.Time
	FinishedAt time.Time
	Result     ImportResult
	Error      string
}

type copyJobs struct {
	mu        sync.Mutex
	byAccount map[string][]CopyJob
	running   map[string]bool          // accounts with a copy running (one at a time)
	done      map[string]chan struct{} // closed when the job ends (tests wait on it)
}

func newCopyJobs() *copyJobs {
	return &copyJobs{byAccount: map[string][]CopyJob{}, running: map[string]bool{}, done: map[string]chan struct{}{}}
}

func (c *copyJobs) put(accountID string, j CopyJob) {
	c.mu.Lock()
	defer c.mu.Unlock()
	js := c.byAccount[accountID]
	if i := slices.IndexFunc(js, func(x CopyJob) bool { return x.ID == j.ID }); i >= 0 {
		js[i] = j
		return
	}
	c.byAccount[accountID] = append([]CopyJob{j}, js[:min(len(js), maxCopyJobs-1)]...)
}

func (c *copyJobs) progress(accountID, id string, checked int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, j := range c.byAccount[accountID] {
		if j.ID == id && j.State == CopyRunning {
			c.byAccount[accountID][i].Checked = checked
		}
	}
}

func (c *copyJobs) list(accountID string) []CopyJob {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.byAccount[accountID])
}

// claim marks a copy into the account as running; a second at the same time is refused.
func (c *copyJobs) claim(accountID string) (func(), error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running[accountID] {
		return nil, fmt.Errorf("a copy into this account is still running: wait for it to finish: %w", domain.ErrConflict)
	}
	c.running[accountID] = true
	return func() {
		c.mu.Lock()
		delete(c.running, accountID)
		c.mu.Unlock()
	}, nil
}

// progressKey carries a share-progress callback through the import (copy jobs).
type progressKey struct{}

func withProgress(ctx context.Context, f func(checked int)) context.Context {
	return context.WithValue(ctx, progressKey{}, f)
}

func reportProgress(ctx context.Context, checked int) {
	if f, ok := ctx.Value(progressKey{}).(func(int)); ok {
		f(checked)
	}
}

// CopyJobs lists the current account's latest copies, newest first (trade access).
func (s *Service) CopyJobs(ctx context.Context, p Principal) ([]CopyJob, error) {
	v, err := s.agentAccount(ctx, p, "", domain.AccessTrade)
	if err != nil {
		return nil, err
	}
	return s.copies.list(v.ID), nil
}

// waitCopy waits until the job has ended (tests).
func (s *Service) waitCopy(id string) {
	s.copies.mu.Lock()
	done := s.copies.done[id]
	s.copies.mu.Unlock()
	if done != nil {
		<-done
	}
}

// WaitCopyForTest waits until the copy job id has ended (adapter tests only).
func (s *Service) WaitCopyForTest(id string) { s.waitCopy(id) }
