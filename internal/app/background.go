package app

import (
	"context"
	"time"
)

// backgroundTimeout bounds work handed off by background: it outlives the request that
// started it, not the process's patience.
const backgroundTimeout = 30 * time.Second

// background runs fn after the caller has been answered (C25): the anonymous account-mail
// requests do their matched-case writes here, so a request costs the same lookup whether or
// not anyone matched. fn gets a context detached from the caller's cancellation (the request
// ends first) but bounded by backgroundTimeout; its values (log attributes) are kept. An
// error is logged with the task's name; fn must not put a token, link or body in it.
// WaitBackground waits for every task started here.
func (s *Service) background(ctx context.Context, task string, fn func(ctx context.Context) error) {
	bctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), backgroundTimeout)
	s.bg.Go(func() {
		defer cancel()
		if err := fn(bctx); err != nil {
			s.d.Log.ErrorContext(bctx, "background task failed", "task", task, "err", err)
		}
	})
}

// WaitBackground waits until the work handed off after answering a request (account mails)
// is done, or ctx ends (its error is returned then). cmd/cactustrade calls it at shutdown
// after the web server has stopped taking requests, before the store is closed.
func (s *Service) WaitBackground(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		s.bg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
