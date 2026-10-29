package workflow

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/app"
)

func TestLinkedHypotheticalDecisionIsIsolatedAndReproducible(t *testing.T) {
	cfg := testConfig(t)
	m, err := New(cfg, nil).Run(context.Background(), time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	before, err := LoadRun(cfg.StatePath, m.RunID)
	if err != nil {
		t.Fatal(err)
	}
	d, err := BuildSyntheticDecision(context.Background(), cfg.StatePath, m.RunID, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Cases) != 4 || !d.Synthetic || d.RecommendationAllowed || d.OrdersAllowed || d.ParentResultSHA256 != m.ResultSHA256 {
		t.Fatalf("unsafe decision bridge: %+v", d)
	}
	for _, c := range d.Cases {
		t.Logf("%s: %s optimizer=%s improvement=%d reasons=%v trades=%v", c.Name, c.Classification, c.Comparison.State, c.Comparison.ImprovementKopecks, c.Comparison.ReasonCodes, c.Comparison.Proposed.Trades)
		if c.Memo.Action != "WATCH" && c.Memo.Action != "ABSTAIN" {
			t.Fatal("hypothetical memo became a trade action")
		}
	}
	again, err := BuildSyntheticDecision(context.Background(), cfg.StatePath, m.RunID, cfg)
	if err != nil || !reflect.DeepEqual(d, again) {
		t.Fatalf("idempotent create failed: %v", err)
	}
	loaded, err := PinnedSyntheticDecision(context.Background(), cfg.StatePath, m.RunID)
	if err != nil || !reflect.DeepEqual(d, loaded) {
		t.Fatalf("pinned read failed: %v", err)
	}
	after, err := LoadRun(cfg.StatePath, m.RunID)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("owner package changed: %v", err)
	}
	var proposal app.ProposalPreview
	if _, err := PinnedStage(cfg.StatePath, m.RunID, "PROPOSALS", &proposal); err != nil || proposal.State != "ABSTAIN" || proposal.RecommendationsAllowed || proposal.OrdersAllowed {
		t.Fatalf("owner proposal changed: %+v %v", proposal, err)
	}
	var memos []app.MemoReport
	if _, err := PinnedStage(cfg.StatePath, m.RunID, "MEMOS", &memos); err != nil {
		t.Fatal(err)
	}
	for _, report := range memos {
		if report.Result.Action != "ABSTAIN" {
			t.Fatal("synthetic research leaked into owner memo")
		}
	}
}

func TestLinkedHypotheticalDecisionRejectsDriftAndTamper(t *testing.T) {
	cfg := testConfig(t)
	m, err := New(cfg, nil).Run(context.Background(), time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	d, err := BuildSyntheticDecision(context.Background(), cfg.StatePath, m.RunID, cfg)
	if err != nil {
		t.Fatal(err)
	}
	drift := cfg
	drift.CommissionBPS++
	if _, err := ReplaySyntheticDecision(context.Background(), cfg.StatePath, m.RunID, drift); !errorsIsConfigDrift(err) {
		t.Fatalf("config drift accepted: %v", err)
	}
	if _, err := PinnedSyntheticDecision(context.Background(), cfg.StatePath, m.RunID); err != nil {
		t.Fatalf("frozen readback must survive config drift: %v", err)
	}
	d.Cases[0].Classification = "HYPOTHETICAL_SELL_CASE"
	d.SHA256 = decisionHash(d)
	b, _ := json.Marshal(d)
	if err := os.WriteFile(decisionPath(cfg.StatePath, m.RunID), b, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := PinnedSyntheticDecision(context.Background(), cfg.StatePath, m.RunID); err == nil {
		t.Fatal("rehash of modified classification was accepted")
	}
	if _, err := BuildSyntheticDecision(context.Background(), cfg.StatePath, m.RunID, cfg); err == nil {
		t.Fatal("create over corrupt artifact was accepted")
	}
	if _, err := LoadRun(cfg.StatePath, m.RunID); err != nil {
		t.Fatalf("bad linked artifact damaged parent run: %v", err)
	}
}

func TestLinkedHypotheticalDecisionConcurrentCreateAndGaps(t *testing.T) {
	cfg := testConfig(t)
	m, err := New(cfg, nil).Run(context.Background(), time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan SyntheticDecision, 2)
	errors := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d, err := BuildSyntheticDecision(context.Background(), cfg.StatePath, m.RunID, cfg)
			results <- d
			errors <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errors)
	for err := range errors {
		if err != nil {
			t.Fatalf("idempotent concurrent build failed: %v", err)
		}
	}
	var first string
	for d := range results {
		if first != "" && d.SHA256 != first {
			t.Fatal("concurrent builders published divergent artifacts")
		}
		first = d.SHA256
	}
	d, err := PinnedSyntheticDecision(context.Background(), cfg.StatePath, m.RunID)
	if err != nil || d.SHA256 != first {
		t.Fatalf("winner unreadable: %v", err)
	}
	buy, hold, exit, noTrade := d.Cases[0], d.Cases[1], d.Cases[2], d.Cases[3]
	if buy.Comparison.State != "SYNTHETIC_RESEARCH_PREVIEW" || buy.TradePattern != "COUNTERFACTUAL_BUY" || buy.Classification != "HYPOTHETICAL_ABSTAIN_EVIDENCE_GAP" || buy.Comparison.ImprovementKopecks <= 0 {
		t.Fatalf("counterfactual buy must not become evidence-qualified: %+v", buy)
	}
	if hold.TradePattern != "HELD_NO_CHANGE" || exit.TradePattern != "COUNTERFACTUAL_SELL" || !strings.HasPrefix(exit.Classification, "HYPOTHETICAL_ABSTAIN") || noTrade.TradePattern != "CASH_NO_TRADE" {
		t.Fatal("held/exit/no-trade patterns missing or mislabeled")
	}
	for _, c := range d.Cases {
		if len(c.Citations) == 0 || !c.Input.Gates.MarginDisabled || !c.Input.Gates.ShortDisabled || c.Comparison.RecommendationAllowed || c.Comparison.Proposed.CombinedInterimLossKopecks > 1500000 || c.Comparison.Proposed.CombinedTerminalLossKopecks > 1500000 {
			t.Fatalf("fixture citation, leverage or modeled stress safety failed: %+v", c)
		}
	}
	if buy.Comparison.Alternatives[2].Kind != "DEPOSIT" || !buy.Comparison.Alternatives[2].Priced || hold.Comparison.Alternatives[3].Priced {
		t.Fatal("hypothetical deposit or held OFZ caveat missing")
	}
	if !strings.Contains(strings.Join(hold.RationaleCodes, ","), "COMPARATOR_UNPRICED_OFZ") {
		t.Fatal("unpriced held comparator not surfaced in rationale")
	}
}

func TestLinkedHypotheticalDecisionDateBoundary(t *testing.T) {
	for _, test := range []struct {
		name string
		asOf time.Time
		want bool
	}{
		{"last_supported_utc", time.Date(2026, 10, 29, 23, 59, 59, 0, time.UTC), true},
		{"first_unsupported_utc", time.Date(2026, 10, 30, 0, 0, 0, 0, time.UTC), false},
		{"matured_bond", time.Date(2027, 10, 2, 10, 0, 0, 0, time.UTC), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg := testConfig(t)
			m, err := New(cfg, nil).Run(context.Background(), test.asOf)
			if err != nil {
				t.Fatal(err)
			}
			_, err = BuildSyntheticDecision(context.Background(), cfg.StatePath, m.RunID, cfg)
			if test.want && err != nil || !test.want && (err == nil || !strings.Contains(err.Error(), "frozen 2026-10-29")) {
				t.Fatalf("hypothetical date gate mismatch: %v", err)
			}
			if _, err := LoadRun(cfg.StatePath, m.RunID); err != nil {
				t.Fatalf("optional bridge outcome damaged parent: %v", err)
			}
		})
	}
}

func errorsIsConfigDrift(err error) bool {
	return err != nil && strings.Contains(err.Error(), "ANALYSIS_CONFIG_DRIFT")
}
