package tinvest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"
)

const historyTime = "2026-10-01T10:00:00Z"

func historyRow(account, id, typ, state, extra string) string {
	return fmt.Sprintf(`{"brokerAccountId":%q,"id":%q,"date":%q,"type":%q,"state":%q,"payment":{"currency":"rub","units":"1","nano":0}%s}`, account, id, historyTime, typ, state, extra)
}

func historyFixture(account, cursor string) string {
	var rows []string
	var next string
	switch account + ":" + cursor {
	case "account-a:":
		rows = []string{historyRow(account, "mutable-op", "OPERATION_TYPE_BUY", "OPERATION_STATE_EXECUTED", `,"instrumentUid":"bond-a","quantity":"3","quantityDone":"2","commission":{"currency":"rub","units":"-1","nano":0},"tradesInfo":{"trades":[{"num":"trade-a","date":"2026-10-01T10:00:00Z","quantity":"2","price":{"currency":"rub","units":"50","nano":0}}]}`)}
		next = "cursor-a-2"
	case "account-a:cursor-a-2":
		rows = []string{
			historyRow(account, "mutable-op", "OPERATION_TYPE_BUY", "OPERATION_STATE_EXECUTED", `,"instrumentUid":"bond-a","quantity":"3","quantityDone":"3","tradesInfo":{"trades":[{"num":"trade-a2","date":"2026-10-01T10:00:00Z","quantity":"1","price":{"currency":"rub","units":"51","nano":0}}]}`),
			historyRow(account, "commission-a", "OPERATION_TYPE_BROKER_FEE", "OPERATION_STATE_EXECUTED", ""),
			historyRow(account, "tax-a", "OPERATION_TYPE_BOND_TAX_PROGRESSIVE", "OPERATION_STATE_EXECUTED", ""),
		}
	case "account-b:":
		rows = []string{
			historyRow(account, "coupon-old-id", "OPERATION_TYPE_COUPON", "OPERATION_STATE_EXECUTED", `,"childOperations":[{"instrumentUid":"bond-a","payment":{"currency":"rub","units":"1","nano":0}}]`),
			historyRow(account, "coupon-new-id", "OPERATION_TYPE_COUPON", "OPERATION_STATE_EXECUTED", ""),
			historyRow(account, "amort-b", "OPERATION_TYPE_BOND_REPAYMENT", "OPERATION_STATE_EXECUTED", ""),
			historyRow(account, "transfer-b", "OPERATION_TYPE_TRANS_BS_BS", "OPERATION_STATE_EXECUTED", ""),
		}
	case "account-c:":
		rows = []string{
			historyRow(account, "cancel-c", "OPERATION_TYPE_SELL", "OPERATION_STATE_CANCELED", `,"instrumentUid":"bond-a","quantity":"1","cancelDateTime":"2026-10-01T10:01:00Z","tradesInfo":{"trades":[]}`),
			historyRow(account, "partial-c", "OPERATION_TYPE_INPUT", "OPERATION_STATE_PROGRESS", ""),
			historyRow(account, "margin-c", "OPERATION_TYPE_MARGIN_FEE", "OPERATION_STATE_EXECUTED", ""),
		}
	default:
		return `{}`
	}
	if next != "" {
		return fmt.Sprintf(`{"hasNext":true,"nextCursor":%q,"items":[%s]}`, next, strings.Join(rows, ","))
	}
	return fmt.Sprintf(`{"hasNext":false,"items":[%s]}`, strings.Join(rows, ","))
}

func historyFake(t *testing.T, mutate func(account, cursor, raw string) (string, int), token TokenSource) (*ReadOnlyAdapter, *int) {
	return historyFakeClock(t, mutate, token, func() time.Time { return testNow })
}

func historyFakeClock(t *testing.T, mutate func(account, cursor, raw string) (string, int), token TokenSource, clock func() time.Time) (*ReadOnlyAdapter, *int) {
	return historyFakeWithRoster(t, capabilityAccountsFixture, mutate, token, clock)
}

func historyFakeWithRoster(t *testing.T, rosterRaw string, mutate func(account, cursor, raw string) (string, int), token TokenSource, clock func() time.Time) (*ReadOnlyAdapter, *int) {
	t.Helper()
	requests := new(int)
	if token == nil {
		token = func(context.Context) (string, error) { return "mock-secret-token", nil }
	}
	a := newReadOnlyAdapter(token, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		*requests++
		if req.Header.Get("Authorization") != "Bearer mock-secret-token" {
			t.Error("credential changed within history cycle")
		}
		body, err := io.ReadAll(req.Body)
		if err != nil {
			t.Error(err)
		}
		fields, err := objectFields(body)
		if err != nil {
			t.Error(err)
		}
		var raw string
		status := 200
		switch req.URL.Path {
		case accountsPath:
			if string(fields["status"]) != `"ACCOUNT_STATUS_ALL"` {
				t.Error("roster was not requested with ALL")
			}
			raw = rosterRaw
		case operationsPath:
			account, e1 := requiredString(fields, "accountId")
			if e1 != nil || string(fields["limit"]) != "100" || string(fields["withoutCommissions"]) != "false" || string(fields["withoutTrades"]) != "false" || string(fields["withoutOvernights"]) != "false" || len(fields["state"]) != 0 || len(fields["operationTypes"]) != 0 || len(fields["from"]) != 0 || len(fields["to"]) != 0 {
				t.Error("history request narrowed or omitted source flags")
			}
			var cursor string
			if len(fields["cursor"]) != 0 && json.Unmarshal(fields["cursor"], &cursor) != nil {
				t.Error("bad request cursor")
			}
			raw = historyFixture(account, cursor)
			if mutate != nil {
				raw, status = mutate(account, cursor, raw)
			}
		default:
			t.Errorf("unexpected history method: %s", req.URL.Path)
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(raw)), Request: req}, nil
	}), clock)
	return a, requests
}

func TestHistoryThreeAccountContractAndRedaction(t *testing.T) {
	a, requests := historyFake(t, nil, nil)
	capture, err := a.CollectHistory(context.Background(), capabilityRoster())
	if err != nil {
		t.Fatal(err)
	}
	s := capture.Summary()
	if s.Version != HistoryVersion || s.Mode != ReadOnlyContractMode || s.CoverageState != "COVERAGE_UNKNOWN" || s.DecisionReady || s.AllOwnerAccountsKnown || s.HistoryReconciled || !s.ExpectedRosterMatched || s.OpenOrdinaryCount != 2 || s.ClosedOrdinaryCount != 1 || s.OperationPageCount != 4 || s.OperationRowCount != 11 || s.RepeatedProviderIDCount != 1 || s.MarginCreditRowCount != 1 || s.ExecutedCount != 9 || s.CanceledCount != 1 || s.ProgressCount != 1 || len(s.Sources) != 5 || *requests != 5 {
		t.Fatalf("wrong bounded history summary: %+v requests=%d", s, *requests)
	}
	if len(capture.accounts) != 3 || len(capture.accounts[0].operations) != 4 || capture.accounts[0].operations[0].providerID != capture.accounts[0].operations[1].providerID || capture.accounts[0].operations[0].tradeCount != 1 || capture.accounts[0].operations[0].commission == nil || *capture.accounts[0].operations[0].quantity != 3 {
		t.Fatal("private operations were deduped or lost exact pieces/trade/commission")
	}
	if capture.accounts[1].operations[0].providerID == capture.accounts[1].operations[1].providerID {
		t.Fatal("changed provider IDs not preserved separately")
	}
	for _, source := range s.Sources {
		if source.RetrievedAt != testNow || len(source.RequestSHA256) != 64 || len(source.ResponseSHA256) != 64 {
			t.Fatal("page lineage missing")
		}
	}
	if len(capture.pages) != 5 || len(capture.pages[1].RawCopy()) == 0 {
		t.Fatal("private immutable-source pages missing")
	}
	again, err := historyFakeForDigest(t)
	if err != nil || s.Digest != again.Digest {
		t.Fatalf("history digest nondeterministic: %v", err)
	}
	for _, gap := range []string{"MARGIN_OR_CREDIT_HISTORY_OBSERVED_POLICY_BLOCK", "BROKER_REPORT_AND_OPENING_BALANCE_REQUIRED", "MUTABLE_PROVIDER_IDS_NOT_EVENT_IDENTITY"} {
		if !containsHistoryGap(s.Gaps, gap) {
			t.Fatalf("missing gap: %s", gap)
		}
	}
	s.Sources[0].Method = "tampered"
	s.Gaps[0] = "tampered"
	if capture.Summary().Sources[0].Method == "tampered" || capture.Summary().Gaps[0] == "tampered" {
		t.Fatal("public summary mutated private capture")
	}
	encoded, err := json.Marshal(capture)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	slog.New(slog.NewJSONHandler(&logs, nil)).Info("history", slog.Any("capture", capture), slog.Any("summary", capture.Summary()), slog.Any("roster", capabilityRoster()))
	slog.New(slog.NewTextHandler(&logs, nil)).Info("history", slog.Any("capture", capture), slog.Any("summary", capture.Summary()), slog.Any("roster", capabilityRoster()))
	for _, public := range []string{string(encoded), fmt.Sprintf("%+v", capture), fmt.Sprintf("%#v", capture), logs.String()} {
		for _, secret := range []string{"account-a", "account-b", "account-c", "mutable-op", "cursor-a-2", "commission-a", "mock-secret-token", "bond-a"} {
			if strings.Contains(public, secret) {
				t.Fatalf("history public surface leaked %s", secret)
			}
		}
	}
	for _, privateField := range []string{"operation_row_count", "margin_credit_row_count", "executed_count", "repeated_provider_id_count"} {
		if strings.Contains(logs.String(), privateField) || strings.Contains(fmt.Sprintf("%+v", capture.Summary()), privateField) {
			t.Fatalf("owner activity leaked to log/format: %s", privateField)
		}
	}
}

func historyFakeForDigest(t *testing.T) (HistorySummary, error) {
	a, _ := historyFake(t, nil, nil)
	c, err := a.CollectHistory(context.Background(), capabilityRoster())
	return c.Summary(), err
}

func containsHistoryGap(gaps []string, want string) bool {
	for _, gap := range gaps {
		if gap == want {
			return true
		}
	}
	return false
}

func TestHistoryFailsClosedWithoutPartialCapture(t *testing.T) {
	for _, tc := range []struct {
		name    string
		account string
		cursor  string
		change  func(string) string
		status  int
		want    error
	}{
		{"repeated-cursor", "account-a", "cursor-a-2", func(raw string) string {
			return strings.Replace(raw, `"hasNext":false`, `"hasNext":true,"nextCursor":"cursor-a-2"`, 1)
		}, 200, ErrReadOnlyUnsafe},
		{"empty-next", "account-a", "", func(raw string) string { return strings.Replace(raw, `"cursor-a-2"`, `""`, 1) }, 200, ErrReadOnlyUnsafe},
		{"has-next-no-items", "account-a", "", func(string) string { return `{"hasNext":true,"nextCursor":"cursor-a-2","items":[]}` }, 200, ErrReadOnlyUnsafe},
		{"duplicate-envelope-key", "account-b", "", func(raw string) string {
			return strings.Replace(raw, `"hasNext":false`, `"hasNext":false,"hasNext":true`, 1)
		}, 200, ErrReadOnlyUnsafe},
		{"duplicate-nested-money-key", "account-b", "", func(raw string) string { return strings.Replace(raw, `"units":"1"`, `"units":"1","units":"2"`, 1) }, 200, ErrReadOnlyUnsafe},
		{"malformed-child-operation", "account-b", "", func(raw string) string {
			return strings.Replace(raw, `"instrumentUid":"bond-a","payment":`, `"instrumentUid":"bond-a","instrumentUid":"bond-b","payment":`, 1)
		}, 200, ErrReadOnlyUnsafe},
		{"unknown-envelope", "account-b", "", func(raw string) string {
			return strings.Replace(raw, `"hasNext":false`, `"extra":"secret","hasNext":false`, 1)
		}, 200, ErrReadOnlyUnsafe},
		{"account-mismatch", "account-c", "", func(raw string) string {
			return strings.Replace(raw, `"brokerAccountId":"account-c"`, `"brokerAccountId":"account-b"`, 1)
		}, 200, ErrReadOnlyUnsafe},
		{"unknown-type", "account-c", "", func(raw string) string {
			return strings.Replace(raw, `"OPERATION_TYPE_MARGIN_FEE"`, `"OPERATION_TYPE_NEW_UNKNOWN"`, 1)
		}, 200, ErrReadOnlyUnsafe},
		{"unknown-state", "account-c", "", func(raw string) string {
			return strings.Replace(raw, `"OPERATION_STATE_PROGRESS"`, `"OPERATION_STATE_UNSPECIFIED"`, 1)
		}, 200, ErrReadOnlyUnsafe},
		{"missing-payment", "account-c", "", func(raw string) string {
			return strings.Replace(raw, `,"payment":{"currency":"rub","units":"1","nano":0}`, ``, 1)
		}, 200, ErrReadOnlyUnsafe},
		{"missing-has-next", "account-c", "", func(raw string) string { return strings.Replace(raw, `"hasNext":false,`, ``, 1) }, 200, ErrReadOnlyUnsafe},
		{"oversize", "account-c", "", func(string) string { return strings.Repeat("x", (4<<20)+1) }, 200, ErrReadOnlyUnsafe},
		{"rate-limited", "account-c", "", func(string) string { return `{"token":"mock-secret-token","id":"account-c"}` }, 429, ErrReadOnlyLimited},
		{"unauthorized", "account-c", "", func(string) string { return `{"token":"mock-secret-token","id":"account-c"}` }, 401, ErrReadOnlyAuth},
		{"future-event", "account-c", "", func(raw string) string { return strings.Replace(raw, historyTime, "2027-10-01T10:00:00Z", 1) }, 200, ErrReadOnlyUnsafe},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := historyFake(t, func(account, cursor, raw string) (string, int) {
				if account == tc.account && cursor == tc.cursor {
					return tc.change(raw), tc.status
				}
				return raw, 200
			}, nil)
			capture, err := a.CollectHistory(context.Background(), capabilityRoster())
			if !errors.Is(err, tc.want) || capture.Summary().State != "" || (err != nil && (strings.Contains(err.Error(), "account-c") || strings.Contains(err.Error(), "mock-secret-token"))) {
				t.Fatalf("unsafe partial or leaking failure: %+v %v", capture.Summary(), err)
			}
		})
	}
}

func TestHistoryRosterCredentialAndCancel(t *testing.T) {
	issued := 0
	a, requests := historyFake(t, nil, func(context.Context) (string, error) {
		issued++
		if issued == 1 {
			return "mock-secret-token", nil
		}
		return "rotated-token", nil
	})
	if _, err := a.CollectHistory(context.Background(), capabilityRoster()); err != nil || issued != 1 || *requests != 5 {
		t.Fatalf("history credential not pinned: issued=%d requests=%d err=%v", issued, *requests, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a, _ = historyFake(t, nil, nil)
	if _, err := a.CollectHistory(ctx, capabilityRoster()); !errors.Is(err, ErrReadOnlyInterrupted) {
		t.Fatalf("cancel not preserved: %v", err)
	}
	a, _ = historyFake(t, nil, nil)
	if _, err := a.CollectHistory(context.Background(), CapabilityRoster{ExpectedOpenIDs: []string{"account-a"}, ExpectedClosedIDs: []string{"account-x"}}); !errors.Is(err, ErrReadOnlyUnsafe) {
		t.Fatalf("missing closed account accepted: %v", err)
	}
}

func TestHistoryPageAndSourceTimeBounds(t *testing.T) {
	a, _ := historyFake(t, func(account, cursor, raw string) (string, int) {
		if account != "account-a" {
			return raw, 200
		}
		page := 0
		if cursor != "" {
			if _, err := fmt.Sscanf(cursor, "page-%d", &page); err != nil {
				t.Fatal(err)
			}
		}
		return fmt.Sprintf(`{"hasNext":true,"nextCursor":"page-%d","items":[%s]}`, page+1, historyRow(account, "op", "OPERATION_TYPE_COUPON", "OPERATION_STATE_EXECUTED", "")), 200
	}, nil)
	if c, err := a.CollectHistory(context.Background(), capabilityRoster()); !errors.Is(err, ErrReadOnlyUnsafe) || c.Summary().State != "" {
		t.Fatalf("32-page account limit accepted: %+v %v", c.Summary(), err)
	}
	clock := sequenceClock(testNow, testNow.Add(time.Second), testNow.Add(2*time.Second), testNow.Add(time.Second))
	a, _ = historyFakeClock(t, nil, nil, clock)
	if c, err := a.CollectHistory(context.Background(), capabilityRoster()); !errors.Is(err, ErrReadOnlyUnsafe) || c.Summary().State != "" {
		t.Fatalf("retrieval-time inversion accepted: %+v %v", c.Summary(), err)
	}
	for _, tc := range []struct {
		name      string
		end       time.Time
		wantError bool
	}{
		{"exactly-20-seconds", testNow.Add(20 * time.Second), false},
		{"over-20-seconds", testNow.Add(20*time.Second + time.Nanosecond), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clock := sequenceClock(testNow, testNow.Add(time.Second), testNow.Add(2*time.Second), testNow.Add(3*time.Second), testNow.Add(4*time.Second), testNow.Add(5*time.Second), tc.end)
			a, _ := historyFakeClock(t, nil, nil, clock)
			capture, err := a.CollectHistory(context.Background(), capabilityRoster())
			if tc.wantError {
				if !errors.Is(err, ErrReadOnlyUnsafe) || capture.Summary().State != "" {
					t.Fatalf("elapsed-time overflow published partial capture: %+v %v", capture.Summary(), err)
				}
			} else if err != nil || capture.Summary().State != "BOUNDED_TOKEN_VISIBLE_PAGES_COLLECTED" {
				t.Fatalf("exact elapsed-time boundary rejected: %+v %v", capture.Summary(), err)
			}
		})
	}
}

func historySizedPage(account, nextCursor string, targetBytes int) string {
	base := historyRow(account, "sized-op", "OPERATION_TYPE_COUPON", "OPERATION_STATE_EXECUTED", `,"description":""`)
	var envelope string
	if nextCursor == "" {
		envelope = fmt.Sprintf(`{"hasNext":false,"items":[%s]}`, base)
	} else {
		envelope = fmt.Sprintf(`{"hasNext":true,"nextCursor":%q,"items":[%s]}`, nextCursor, base)
	}
	return strings.Replace(envelope, `"description":""`, `"description":"`+strings.Repeat("x", targetBytes-len(envelope))+`"`, 1)
}

func TestHistoryAggregateByteBoundary(t *testing.T) {
	otherBytes := len(capabilityAccountsFixture) + len(historyFixture("account-b", "")) + len(historyFixture("account-c", ""))
	lastSize := maxHistoryRawBytes - otherBytes - 3*maxResponseBytes
	if lastSize <= 0 || lastSize > maxResponseBytes {
		t.Fatal("invalid aggregate boundary fixture")
	}
	for _, tc := range []struct {
		name      string
		extraByte bool
		wantError bool
	}{
		{"exactly-at-limit", false, false},
		{"one-byte-over-limit", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, requests := historyFake(t, func(account, cursor, raw string) (string, int) {
				if account == "account-a" {
					page := 0
					if cursor != "" {
						if _, err := fmt.Sscanf(cursor, "page-%d", &page); err != nil {
							t.Fatal(err)
						}
					}
					if page < 3 {
						return historySizedPage(account, fmt.Sprintf("page-%d", page+1), maxResponseBytes), 200
					}
					if page == 3 {
						return historySizedPage(account, "", lastSize), 200
					}
					t.Fatalf("unexpected page %d", page)
				}
				if account == "account-c" && tc.extraByte {
					return raw + " ", 200
				}
				return raw, 200
			}, nil)
			capture, err := a.CollectHistory(context.Background(), capabilityRoster())
			if tc.wantError {
				if !errors.Is(err, ErrReadOnlyUnsafe) || capture.Summary().State != "" {
					t.Fatalf("aggregate overflow published partial capture: %+v %v", capture.Summary(), err)
				}
			} else if err != nil || capture.Summary().OperationPageCount != 6 || len(capture.pages) != 7 {
				t.Fatalf("exact aggregate boundary rejected: %+v %v", capture.Summary(), err)
			} else {
				total := 0
				for _, page := range capture.pages {
					total += len(page.RawCopy())
				}
				if total != maxHistoryRawBytes {
					t.Fatalf("wrong raw byte total: %d", total)
				}
			}
			if *requests != 7 {
				t.Fatalf("unexpected request count: %d", *requests)
			}
		})
	}
}

func TestHistoryAggregatePageBoundary(t *testing.T) {
	rosterRaw := strings.Replace(capabilityAccountsFixture, `,{"id":"other-iis"`, `,{"id":"account-d","type":"ACCOUNT_TYPE_TINKOFF","status":"ACCOUNT_STATUS_OPEN","accessLevel":"ACCOUNT_ACCESS_LEVEL_READ_ONLY"},{"id":"other-iis"`, 1)
	roster := CapabilityRoster{ExpectedOpenIDs: []string{"account-a", "account-b", "account-d"}, ExpectedClosedIDs: []string{"account-c"}}
	a, requests := historyFakeWithRoster(t, rosterRaw, func(account, cursor, _ string) (string, int) {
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
	capture, err := a.CollectHistory(context.Background(), roster)
	if !errors.Is(err, ErrReadOnlyUnsafe) || capture.Summary().State != "" || *requests != maxHistoryPages {
		t.Fatalf("128-page boundary published partial capture: %+v requests=%d err=%v", capture.Summary(), *requests, err)
	}
}
