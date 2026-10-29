package coverage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/sigaziev/bond-screener/internal/connectors/tinvest"
)

// ReadOnlySpec is supplied in memory by a future operator-controlled workflow.
// ExpectedAccountIDs are sensitive and must never be logged or serialized.
type ReadOnlySpec struct {
	ExpectedAccountIDs []string
	SelectedUID        string
	From, To           time.Time
}

func (ReadOnlySpec) String() string     { return "ReadOnlySpec{account_ids:REDACTED}" }
func (s ReadOnlySpec) GoString() string { return s.String() }
func (ReadOnlySpec) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		State string `json:"state"`
	}{"REDACTED"})
}

type readOnlyCollector interface {
	CollectBundle(context.Context, string, time.Time, time.Time) (tinvest.ReadOnlyBundle, error)
	RetryAfter() time.Duration
}

// CaptureReadOnly produces only sanitized contract diagnostics. It is not
// connected to the owner CLI/browser or canonical decision pipeline.
func CaptureReadOnly(ctx context.Context, collector readOnlyCollector, spec ReadOnlySpec) (Summary, error) {
	if collector == nil || len(spec.ExpectedAccountIDs) < 2 || len(spec.ExpectedAccountIDs) > 16 || spec.SelectedUID == "" || spec.From.IsZero() || spec.To.IsZero() || !spec.From.Before(spec.To) {
		return Summary{}, ErrIncomplete
	}
	expected := make(map[string]bool, len(spec.ExpectedAccountIDs))
	for _, id := range spec.ExpectedAccountIDs {
		if id == "" || expected[id] {
			return Summary{}, ErrIncomplete
		}
		expected[id] = true
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	for attempt := 1; attempt <= 2; attempt++ {
		if ctx.Err() != nil {
			return Summary{}, fmt.Errorf("%w: INTERRUPTED", ErrIncomplete)
		}
		bundle, err := collector.CollectBundle(ctx, spec.SelectedUID, spec.From, spec.To)
		if err == nil {
			if len(bundle.Accounts.Accounts) != len(expected) || bundle.Bond.SelectedUID != spec.SelectedUID {
				return Summary{}, ErrIncomplete
			}
			for _, state := range bundle.Accounts.Accounts {
				if !expected[state.Account.ID] {
					return Summary{}, ErrIncomplete
				}
			}
			summary, summaryErr := summarizeReadOnly(bundle.Accounts, bundle.Bond, len(expected))
			if summaryErr != nil {
				return Summary{}, ErrIncomplete
			}
			summary.Attempts = attempt
			return summary, nil
		}
		if errors.Is(err, tinvest.ErrReadOnlyLimited) && attempt == 1 {
			delay := collector.RetryAfter()
			if delay == 0 {
				delay = time.Second
			}
			if delay > 15*time.Second {
				return Summary{}, fmt.Errorf("%w: RATE_LIMITED", ErrIncomplete)
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return Summary{}, fmt.Errorf("%w: INTERRUPTED", ErrIncomplete)
			case <-timer.C:
			}
			continue
		}
		switch {
		case errors.Is(err, tinvest.ErrReadOnlyAuth):
			return Summary{}, fmt.Errorf("%w: AUTH_UNAVAILABLE", ErrIncomplete)
		case errors.Is(err, tinvest.ErrReadOnlyLimited):
			return Summary{}, fmt.Errorf("%w: RATE_LIMITED", ErrIncomplete)
		case errors.Is(err, tinvest.ErrReadOnlyInterrupted):
			return Summary{}, fmt.Errorf("%w: INTERRUPTED", ErrIncomplete)
		case errors.Is(err, tinvest.ErrReadOnlyUnsafe):
			return Summary{}, fmt.Errorf("%w: UNSAFE_OR_INCOMPLETE_RESPONSE", ErrIncomplete)
		default:
			return Summary{}, fmt.Errorf("%w: SOURCE_UNAVAILABLE", ErrIncomplete)
		}
	}
	return Summary{}, ErrIncomplete
}
