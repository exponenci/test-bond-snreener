package tinvest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"
)

func runHistorySequence(t *testing.T, sequence *historySequence) error {
	t.Helper()
	for step := 0; step <= maxHistoryPages; step++ {
		done, err := sequence.step(context.Background(), HistorySequenceVersion)
		if err != nil {
			return err
		}
		if done {
			return nil
		}
	}
	return errors.New("fixture sequence did not finish")
}

func TestHistorySequenceRetrievalVisibilityAndRedaction(t *testing.T) {
	clock := sequenceClock(testNow, testNow.Add(time.Second), testNow.Add(2*time.Second), testNow.Add(3*time.Second), testNow.Add(4*time.Second), testNow.Add(5*time.Second), testNow.Add(6*time.Second))
	adapter, requests := historyFakeClock(t, nil, nil, clock)
	sequence, err := newHistorySequence(context.Background(), adapter, capabilityRoster(), HistorySequenceVersion)
	if err != nil || runHistorySequence(t, sequence) != nil {
		t.Fatalf("fixture history sequence failed: %v", err)
	}
	summary := sequence.summary()
	if summary.State != "BOUNDED_FIXTURE_HISTORY_COLLECTED" || summary.CoverageState != "COVERAGE_UNKNOWN" || summary.DecisionReady || summary.AllOwnerAccountsKnown || summary.HistoryReconciled || summary.OperationPageCount != 4 || summary.OperationRowCount != 11 || summary.RepeatedProviderIDCount != 1 || len(summary.Sources) != 5 || *requests != 5 {
		t.Fatalf("unsafe completed sequence: %+v requests=%d", summary, *requests)
	}
	early, err := sequence.observationsAt(testNow.Add(2 * time.Second))
	if err != nil || len(early) != 1 {
		t.Fatalf("retrieval-time cutoff leaked a correction: %d %v", len(early), err)
	}
	corrected, err := sequence.observationsAt(testNow.Add(3 * time.Second))
	if err != nil || len(corrected) != 4 || corrected[0].providerID != corrected[1].providerID {
		t.Fatalf("mutable provider ID was deduplicated: %d %v", len(corrected), err)
	}
	if _, err := sequence.observationsAt(testNow.Add(7 * time.Second)); !errors.Is(err, ErrReadOnlyUnsafe) {
		t.Fatalf("post-capture visibility allowed: %v", err)
	}
	sequence.capture.pages[2].RetrievedAt = testNow
	if _, err := sequence.observationsAt(testNow.Add(3 * time.Second)); !errors.Is(err, ErrReadOnlyUnsafe) {
		t.Fatalf("mutated retrieval lineage accepted: %v", err)
	}
	if sequence.summary().State != "INTEGRITY_FAILED" || sequence.summary().OperationRowCount != 0 {
		t.Fatal("corrupt completed sequence exposed its prior activity summary")
	}
	var logs bytes.Buffer
	slog.New(slog.NewJSONHandler(&logs, nil)).Info("history", slog.Any("sequence", sequence), slog.Any("summary", summary))
	encoded, _ := json.Marshal(sequence)
	for _, public := range []string{logs.String(), fmt.Sprintf("%+v", sequence), string(encoded)} {
		for _, secret := range []string{"account-a", "account-b", "account-c", "mutable-op", "cursor-a-2", "mock-secret-token"} {
			if strings.Contains(public, secret) {
				t.Fatalf("fixture sequence leaked %s", secret)
			}
		}
	}
}

func TestHistorySequenceCompletedStepRevalidatesCheckpoint(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*historySequence) string
	}{
		{"mutated-page", func(s *historySequence) string {
			s.capture.pages[2].raw[0] ^= 1
			return HistorySequenceVersion
		}},
		{"changed-version", func(*historySequence) string { return "changed-fixture-version" }},
		{"missing-adapter", func(s *historySequence) string {
			s.adapter = nil
			return HistorySequenceVersion
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			adapter, _ := historyFake(t, nil, nil)
			sequence, err := newHistorySequence(context.Background(), adapter, capabilityRoster(), HistorySequenceVersion)
			if err != nil || runHistorySequence(t, sequence) != nil {
				t.Fatalf("fixture sequence failed: %v", err)
			}
			version := tc.change(sequence)
			done, err := sequence.step(context.Background(), version)
			if done || !errors.Is(err, ErrReadOnlyUnsafe) || sequence.summary().State != "FAILED" || len(sequence.capture.pages) != 0 {
				t.Fatalf("invalid completed sequence still reported done: done=%t err=%v", done, err)
			}
		})
	}
}

func TestHistorySequenceCancellationResumeAndFrozenCheckpoint(t *testing.T) {
	issued := 0
	adapter, requests := historyFake(t, nil, func(context.Context) (string, error) {
		issued++
		return "mock-secret-token", nil
	})
	sequence, err := newHistorySequence(context.Background(), adapter, capabilityRoster(), HistorySequenceVersion)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := sequence.step(context.Background(), HistorySequenceVersion); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := sequence.step(ctx, HistorySequenceVersion); !errors.Is(err, ErrReadOnlyInterrupted) || sequence.summary().State != "BUILDING" {
		t.Fatalf("cancellation did not leave private checkpoint: %v", err)
	}
	if _, err := sequence.observationsAt(testNow); !errors.Is(err, ErrReadOnlyUnsafe) {
		t.Fatalf("partial history became visible: %v", err)
	}
	if err := runHistorySequence(t, sequence); err != nil || issued != 1 || *requests != 6 || sequence.summary().OperationRowCount != 11 {
		t.Fatalf("same-process resume failed: %v issued=%d requests=%d", err, issued, *requests)
	}
	adapter, _ = historyFake(t, nil, nil)
	corrupt, err := newHistorySequence(context.Background(), adapter, capabilityRoster(), HistorySequenceVersion)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := corrupt.step(context.Background(), HistorySequenceVersion); err != nil {
		t.Fatal(err)
	}
	corrupt.capture.pages[0].raw[0] ^= 1
	if _, err := corrupt.step(context.Background(), HistorySequenceVersion); !errors.Is(err, ErrReadOnlyUnsafe) || corrupt.summary().State != "FAILED" {
		t.Fatalf("tampered checkpoint resumed: %v", err)
	}
}

func TestHistorySequenceAbandonedResponseCountsAgainstBudget(t *testing.T) {
	adapter, requests := historyFake(t, nil, nil)
	sequence, err := newHistorySequence(context.Background(), adapter, capabilityRoster(), HistorySequenceVersion)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sequence.step(context.Background(), HistorySequenceVersion); err != nil {
		t.Fatal(err)
	}
	id := sequence.ids[0]
	body := map[string]any{"accountId": id, "limit": historyPageLimit, "withoutCommissions": false, "withoutTrades": false, "withoutOvernights": false}
	page, err := sequence.fetch(context.Background(), operationsPath, id, "", body)
	if err != nil {
		t.Fatal(err)
	}
	sequence.interrupted()
	if sequence.responses != 2 || sequence.rawBytes != len(sequence.capture.pages[0].raw)+len(page.raw) || sequence.operationPages != 0 || len(sequence.capture.pages) != 1 || sequence.cursor != "" {
		t.Fatal("abandoned response changed committed checkpoint or escaped I/O budget")
	}
	if err := runHistorySequence(t, sequence); err != nil || *requests != 7 || sequence.responses != 7 || sequence.operationPages != 4 || len(sequence.capture.pages) != 6 {
		t.Fatalf("conservative resume failed: %v requests=%d responses=%d", err, *requests, sequence.responses)
	}
}

func TestHistorySequenceCancellationAfterSuccessfulResponseChargesBudget(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clockCalls := 0
	adapter, requests := historyFakeClock(t, nil, nil, func() time.Time {
		clockCalls++
		if clockCalls == 3 {
			cancel()
		}
		return testNow
	})
	sequence, err := newHistorySequence(ctx, adapter, capabilityRoster(), HistorySequenceVersion)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sequence.step(ctx, HistorySequenceVersion); err != nil {
		t.Fatal(err)
	}
	if done, err := sequence.step(ctx, HistorySequenceVersion); done || !errors.Is(err, ErrReadOnlyInterrupted) {
		t.Fatalf("post-response cancellation not interrupted: done=%t err=%v", done, err)
	}
	if sequence.responses != 2 || sequence.rawBytes != len(capabilityAccountsFixture)+len(historyFixture(sequence.ids[0], "")) || sequence.operationPages != 0 || len(sequence.capture.pages) != 1 || !sequence.needsRecheck {
		t.Fatal("successful canceled response escaped budget or advanced checkpoint")
	}
	if err := runHistorySequence(t, sequence); err != nil || *requests != 7 || sequence.responses != 7 || sequence.summary().OperationRowCount != 11 {
		t.Fatalf("resume after canceled response failed: %v requests=%d", err, *requests)
	}
}

func TestHistorySequenceCancellationAfterFinalPageCommitResumes(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clockCalls := 0
	adapter, requests := historyFakeClock(t, nil, nil, func() time.Time {
		clockCalls++
		if clockCalls == 7 {
			cancel()
		}
		return testNow
	})
	sequence, err := newHistorySequence(ctx, adapter, capabilityRoster(), HistorySequenceVersion)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		done, err := sequence.step(ctx, HistorySequenceVersion)
		if i < 4 && (done || err != nil) {
			t.Fatalf("fixture stopped early on step %d: done=%t err=%v", i, done, err)
		}
		if i == 4 && (done || !errors.Is(err, ErrReadOnlyInterrupted)) {
			t.Fatalf("final-page cancellation not interrupted: done=%t err=%v", done, err)
		}
	}
	if sequence.accountIndex != len(sequence.ids) || sequence.operationPages != 4 || len(sequence.capture.accounts) != len(sequence.ids) || len(sequence.capture.pages) != 5 || !sequence.needsRecheck || sequence.summary().State != "BUILDING" {
		t.Fatal("final page was not committed as a private paused checkpoint")
	}
	if err := runHistorySequence(t, sequence); err != nil || *requests != 6 || sequence.responses != 6 || sequence.summary().OperationRowCount != 11 {
		t.Fatalf("final-page resume failed: %v requests=%d", err, *requests)
	}
}

func TestHistorySequenceRefusesChangedRosterAfterPause(t *testing.T) {
	rosterCalls := 0
	adapter, _ := fakeReadOnly(t, func(path, account, cursor string, body map[string]any) (string, int, bool) {
		switch path {
		case accountsPath:
			rosterCalls++
			if rosterCalls == 2 {
				return strings.Replace(capabilityAccountsFixture, `"id":"account-c"`, `"id":"account-x"`, 1), 200, true
			}
			return capabilityAccountsFixture, 200, true
		case operationsPath:
			return historyFixture(account, cursor), 200, true
		}
		return "", 0, false
	}, func() time.Time { return testNow })
	sequence, err := newHistorySequence(context.Background(), adapter, capabilityRoster(), HistorySequenceVersion)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sequence.step(context.Background(), HistorySequenceVersion); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := sequence.step(ctx, HistorySequenceVersion); !errors.Is(err, ErrReadOnlyInterrupted) {
		t.Fatal(err)
	}
	if _, err := sequence.step(context.Background(), HistorySequenceVersion); !errors.Is(err, ErrReadOnlyUnsafe) || sequence.summary().State != "FAILED" || rosterCalls != 2 {
		t.Fatalf("changed resumed roster accepted: %v roster_calls=%d", err, rosterCalls)
	}
}

func TestHistorySequenceFailureModesDoNotPublishPartialCapture(t *testing.T) {
	for _, tc := range []struct {
		name    string
		account string
		cursor  string
		change  func(string) string
		status  int
		want    error
	}{
		{"cursor-loop", "account-a", "cursor-a-2", func(raw string) string {
			return strings.Replace(raw, `"hasNext":false`, `"hasNext":true,"nextCursor":"cursor-a-2"`, 1)
		}, 200, ErrReadOnlyUnsafe},
		{"unauthorized", "account-c", "", func(string) string { return `{"account":"account-c","token":"mock-secret-token"}` }, 401, ErrReadOnlyAuth},
		{"rate-limited", "account-c", "", func(string) string { return `{"account":"account-c","token":"mock-secret-token"}` }, 429, ErrReadOnlyLimited},
		{"malformed", "account-c", "", func(string) string { return `{"hasNext":false,"items":null}` }, 200, ErrReadOnlyUnsafe},
	} {
		t.Run(tc.name, func(t *testing.T) {
			adapter, _ := historyFake(t, func(account, cursor, raw string) (string, int) {
				if account == tc.account && cursor == tc.cursor {
					return tc.change(raw), tc.status
				}
				return raw, 200
			}, nil)
			sequence, err := newHistorySequence(context.Background(), adapter, capabilityRoster(), HistorySequenceVersion)
			if err != nil {
				t.Fatal(err)
			}
			err = runHistorySequence(t, sequence)
			if !errors.Is(err, tc.want) || sequence.summary().State != "FAILED" || sequence.summary().OperationRowCount != 0 || len(sequence.capture.pages) != 0 || strings.Contains(err.Error(), "account-c") || strings.Contains(err.Error(), "mock-secret-token") {
				t.Fatalf("unsafe partial sequence: %v", err)
			}
			if _, err := sequence.observationsAt(testNow); !errors.Is(err, ErrReadOnlyUnsafe) {
				t.Fatalf("failed sequence exposed observations: %v", err)
			}
		})
	}
}

func TestHistorySequenceStaleVersionAndLiveAdapterRefused(t *testing.T) {
	adapter, _ := historyFakeClock(t, nil, nil, sequenceClock(testNow, testNow.Add(-time.Second)))
	sequence, err := newHistorySequence(context.Background(), adapter, capabilityRoster(), HistorySequenceVersion)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sequence.step(context.Background(), HistorySequenceVersion); !errors.Is(err, ErrReadOnlyUnsafe) || sequence.summary().State != "FAILED" {
		t.Fatalf("stale roster retrieval accepted: %v", err)
	}
	adapter, _ = historyFake(t, nil, nil)
	sequence, err = newHistorySequence(context.Background(), adapter, capabilityRoster(), HistorySequenceVersion)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sequence.step(context.Background(), HistorySequenceVersion); err != nil {
		t.Fatal(err)
	}
	if _, err := sequence.step(context.Background(), "changed-fixture-version"); !errors.Is(err, ErrReadOnlyUnsafe) || sequence.summary().State != "FAILED" {
		t.Fatalf("changed fixture version resumed: %v", err)
	}
	live, err := NewReadOnlyAdapter(func(context.Context) (string, error) { return "mock-secret-token", nil }, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := newHistorySequence(context.Background(), live, capabilityRoster(), HistorySequenceVersion); !errors.Is(err, ErrReadOnlyDisabled) {
		t.Fatalf("production-origin adapter entered fixture seam: %v", err)
	}
	if _, err := newHistorySequence(context.Background(), adapter, capabilityRoster(), "other-version"); !errors.Is(err, ErrReadOnlyDisabled) {
		t.Fatalf("unknown fixture version accepted: %v", err)
	}
	lateClock := sequenceClock(testNow, testNow.Add(time.Second), testNow.Add(2*time.Second), testNow.Add(3*time.Second), testNow.Add(4*time.Second), testNow.Add(5*time.Second), testNow.Add(20*time.Second+time.Nanosecond))
	adapter, _ = historyFakeClock(t, nil, nil, lateClock)
	sequence, err = newHistorySequence(context.Background(), adapter, capabilityRoster(), HistorySequenceVersion)
	if err != nil {
		t.Fatal(err)
	}
	if err := runHistorySequence(t, sequence); !errors.Is(err, ErrReadOnlyUnsafe) || sequence.summary().State != "FAILED" {
		t.Fatalf("elapsed fixture window accepted: %v", err)
	}
}

func TestHistorySequenceNoOrderHTTPPath(t *testing.T) {
	adapter, _ := fakeReadOnly(t, func(path, account, cursor string, body map[string]any) (string, int, bool) {
		if path != accountsPath && path != operationsPath {
			t.Fatalf("unexpected method path %s", path)
		}
		if path == accountsPath {
			if body["status"] != "ACCOUNT_STATUS_ALL" {
				t.Fatal("roster not ALL")
			}
			return capabilityAccountsFixture, http.StatusOK, true
		}
		if body["limit"] != float64(100) || body["withoutCommissions"] != false || body["withoutTrades"] != false || body["withoutOvernights"] != false || len(body) > 6 {
			t.Fatal("history request narrowed")
		}
		return historyFixture(account, cursor), http.StatusOK, true
	}, func() time.Time { return testNow })
	sequence, err := newHistorySequence(context.Background(), adapter, capabilityRoster(), HistorySequenceVersion)
	if err != nil || runHistorySequence(t, sequence) != nil {
		t.Fatalf("history request boundary: %v", err)
	}
}

func TestHistorySequenceAggregateAndAccountCaps(t *testing.T) {
	t.Run("aggregate-bytes", func(t *testing.T) {
		adapter, _ := historyFake(t, func(account, cursor, raw string) (string, int) {
			if account != "account-a" {
				return raw, 200
			}
			page := 0
			if cursor != "" {
				if _, err := fmt.Sscanf(cursor, "page-%d", &page); err != nil {
					t.Fatal(err)
				}
			}
			if page < 5 {
				return historySizedPage(account, fmt.Sprintf("page-%d", page+1), 3<<20), 200
			}
			return historySizedPage(account, "", 3<<20), 200
		}, nil)
		sequence, err := newHistorySequence(context.Background(), adapter, capabilityRoster(), HistorySequenceVersion)
		if err != nil {
			t.Fatal(err)
		}
		if err := runHistorySequence(t, sequence); !errors.Is(err, ErrReadOnlyUnsafe) || sequence.summary().State != "FAILED" || len(sequence.capture.pages) != 0 {
			t.Fatalf("aggregate byte overflow accepted: %v", err)
		}
	})
	t.Run("per-account-pages", func(t *testing.T) {
		adapter, _ := historyFake(t, func(account, cursor, raw string) (string, int) {
			if account != "account-a" {
				return raw, 200
			}
			page := 0
			if cursor != "" {
				if _, err := fmt.Sscanf(cursor, "page-%d", &page); err != nil {
					t.Fatal(err)
				}
			}
			return fmt.Sprintf(`{"hasNext":true,"nextCursor":"page-%d","items":[%s]}`, page+1, historyRow(account, "page-op", "OPERATION_TYPE_COUPON", "OPERATION_STATE_EXECUTED", "")), 200
		}, nil)
		sequence, err := newHistorySequence(context.Background(), adapter, capabilityRoster(), HistorySequenceVersion)
		if err != nil {
			t.Fatal(err)
		}
		if err := runHistorySequence(t, sequence); !errors.Is(err, ErrReadOnlyUnsafe) || sequence.summary().State != "FAILED" || len(sequence.capture.pages) != 0 {
			t.Fatalf("per-account page overflow accepted: %v", err)
		}
	})
	t.Run("total-pages", func(t *testing.T) {
		rosterRaw := strings.Replace(capabilityAccountsFixture, `,{"id":"other-iis"`, `,{"id":"account-d","type":"ACCOUNT_TYPE_TINKOFF","status":"ACCOUNT_STATUS_OPEN","accessLevel":"ACCOUNT_ACCESS_LEVEL_READ_ONLY"},{"id":"other-iis"`, 1)
		roster := CapabilityRoster{ExpectedOpenIDs: []string{"account-a", "account-b", "account-d"}, ExpectedClosedIDs: []string{"account-c"}}
		adapter, requests := historyFakeWithRoster(t, rosterRaw, func(account, cursor, _ string) (string, int) {
			page := 0
			if cursor != "" {
				if _, err := fmt.Sscanf(cursor, "page-%d", &page); err != nil {
					t.Fatal(err)
				}
			}
			row := historyRow(account, "page-op", "OPERATION_TYPE_COUPON", "OPERATION_STATE_EXECUTED", "")
			if page == maxHistoryPerAccount-1 {
				return fmt.Sprintf(`{"hasNext":false,"items":[%s]}`, row), 200
			}
			return fmt.Sprintf(`{"hasNext":true,"nextCursor":"page-%d","items":[%s]}`, page+1, row), 200
		}, nil, func() time.Time { return testNow })
		sequence, err := newHistorySequence(context.Background(), adapter, roster, HistorySequenceVersion)
		if err != nil {
			t.Fatal(err)
		}
		if err := runHistorySequence(t, sequence); !errors.Is(err, ErrReadOnlyUnsafe) || sequence.summary().State != "FAILED" || *requests != maxHistoryPages {
			t.Fatalf("total page overflow accepted: %v requests=%d", err, *requests)
		}
	})
}
