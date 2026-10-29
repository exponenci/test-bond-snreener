package connectors

import (
	"context"
	"errors"
	"sync"
	"time"
)

type RetryPolicy struct {
	Attempts    int
	Timeout     time.Duration
	MinInterval time.Duration
	Backoff     time.Duration
}

type LimitedClient struct {
	Client Client
	Policy RetryPolicy
	mu     sync.Mutex
	next   time.Time
}

func (c *LimitedClient) Accounts(ctx context.Context) ([]string, error) {
	var accounts []string
	err := c.attempt(ctx, func(callCtx context.Context) error {
		var err error
		accounts, err = c.Client.Accounts(callCtx)
		return err
	})
	return accounts, err
}

func (c *LimitedClient) Fetch(ctx context.Context, request Request) (Page, error) {
	var page Page
	err := c.attempt(ctx, func(callCtx context.Context) error {
		var err error
		page, err = c.Client.Fetch(callCtx, request)
		return err
	})
	return page, err
}

func (c *LimitedClient) attempt(ctx context.Context, call func(context.Context) error) error {
	attempts := c.Policy.Attempts
	if attempts < 1 {
		attempts = 1
	}
	for n := 0; n < attempts; n++ {
		if err := c.waitTurn(ctx); err != nil {
			return err
		}
		callCtx := ctx
		cancel := func() {}
		if c.Policy.Timeout > 0 {
			callCtx, cancel = context.WithTimeout(ctx, c.Policy.Timeout)
		}
		err := call(callCtx)
		cancel()
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, ErrCapabilityUnavailable) || (!retryable(err) && !errors.Is(err, context.DeadlineExceeded)) || n == attempts-1 {
			return err
		}
		backoff := c.Policy.Backoff * time.Duration(1<<min(n, 8))
		if backoff > 0 {
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	return errors.New("retry policy exhausted")
}

func retryable(err error) bool {
	var temporary interface{ Temporary() bool }
	return errors.As(err, &temporary) && temporary.Temporary()
}

func (c *LimitedClient) waitTurn(ctx context.Context) error {
	c.mu.Lock()
	wait := time.Until(c.next)
	if wait < 0 {
		wait = 0
	}
	c.next = time.Now().Add(wait + c.Policy.MinInterval)
	c.mu.Unlock()
	if wait == 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
