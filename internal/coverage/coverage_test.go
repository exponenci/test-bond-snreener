package coverage

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestSyntheticCoverage(t *testing.T) {
	a, err := RunSynthetic(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b, err := RunSynthetic(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if a.ManifestSHA256 != b.ManifestSHA256 || a.ManifestSHA256 == "" || a.State != "COVERAGE_UNKNOWN" || !a.BoundedCollectionComplete || a.AllOwnerAccountsKnown || a.OwnerEligibilityKnown || a.DecisionReady {
		t.Fatalf("unsafe coverage state: %+v", a)
	}
	if a.AccountCount != 3 || a.AccountSourceCount != 10 || a.OperationPageCount != 5 || a.OperationCount != 7 || a.RepeatedMutableIDCount != 1 || a.ConflictingMutableIDCount != 1 || a.CancelledOperationCount != 1 || a.ProgressOperationCount != 1 || a.CashCurrencyCount != 3 || a.BaseBondCount != 2 || a.AllBondCount != 3 || a.DetailedBondCount != 1 || a.RawPageCount != 20 || a.Attempts != 1 {
		t.Fatalf("unexpected bounded fixture counts: %+v", a)
	}
	if a.PublicationQuality != "UNKNOWN_RETRIEVAL_ONLY" || a.PositionQuantityUnit != "PIECES" || a.OrderQuantityUnit != "LOTS" || a.CashUnit != "SOURCE_CURRENCY_INTEGER_KOPECKS" {
		t.Fatal("unit or temporal quality lost")
	}
	encoded, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"synthetic-account-a", "synthetic-account-b", "synthetic-account-c", "pending-", "mutable-", "SYNFIGI", "SYNTHETIC1"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("summary leaked %s", secret)
		}
	}
	if !strings.Contains(string(encoded), "SAME_MUTABLE_ID_CONFLICT_UNRESOLVED") || !strings.Contains(string(encoded), "NO_CHECKPOINT_RESUME_FULL_CYCLE_RESTART_ONLY") || !strings.Contains(string(encoded), "OPEN_ACCOUNT_ROSTER_ONLY_CLOSED_HISTORY_UNKNOWN") {
		t.Fatal("missing correction/checkpoint gap")
	}
}

func TestRateLimitRestartsWholeCycleAndFailsClosed(t *testing.T) {
	count := 0
	s, err := runFixture(context.Background(), func(path, _, _ string, _ map[string]any) (string, int, bool) {
		if strings.HasSuffix(path, "/GetAccounts") {
			count++
			if count == 1 {
				return `{}`, 429, true
			}
		}
		return "", 0, false
	}, func() time.Time { return fixtureAsOf })
	if err != nil || s.Attempts != 2 || count != 2 {
		t.Fatalf("retry=%d count=%d err=%v", s.Attempts, count, err)
	}
	_, err = runFixture(context.Background(), func(path, _, _ string, _ map[string]any) (string, int, bool) {
		if strings.HasSuffix(path, "/GetAccounts") {
			return `{}`, 429, true
		}
		return "", 0, false
	}, func() time.Time { return fixtureAsOf })
	if !errors.Is(err, ErrIncomplete) || !strings.Contains(err.Error(), "RATE_LIMITED") {
		t.Fatalf("rate limit not explicit: %v", err)
	}
}

func TestIncompleteAndTemporalFailures(t *testing.T) {
	cases := []struct {
		name     string
		override responseOverride
		clock    func() time.Time
	}{
		{"missing-account", func(path, _, _ string, _ map[string]any) (string, int, bool) {
			if strings.HasSuffix(path, "/GetAccounts") {
				return `{"accounts":[{"id":"synthetic-account-a","type":"ACCOUNT_TYPE_TINKOFF","status":"ACCOUNT_STATUS_OPEN","accessLevel":"ACCOUNT_ACCESS_LEVEL_READ_ONLY"}]}`, 200, true
			}
			return "", 0, false
		}, func() time.Time { return fixtureAsOf }},
		{"missing-default", func(path, account, _ string, _ map[string]any) (string, int, bool) {
			if account == "synthetic-account-a" && strings.HasSuffix(path, "/GetPositions") {
				return `{"accountId":"synthetic-account-a","money":[],"blocked":[],"securities":[]}`, 200, true
			}
			return "", 0, false
		}, func() time.Time { return fixtureAsOf }},
		{"oversize", func(path, _, _ string, _ map[string]any) (string, int, bool) {
			if strings.HasSuffix(path, "/GetAccounts") {
				return strings.Repeat("x", (4<<20)+1), 200, true
			}
			return "", 0, false
		}, func() time.Time { return fixtureAsOf }},
		{"duplicate-cursor", func(path, account, cursor string, _ map[string]any) (string, int, bool) {
			if account == "synthetic-account-a" && strings.HasSuffix(path, "/GetOperationsByCursor") && cursor == "page-2-synthetic-account-a" {
				return `{"hasNext":true,"nextCursor":"page-2-synthetic-account-a","items":[]}`, 200, true
			}
			return "", 0, false
		}, func() time.Time { return fixtureAsOf }},
		{"unsupported-position", func(path, account, _ string, _ map[string]any) (string, int, bool) {
			if account == "synthetic-account-b" && strings.HasSuffix(path, "/GetPositions") {
				return `{"accountId":"synthetic-account-b","limitsLoadingInProgress":false,"money":[],"blocked":[],"securities":[],"futures":[{"instrumentUid":"unsupported"}]}`, 200, true
			}
			return "", 0, false
		}, func() time.Time { return fixtureAsOf }},
		{"missing-inventory", func(path, _, _ string, request map[string]any) (string, int, bool) {
			if strings.HasSuffix(path, "/Bonds") && request["instrumentStatus"] == "INSTRUMENT_STATUS_ALL" {
				return `{"instruments":[]}`, 200, true
			}
			return "", 0, false
		}, func() time.Time { return fixtureAsOf }},
		{"future-retrieval", nil, func() time.Time { return fixtureAsOf.Add(time.Minute) }},
		{"stale-retrieval", nil, func() time.Time { return fixtureAsOf.Add(-3 * time.Minute) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := runFixture(context.Background(), tc.override, tc.clock); !errors.Is(err, ErrIncomplete) {
				t.Fatalf("unsafe fixture accepted: %v", err)
			}
		})
	}
}
