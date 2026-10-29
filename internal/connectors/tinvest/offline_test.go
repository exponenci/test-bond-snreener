package tinvest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

var testNow = time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)

func fixture(t *testing.T, mutate func(path, account, cursor string) (string, int)) (*Probe, *httptest.Server) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "" || !strings.HasPrefix(r.URL.Path, "/rest/") {
			t.Errorf("unsafe request")
			w.WriteHeader(400)
			return
		}
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
			w.WriteHeader(400)
			return
		}
		account, _ := req["accountId"].(string)
		cursor, _ := req["cursor"].(string)
		body, status := mutate(r.URL.Path, account, cursor)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	probe, err := NewOfflineProbe(server.URL, true, func() time.Time { return testNow })
	if err != nil {
		t.Fatal(err)
	}
	return probe, server
}

func baseFixture(path, account, cursor string) (string, int) {
	switch path {
	case accountsPath:
		return `{"accounts":[{"id":"account-a","type":"ACCOUNT_TYPE_TINKOFF","status":"ACCOUNT_STATUS_OPEN","accessLevel":"ACCOUNT_ACCESS_LEVEL_READ_ONLY"},{"id":"account-b","type":"ACCOUNT_TYPE_TINKOFF","status":"ACCOUNT_STATUS_OPEN","accessLevel":"ACCOUNT_ACCESS_LEVEL_READ_ONLY"},{"id":"iis","type":"ACCOUNT_TYPE_TINKOFF_IIS","status":"ACCOUNT_STATUS_OPEN","accessLevel":"ACCOUNT_ACCESS_LEVEL_READ_ONLY"}]}`, 200
	case positionsPath:
		return fmt.Sprintf(`{"accountId":%q,"limitsLoadingInProgress":false,"money":[{"currency":"RUB","units":"100","nano":20000000}],"blocked":[],"securities":[{"instrumentUid":"bond-%s","balance":"2","blocked":"1","instrumentType":"bond","exchangeBlocked":false}]}`, account, account), 200
	case ordersPath:
		return fmt.Sprintf(`{"orders":[{"orderId":"order-%s","instrumentUid":"bond-%s","executionReportStatus":"EXECUTION_REPORT_STATUS_NEW","lotsRequested":"2","lotsExecuted":"1"}]}`, account, account), 200
	case operationsPath:
		if cursor == "" {
			return fmt.Sprintf(`{"hasNext":true,"nextCursor":"cursor-%s","items":[{"brokerAccountId":"%s","id":"op-%s","date":"2026-10-28T10:00:00Z","type":"OPERATION_TYPE_BUY","state":"OPERATION_STATE_EXECUTED","instrumentUid":"bond-%s","payment":{"currency":"RUB","units":"-10","nano":-500000000},"quantity":"2"}]}`, account, account, account, account), 200
		}
		if cursor == "cursor-"+account {
			return fmt.Sprintf(`{"hasNext":false,"items":[{"brokerAccountId":"%s","id":"cancel-%s","date":"2026-10-28T11:00:00Z","type":"OPERATION_TYPE_SELL","state":"OPERATION_STATE_CANCELED"}]}`, account, account), 200
		}
	}
	return `{}`, 400
}

func TestCollectMultiAccountPaginationAndLineage(t *testing.T) {
	probe, server := fixture(t, baseFixture)
	defer server.Close()
	s, err := probe.Collect(context.Background(), testNow, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if s.DecisionReady || len(s.Accounts) != 2 || len(s.RawPages) != 9 || len(s.Gaps) == 0 || !contains(s.Gaps, "NO_HISTORY_COMPLETENESS_PROOF") || !contains(s.Gaps, "NO_COMMISSION_TAX_AND_CORRECTION_NORMALIZATION") {
		t.Fatalf("unexpected partial snapshot: accounts=%d pages=%d gaps=%d", len(s.Accounts), len(s.RawPages), len(s.Gaps))
	}
	for _, a := range s.Accounts {
		if len(a.Operations) != 2 || a.Operations[1].State != "OPERATION_STATE_CANCELED" || a.CashAvailable[0].Kopecks != 10002 || a.Positions[0].AvailablePieces != 2 || a.Positions[0].BlockedPieces != 1 || a.ActiveOrders[0].LotsRequested != 2 || !strings.Contains(a.ActiveOrders[0].ID, a.Account.ID) || a.CashLineage.TimeQuality != "RETRIEVED_ONLY" || a.Operations[0].Lineage.PublishedAt != nil {
			t.Fatalf("bad account %s: %+v", a.Account.ID, a)
		}
		for _, op := range a.Operations {
			if !strings.Contains(op.ID, a.Account.ID) {
				t.Fatal("cross-account operation")
			}
		}
	}
	first := s.RawPages[0]
	raw := first.RawCopy()
	raw[0] = 'x'
	if first.RawCopy()[0] != '{' || digest(first.RawCopy()) != first.ResponseSHA256 {
		t.Fatal("raw page was not copied and hashed")
	}
	if strings.Contains(fmt.Sprintf("%+v", first), "account-a") {
		t.Fatal("raw page formatter disclosed account data")
	}
}

func contains(items []string, value string) bool {
	for _, item := range items {
		if item == value {
			return true
		}
	}
	return false
}

func TestOfflineEndpointGate(t *testing.T) {
	for _, endpoint := range []string{"https://127.0.0.1:443", "http://invest-public-api.tbank.ru:80", "http://localhost:1234", "http://127.0.0.1:1234/rest", "http://127.0.0.1:1234?x=y"} {
		if _, err := NewOfflineProbe(endpoint, true, nil); !errors.Is(err, ErrOfflineOnly) {
			t.Fatalf("accepted %q: %v", endpoint, err)
		}
	}
	if _, err := NewOfflineProbe("http://127.0.0.1:1234", false, nil); !errors.Is(err, ErrOfflineOnly) {
		t.Fatal(err)
	}
}

func TestOfflineRedirectRefused(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://invest-public-api.tbank.ru/rest/", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	probe, err := NewOfflineProbe(server.URL, true, func() time.Time { return testNow })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := probe.Collect(context.Background(), testNow, time.Minute); err == nil {
		t.Fatal("redirect accepted")
	}
}

func TestMoneyExactness(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int64
		fail bool
	}{
		{`{"currency":"RUB","units":"0","nano":10000000}`, 1, false},
		{`{"currency":"USD","units":"-1","nano":-20000000}`, -102, false},
		{`{"currency":"RUB","units":"1","nano":1}`, 0, true},
		{`{"currency":"RUB","units":"9223372036854775807","nano":0}`, 0, true},
		{`{"currency":"RUB","units":"1","nano":-10000000}`, 0, true},
		{`{"currency":"RUB","units":"1"}`, 0, true},
	} {
		got, err := parseMoney([]byte(tc.raw))
		if (err != nil) != tc.fail || (!tc.fail && got.Kopecks != tc.want) {
			t.Fatalf("%s: %+v %v", tc.raw, got, err)
		}
	}
}

func TestCollectFailsClosed(t *testing.T) {
	cases := map[string]func(string, string, string) (string, int){
		"rate limit": func(path, account, cursor string) (string, int) {
			if path == positionsPath {
				return `{}`, 429
			}
			return baseFixture(path, account, cursor)
		},
		"account leak": func(path, account, cursor string) (string, int) {
			if path == positionsPath && account == "account-b" {
				return `{"accountId":"account-a","limitsLoadingInProgress":false,"money":[],"blocked":[],"securities":[]}`, 200
			}
			return baseFixture(path, account, cursor)
		},
		"missing money": func(path, account, cursor string) (string, int) {
			if path == positionsPath {
				return fmt.Sprintf(`{"accountId":%q,"limitsLoadingInProgress":false,"blocked":[],"securities":[]}`, account), 200
			}
			return baseFixture(path, account, cursor)
		},
		"malformed": func(path, account, cursor string) (string, int) {
			if path == ordersPath {
				return `{`, 200
			}
			return baseFixture(path, account, cursor)
		},
		"cursor loop": func(path, account, cursor string) (string, int) {
			if path == operationsPath {
				return `{"hasNext":true,"nextCursor":"loop","items":[]}`, 200
			}
			return baseFixture(path, account, cursor)
		},
		"sub kopeck": func(path, account, cursor string) (string, int) {
			if path == positionsPath {
				return fmt.Sprintf(`{"accountId":%q,"limitsLoadingInProgress":false,"money":[{"currency":"RUB","units":"1","nano":1}],"blocked":[],"securities":[]}`, account), 200
			}
			return baseFixture(path, account, cursor)
		},
		"missing proto default": func(path, account, cursor string) (string, int) {
			if path == positionsPath {
				return fmt.Sprintf(`{"accountId":%q,"limitsLoadingInProgress":false,"money":[{"currency":"RUB","units":"0"}],"blocked":[],"securities":[]}`, account), 200
			}
			return baseFixture(path, account, cursor)
		},
		"missing empty array": func(path, account, cursor string) (string, int) {
			if path == ordersPath {
				return `{}`, 200
			}
			return baseFixture(path, account, cursor)
		},
		"missing blocked flag": func(path, account, cursor string) (string, int) {
			if path == positionsPath {
				return fmt.Sprintf(`{"accountId":%q,"limitsLoadingInProgress":false,"money":[],"blocked":[],"securities":[{"instrumentUid":"b","balance":"1","blocked":"0"}]}`, account), 200
			}
			return baseFixture(path, account, cursor)
		},
		"missing limits flag": func(path, account, cursor string) (string, int) {
			if path == positionsPath {
				return fmt.Sprintf(`{"accountId":%q,"money":[],"blocked":[],"securities":[]}`, account), 200
			}
			return baseFixture(path, account, cursor)
		},
		"operation account leak": func(path, account, cursor string) (string, int) {
			if path == operationsPath && account == "account-b" {
				return `{"hasNext":false,"items":[{"brokerAccountId":"account-a","id":"x","date":"2026-10-28T11:00:00Z","type":"OPERATION_TYPE_BUY","state":"OPERATION_STATE_EXECUTED"}]}`, 200
			}
			return baseFixture(path, account, cursor)
		},
		"unsupported futures": func(path, account, cursor string) (string, int) {
			if path == positionsPath {
				return fmt.Sprintf(`{"accountId":%q,"limitsLoadingInProgress":false,"money":[],"blocked":[],"securities":[],"futures":[{"instrumentUid":"f"}]}`, account), 200
			}
			return baseFixture(path, account, cursor)
		},
		"order account leak": func(path, account, cursor string) (string, int) {
			if path == ordersPath {
				return `{"orders":[{"accountId":"other","orderId":"x","instrumentUid":"i","executionReportStatus":"EXECUTION_REPORT_STATUS_NEW","lotsRequested":"1","lotsExecuted":"0"}]}`, 200
			}
			return baseFixture(path, account, cursor)
		},
		"margin operation": func(path, account, cursor string) (string, int) {
			if path == operationsPath {
				return fmt.Sprintf(`{"hasNext":false,"items":[{"brokerAccountId":%q,"id":"m","date":"2026-10-28T10:00:00Z","type":"OPERATION_TYPE_BUY_MARGIN","state":"OPERATION_STATE_EXECUTED"}]}`, account), 200
			}
			return baseFixture(path, account, cursor)
		},
		"future operation": func(path, account, cursor string) (string, int) {
			if path == operationsPath {
				return fmt.Sprintf(`{"hasNext":false,"items":[{"brokerAccountId":%q,"id":"f","date":"2026-10-30T10:00:00Z","type":"OPERATION_TYPE_BUY","state":"OPERATION_STATE_EXECUTED"}]}`, account), 200
			}
			return baseFixture(path, account, cursor)
		},
	}
	for name, modify := range cases {
		t.Run(name, func(t *testing.T) {
			probe, server := fixture(t, modify)
			defer server.Close()
			if _, err := probe.Collect(context.Background(), testNow, time.Minute); err == nil {
				t.Fatal("unsafe capture accepted")
			}
		})
	}
	probe, server := fixture(t, baseFixture)
	defer server.Close()
	if _, err := probe.Collect(context.Background(), testNow.Add(2*time.Minute), time.Minute); !errors.Is(err, ErrUnsafeData) {
		t.Fatalf("stale snapshot accepted: %v", err)
	}
}
