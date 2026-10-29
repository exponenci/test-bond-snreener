package tinvest

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

var bondNow = time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
var bondFrom = time.Date(2026, 10, 28, 0, 0, 0, 0, time.UTC)
var bondTo = time.Date(2027, 12, 31, 0, 0, 0, 0, time.UTC)

func bondResponse(path string, body map[string]any) (string, int) {
	switch path {
	case bondsPath:
		if body["instrumentStatus"] == "INSTRUMENT_STATUS_BASE" {
			return `{"instruments":[{"uid":"synthetic-bond-1"}]}`, 200
		}
		if body["instrumentStatus"] == "INSTRUMENT_STATUS_ALL" {
			return `{"instruments":[{"uid":"synthetic-bond-1"},{"uid":"synthetic-qualified-2"}]}`, 200
		}
	case bondByPath:
		return `{"instrument":{"uid":"synthetic-bond-1","figi":"SYNFIGI1","isin":"SYNTHETIC1","ticker":"SYN","classCode":"TQOB","lot":2,"currency":"RUB","nominal":{"currency":"RUB","units":"1000","nano":0},"initialNominal":{"currency":"RUB","units":"1000","nano":0},"aciValue":{"currency":"RUB","units":"12","nano":340000000},"maturityDate":"2027-10-01T00:00:00Z","amortizationFlag":false,"floatingCouponFlag":false,"perpetualFlag":false,"forQualInvestorFlag":false,"apiTradeAvailableFlag":true,"buyAvailableFlag":true,"sellAvailableFlag":true,"requiredTests":[],"tradingStatus":"SECURITY_TRADING_STATUS_NORMAL_TRADING"}}`, 200
	case couponsPath:
		return `{"events":[{"figi":"SYNFIGI1","couponNumber":"1","couponDate":"2027-04-01T00:00:00Z","couponType":"COUPON_TYPE_CONSTANT","payOneBond":{"currency":"RUB","units":"40","nano":0},"couponStartDate":"2026-10-01T00:00:00Z","couponEndDate":"2027-04-01T00:00:00Z"}]}`, 200
	case eventsPath:
		return `{"events":[{"instrumentId":"synthetic-bond-1","eventNumber":1,"eventDate":"2027-04-01T00:00:00Z","eventType":"EVENT_TYPE_CPN","payDate":"2027-04-01T00:00:00Z","payOneBond":{"currency":"RUB","units":"40","nano":0},"operationType":"CP"}]}`, 200
	case accruedPath:
		return `{"accruedInterests":[{"date":"2026-10-29T00:00:00Z","value":{"units":"12","nano":340000000},"nominal":{"units":"1000","nano":0}}]}`, 200
	case bookPath:
		return `{"instrumentUid":"synthetic-bond-1","depth":10,"orderbookTs":"2026-10-29T11:59:00Z","priceCurrency":"RUB","bids":[{"price":{"units":"99","nano":0},"quantity":"3"}],"asks":[{"price":{"units":"99","nano":500000000},"quantity":"5"}]}`, 200
	case tradingPath:
		return `{"instrumentUid":"synthetic-bond-1","tradingStatus":"SECURITY_TRADING_STATUS_NORMAL_TRADING","apiTradeAvailableFlag":true,"limitOrderAvailableFlag":true}`, 200
	}
	return `{}`, 400
}

func bondProbe(t *testing.T, override func(string, map[string]any) (string, int)) (*Probe, *httptest.Server) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "" || !strings.HasPrefix(r.URL.Path, "/rest/") {
			t.Errorf("unsafe request")
			w.WriteHeader(400)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("request JSON: %v", err)
			w.WriteHeader(400)
			return
		}
		response, status := bondResponse(r.URL.Path, body)
		if override != nil {
			response, status = override(r.URL.Path, body)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(response))
	}))
	probe, err := NewOfflineProbe(server.URL, true, func() time.Time { return bondNow })
	if err != nil {
		t.Fatal(err)
	}
	return probe, server
}

func runBond(t *testing.T, override func(string, map[string]any) (string, int)) (BondMarketSnapshot, error) {
	t.Helper()
	p, server := bondProbe(t, override)
	defer server.Close()
	return p.CollectBondMarket(context.Background(), "synthetic-bond-1", bondNow, bondFrom, bondTo, 5*time.Minute)
}

func TestBondMarketSyntheticContract(t *testing.T) {
	s, err := runBond(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.DecisionReady || s.SchemaVersion != 1 || !s.InBase || !s.InAll || s.BaseCount != 1 || s.AllCount != 2 || len(s.RawPages) != 8 || s.Bond.Lot != 2 || len(s.Gaps) == 0 {
		t.Fatal("incorrect partial bond snapshot")
	}
	for _, code := range []string{"ONE_SELECTED_UID_NOT_FULL_UNIVERSE", "NO_LIVE_PROVIDER_VERIFICATION", "NO_OWNER_ACCOUNT_ELIGIBILITY", "NO_SYNCHRONIZED_ACI_AND_ORDERBOOK"} {
		if !contains(s.Gaps, code) {
			t.Fatalf("missing baseline gap %s", code)
		}
	}
	if s.Indicative == nil || s.Indicative.Bid.CleanKopecks != 99000 || s.Indicative.Ask.CleanKopecks != 99500 || s.Indicative.Bid.DirtyKopecks != 100234 || s.Indicative.Ask.DirtyKopecks != 100734 || s.Indicative.Bid.DepthLots != 3 {
		t.Fatalf("incorrect exact price: %+v", s.Indicative)
	}
	if len(s.Coupons) != 1 || len(s.Events) != 1 || len(s.Accrued) != 1 || s.Events[0].RealPayDate != nil || s.Coupons[0].Lineage.PublishedAt != nil || s.Book.Lineage.EffectiveAt == nil || s.Trading.Lineage.TimeQuality != "RETRIEVED_ONLY" {
		t.Fatal("invented payment/publication time")
	}
	for _, p := range s.RawPages {
		if digest(p.RawCopy()) != p.ResponseSHA256 || p.RetrievedAt != bondNow {
			t.Fatal("raw page lineage mismatch")
		}
	}
}

func TestExactBondQuoteArithmetic(t *testing.T) {
	for _, tc := range []struct {
		percent, nominal, want int64
		ok                     bool
	}{
		{99_500_000_000, 100_000, 99_500, true},
		{100_000_000_000, 100_000, 100_000, true},
		{99_000_000_001, 100_000, 0, false},
		{0, 100_000, 0, false}, {-1, 100_000, 0, false},
		{99_500_000_000, 0, 0, false},
	} {
		got, err := exactCleanKopecks(tc.percent, tc.nominal)
		if (err == nil) != tc.ok || (tc.ok && got != tc.want) {
			t.Fatalf("%+v got=%d err=%v", tc, got, err)
		}
	}
}

func TestBondMarketUnpricedCases(t *testing.T) {
	base := func(path string, body map[string]any) (string, int) { return bondResponse(path, body) }
	cases := map[string]func(string, map[string]any) (string, int){
		"missing nominal": func(path string, b map[string]any) (string, int) {
			if path == bondByPath {
				r, _ := base(path, b)
				return strings.Replace(r, `"nominal":{"currency":"RUB","units":"1000","nano":0},`, "", 1), 200
			}
			return base(path, b)
		},
		"missing accrued": func(path string, b map[string]any) (string, int) {
			if path == bondByPath {
				r, _ := base(path, b)
				return strings.Replace(r, `"aciValue":{"currency":"RUB","units":"12","nano":340000000},`, "", 1), 200
			}
			return base(path, b)
		},
		"stale accrued observation": func(path string, b map[string]any) (string, int) {
			if path == accruedPath {
				r, _ := base(path, b)
				return strings.Replace(r, "2026-10-29T00:00:00Z", "2026-10-28T00:00:00Z", 1), 200
			}
			return base(path, b)
		},
		"conflicting accrued observation": func(path string, b map[string]any) (string, int) {
			if path == accruedPath {
				r, _ := base(path, b)
				return strings.Replace(r, `"units":"12"`, `"units":"13"`, 1), 200
			}
			return base(path, b)
		},
		"stale book": func(path string, b map[string]any) (string, int) {
			if path == bookPath {
				r, _ := base(path, b)
				return strings.Replace(r, "2026-10-29T11:59:00Z", "2026-10-29T10:00:00Z", 1), 200
			}
			return base(path, b)
		},
		"missing ask": func(path string, b map[string]any) (string, int) {
			if path == bookPath {
				r, _ := base(path, b)
				start := strings.Index(r, `"asks":[`)
				return r[:start] + `"asks":[]}`, 200
			}
			return base(path, b)
		},
		"fractional kopeck": func(path string, b map[string]any) (string, int) {
			if path == bookPath {
				r, _ := base(path, b)
				return strings.Replace(r, `"units":"99","nano":0`, `"units":"99","nano":1`, 1), 200
			}
			return base(path, b)
		},
		"non RUB without FX": func(path string, b map[string]any) (string, int) {
			r, status := base(path, b)
			if path == bondByPath || path == bookPath {
				r = strings.ReplaceAll(r, `"RUB"`, `"USD"`)
			}
			return r, status
		},
		"amortizing": func(path string, b map[string]any) (string, int) {
			if path == bondByPath {
				r, _ := base(path, b)
				return strings.Replace(r, `"amortizationFlag":false`, `"amortizationFlag":true`, 1), 200
			}
			return base(path, b)
		},
		"offer": func(path string, b map[string]any) (string, int) {
			if path == bondByPath {
				r, _ := base(path, b)
				return strings.Replace(r, `"maturityDate":`, `"callDate":"2027-06-01T00:00:00Z","maturityDate":`, 1), 200
			}
			return base(path, b)
		},
		"partial redemption event": func(path string, b map[string]any) (string, int) {
			if path == eventsPath {
				return `{"events":[{"instrumentId":"synthetic-bond-1","eventNumber":2,"eventDate":"2027-06-01T00:00:00Z","eventType":"EVENT_TYPE_MTY","operationType":"CA"}]}`, 200
			}
			return base(path, b)
		},
		"technical default without date": func(path string, b map[string]any) (string, int) {
			if path == eventsPath {
				r, _ := base(path, b)
				return strings.Replace(r, `"operationType":"CP"`, `"operationType":"CP","execution":"TD"`, 1), 200
			}
			return base(path, b)
		},
		"unknown execution without date": func(path string, b map[string]any) (string, int) {
			if path == eventsPath {
				r, _ := base(path, b)
				return strings.Replace(r, `"operationType":"CP"`, `"operationType":"CP","execution":"UNKNOWN"`, 1), 200
			}
			return base(path, b)
		},
	}
	expected := map[string]string{
		"missing nominal":                 "UNSUPPORTED_OR_UNVERIFIED_BOND_TERMS",
		"missing accrued":                 "MISSING_OR_INCONSISTENT_NOMINAL_ACCRUED_CURRENCY",
		"stale accrued observation":       "MISSING_OR_STALE_ACCRUAL_OBSERVATION",
		"conflicting accrued observation": "MISSING_OR_STALE_ACCRUAL_OBSERVATION",
		"stale book":                      "STALE_OR_FUTURE_ORDERBOOK",
		"missing ask":                     "MISSING_BID_OR_ASK_DEPTH",
		"fractional kopeck":               "FRACTIONAL_OR_OVERFLOWING_CASH_PRICE",
		"non RUB without FX":              "NON_RUB_WITHOUT_FX",
		"amortizing":                      "UNSUPPORTED_OR_UNVERIFIED_BOND_TERMS",
		"offer":                           "UNSUPPORTED_OR_UNVERIFIED_BOND_TERMS",
		"partial redemption event":        "UNVERIFIED_OFFER_OR_AMORTIZATION",
		"technical default without date":  "ADVERSE_OR_UNKNOWN_BOND_EXECUTION",
		"unknown execution without date":  "ADVERSE_OR_UNKNOWN_BOND_EXECUTION",
	}
	for name, override := range cases {
		t.Run(name, func(t *testing.T) {
			s, err := runBond(t, override)
			if err != nil || s.Indicative != nil || !contains(s.Gaps, expected[name]) {
				t.Fatalf("expected %s with no indicative price, gaps=%v err=%v", expected[name], s.Gaps, err)
			}
		})
	}
}

func TestBondMarketCoverageIsNotOwnerEligibility(t *testing.T) {
	base := func(path string, body map[string]any) (string, int) { return bondResponse(path, body) }
	outsideBase := func(path string, body map[string]any) (string, int) {
		if path == bondsPath && body["instrumentStatus"] == "INSTRUMENT_STATUS_BASE" {
			return `{"instruments":[]}`, 200
		}
		return base(path, body)
	}
	s, err := runBond(t, outsideBase)
	if err != nil || s.InBase || !s.InAll || s.DecisionReady || s.Indicative != nil || !contains(s.Gaps, "SELECTED_BOND_OUTSIDE_BASE") || !contains(s.Gaps, "UNSUPPORTED_OR_UNVERIFIED_BOND_TERMS") {
		t.Fatalf("outside-BASE bond incorrectly eligible: gaps=%v err=%v", s.Gaps, err)
	}
	qualified := func(path string, body map[string]any) (string, int) {
		r, status := base(path, body)
		if path == bondByPath {
			r = strings.Replace(r, `"forQualInvestorFlag":false`, `"forQualInvestorFlag":true`, 1)
			r = strings.Replace(r, `"requiredTests":[]`, `"requiredTests":["SYNTHETIC_TEST"]`, 1)
		}
		return r, status
	}
	s, err = runBond(t, qualified)
	if err != nil || s.DecisionReady || !contains(s.Gaps, "QUALIFIED_OR_TEST_RESTRICTED") || s.Bond.QualifiedOnly == nil || !*s.Bond.QualifiedOnly {
		t.Fatalf("qualified fixture lost restriction: gaps=%v err=%v", s.Gaps, err)
	}
}

func TestBondMarketExecutionCodeBlocksIndicative(t *testing.T) {
	for _, execution := range []string{"D", "TD", "T", "S", "ED", "ET", "ES", "UNKNOWN"} {
		t.Run(execution, func(t *testing.T) {
			s, err := runBond(t, func(path string, body map[string]any) (string, int) {
				r, status := bondResponse(path, body)
				if path == eventsPath {
					r = strings.Replace(r, `"operationType":"CP"`, `"operationType":"CP","execution":"`+execution+`"`, 1)
				}
				return r, status
			})
			if err != nil || s.Indicative != nil || !contains(s.Gaps, "ADVERSE_OR_UNKNOWN_BOND_EXECUTION") || s.Events[0].DefaultDate != nil {
				t.Fatalf("execution %s did not block indicative: gaps=%v err=%v", execution, s.Gaps, err)
			}
		})
	}
}

func TestBondMarketFailsClosed(t *testing.T) {
	base := func(path string, body map[string]any) (string, int) { return bondResponse(path, body) }
	cases := map[string]func(string, map[string]any) (string, int){
		"mismatched UID": func(path string, b map[string]any) (string, int) {
			if path == bondByPath {
				r, _ := base(path, b)
				return strings.Replace(r, `"uid":"synthetic-bond-1"`, `"uid":"other"`, 1), 200
			}
			return base(path, b)
		},
		"coupon FIGI mismatch": func(path string, b map[string]any) (string, int) {
			if path == couponsPath {
				r, _ := base(path, b)
				return strings.Replace(r, "SYNFIGI1", "other", 1), 200
			}
			return base(path, b)
		},
		"malformed pagination claim": func(path string, b map[string]any) (string, int) {
			if path == bondsPath {
				return `{"instruments":[{"uid":"synthetic-bond-1"}],"hasNext":true,"nextCursor":"x"}`, 200
			}
			return base(path, b)
		},
		"negative quote": func(path string, b map[string]any) (string, int) {
			if path == bookPath {
				r, _ := base(path, b)
				return strings.Replace(r, `"units":"99","nano":0`, `"units":"-99","nano":0`, 1), 200
			}
			return base(path, b)
		},
		"unsorted bid levels": func(path string, b map[string]any) (string, int) {
			if path == bookPath {
				r, _ := base(path, b)
				return strings.Replace(r, `"bids":[{"price":{"units":"99","nano":0},"quantity":"3"}]`, `"bids":[{"price":{"units":"99","nano":0},"quantity":"3"},{"price":{"units":"100","nano":0},"quantity":"1"}]`, 1), 200
			}
			return base(path, b)
		},
		"response depth mismatch": func(path string, b map[string]any) (string, int) {
			if path == bookPath {
				r, _ := base(path, b)
				return strings.Replace(r, `"depth":10`, `"depth":1`, 1), 200
			}
			return base(path, b)
		},
		"rate limited": func(path string, b map[string]any) (string, int) {
			if path == bookPath {
				return `{}`, 429
			}
			return base(path, b)
		},
		"malformed JSON": func(path string, b map[string]any) (string, int) {
			if path == accruedPath {
				return `{`, 200
			}
			return base(path, b)
		},
	}
	for name, override := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := runBond(t, override)
			if err == nil {
				t.Fatal("unsafe fixture accepted")
			}
			if name == "rate limited" && !errors.Is(err, ErrRateLimited) {
				t.Fatal(err)
			}
		})
	}
}

func TestBondMarketRequestAndRange(t *testing.T) {
	p, server := bondProbe(t, nil)
	defer server.Close()
	for _, tc := range []struct {
		uid      string
		from, to time.Time
	}{{"", bondFrom, bondTo}, {"synthetic-bond-1", bondNow.Add(time.Hour), bondTo}, {"synthetic-bond-1", bondFrom, bondFrom}} {
		if _, err := p.CollectBondMarket(context.Background(), tc.uid, bondNow, tc.from, tc.to, time.Minute); !errors.Is(err, ErrUnsafeData) {
			t.Fatal("invalid range accepted")
		}
	}
	if _, err := p.CollectBondMarket(context.Background(), "synthetic-bond-1", bondNow.Add(-time.Hour), bondFrom, bondTo, time.Minute); err == nil {
		t.Fatal("future retrieval accepted")
	}
}
