package api

import (
	"context"
	"math/rand/v2"
	"time"
)

// WithBackoff retries fn with exponential backoff (100ms doubling to 3200ms),
// full jitter, and a hard deadline on a monotonic clock.
func WithBackoff(ctx context.Context, deadline time.Duration, fn func() error) error {
	start := time.Now()
	base := 100 * time.Millisecond
	maxDelay := 3200 * time.Millisecond

	attempt := 0
	for {
		err := fn()
		if err == nil {
			return nil
		}
		elapsed := time.Since(start)
		if elapsed >= deadline {
			return err
		}
		capDelay := base << attempt
		if capDelay > maxDelay {
			capDelay = maxDelay
		}
		jitter := time.Duration(rand.Int64N(int64(capDelay) + 1))
		remaining := deadline - elapsed
		if jitter > remaining {
			jitter = remaining
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(jitter):
		}
		attempt++
	}
}
