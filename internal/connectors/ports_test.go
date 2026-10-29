package connectors

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSyntheticFixtureCoversTwoAccountsAndAllResources(t *testing.T) {
	client := NewSyntheticClient()
	accounts, err := client.Accounts(context.Background())
	if err != nil || len(accounts) != 2 {
		t.Fatalf("accounts=%v err=%v", accounts, err)
	}
	resources := append([]Resource{Accounts}, MarketResources...)
	for _, account := range accounts {
		for _, resource := range AccountResources {
			resources = append(resources, resource)
			page, err := client.Fetch(context.Background(), Request{Resource: resource, AccountRef: account})
			if err != nil {
				t.Fatalf("%s account resource missing: %v", resource, err)
			}
			if _, err := Decode(page.Raw); err != nil {
				t.Fatalf("%s account fixture invalid: %v", resource, err)
			}
			if page.NextCursor != "" {
				second, err := client.Fetch(context.Background(), Request{Resource: resource, AccountRef: account, Cursor: page.NextCursor})
				if err != nil || second.NextCursor != "" {
					t.Fatalf("%s pagination failed: %v", resource, err)
				}
			}
		}
	}
	for _, resource := range append([]Resource{Accounts}, MarketResources...) {
		page, err := client.Fetch(context.Background(), Request{Resource: resource})
		if err != nil {
			t.Fatalf("%s market resource missing: %v", resource, err)
		}
		if _, err := Decode(page.Raw); err != nil {
			t.Fatalf("%s market fixture invalid: %v", resource, err)
		}
	}
}

type temporaryError struct{}

func (temporaryError) Error() string   { return "temporary" }
func (temporaryError) Temporary() bool { return true }

type flakyClient struct{ calls int }

func (f *flakyClient) Accounts(context.Context) ([]string, error) { return nil, nil }
func (f *flakyClient) Fetch(context.Context, Request) (Page, error) {
	f.calls++
	if f.calls < 3 {
		return Page{}, temporaryError{}
	}
	return Page{Raw: []byte(`{"fixture":"synthetic-v1","facts":[]}`)}, nil
}

func TestLimitedClientRetriesOnlyTemporaryFailures(t *testing.T) {
	flaky := &flakyClient{}
	client := &LimitedClient{Client: flaky, Policy: RetryPolicy{Attempts: 3}}
	if _, err := client.Fetch(context.Background(), Request{Resource: Cash}); err != nil || flaky.calls != 3 {
		t.Fatalf("temporary retry count=%d err=%v", flaky.calls, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := client.Fetch(ctx, Request{Resource: Cash}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled request: %v", err)
	}
	if flaky.calls != 3 {
		t.Fatal("cancelled request reached provider")
	}
	if _, err := NewSyntheticClient().Fetch(context.Background(), Request{Resource: "unknown"}); !errors.Is(err, ErrCapabilityUnavailable) {
		t.Fatalf("missing capability: %v", err)
	}
	if err := (&LimitedClient{Client: flaky, Policy: RetryPolicy{MinInterval: time.Hour}}).waitTurn(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled rate wait: %v", err)
	}
}
