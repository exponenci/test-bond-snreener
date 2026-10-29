package connectors

import (
	"context"
	"encoding/json"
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

func TestSyntheticUniverseAndSourceCoverageAreExplicit(t *testing.T) {
	client := NewSyntheticClient()
	universePage, err := client.Fetch(context.Background(), Request{Resource: BondUniverse})
	if err != nil {
		t.Fatal(err)
	}
	universe, err := Decode(universePage.Raw)
	if err != nil || len(universe) != 6 {
		t.Fatalf("universe=%d err=%v", len(universe), err)
	}
	for _, fact := range universe {
		var payload struct {
			InstrumentRef         string   `json:"instrument_ref"`
			AccessibleAccountRefs []string `json:"accessible_account_refs"`
			Synthetic             bool     `json:"synthetic"`
		}
		if err := json.Unmarshal(fact.Payload, &payload); err != nil || payload.InstrumentRef != fact.Key || len(payload.AccessibleAccountRefs) == 0 || !payload.Synthetic {
			t.Fatalf("invalid universe fact %s: %+v %v", fact.Key, payload, err)
		}
	}
	coveragePage, err := client.Fetch(context.Background(), Request{Resource: SourceCoverage})
	if err != nil {
		t.Fatal(err)
	}
	coverage, err := Decode(coveragePage.Raw)
	if err != nil || len(coverage) != 1 {
		t.Fatalf("source coverage=%d err=%v", len(coverage), err)
	}
	var marker struct {
		CoverageState string `json:"coverage_state"`
		Count         int    `json:"accessible_count"`
		TotalKnown    bool   `json:"total_count_known"`
	}
	if err := json.Unmarshal(coverage[0].Payload, &marker); err != nil || marker.CoverageState != "SYNTHETIC_PARTIAL" || marker.Count != 6 || marker.TotalKnown {
		t.Fatalf("coverage marker %+v: %v", marker, err)
	}
}

func TestSyntheticBooksDeclareUnitAndLotSize(t *testing.T) {
	page, err := NewSyntheticClient().Fetch(context.Background(), Request{Resource: OrderBooks})
	if err != nil {
		t.Fatal(err)
	}
	facts, err := Decode(page.Raw)
	if err != nil || len(facts) != 6 {
		t.Fatalf("books=%d err=%v", len(facts), err)
	}
	for _, fact := range facts {
		var book struct {
			InstrumentRef string `json:"instrument_ref"`
			PriceUnit     string `json:"price_unit"`
			LotSize       int    `json:"lot_size"`
			AskPrice      string `json:"ask_price_kopecks"`
			Synthetic     bool   `json:"synthetic"`
		}
		if err := json.Unmarshal(fact.Payload, &book); err != nil || book.InstrumentRef != fact.Key || book.PriceUnit != "KOPECKS_PER_BOND" || book.LotSize < 1 || !book.Synthetic {
			t.Fatalf("invalid book %s: %+v %v", fact.Key, book, err)
		}
		if fact.Key == "bond-ofz-1" && book.LotSize != 2 {
			t.Fatal("OFZ lot-size exercise fixture is missing")
		}
		if fact.Key == "bond-stale-1" && (book.AskPrice != "" || !fact.ObservedAt.Before(time.Date(2026, 10, 28, 0, 0, 0, 0, time.UTC))) {
			t.Fatal("stale/no-ask exercise fixture is missing")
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
