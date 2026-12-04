package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/connectors/tinvest"
)

func capturedBookForQuote(t *testing.T) tinvest.BondMarketSnapshot {
	t.Helper()
	now := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "" {
			t.Error("unsafe book fixture request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode fixture request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var response string
		switch {
		case strings.HasSuffix(r.URL.Path, "/Bonds"):
			if body["instrumentStatus"] == "INSTRUMENT_STATUS_BASE" {
				response = `{"instruments":[{"uid":"invented-bond-1"}]}`
			} else {
				response = `{"instruments":[{"uid":"invented-bond-1"}]}`
			}
		case strings.HasSuffix(r.URL.Path, "/BondBy"):
			response = `{"instrument":{"uid":"invented-bond-1","figi":"INVENTEDFIGI","isin":"RU000INVENTED","ticker":"SYN","classCode":"TQOB","lot":1,"currency":"RUB","nominal":{"currency":"RUB","units":"1000","nano":0},"initialNominal":{"currency":"RUB","units":"1000","nano":0},"aciValue":{"currency":"RUB","units":"12","nano":340000000},"maturityDate":"2027-10-01T00:00:00Z","amortizationFlag":false,"floatingCouponFlag":false,"perpetualFlag":false,"forQualInvestorFlag":false,"apiTradeAvailableFlag":true,"buyAvailableFlag":true,"sellAvailableFlag":true,"requiredTests":[],"tradingStatus":"SECURITY_TRADING_STATUS_NORMAL_TRADING"}}`
		case strings.HasSuffix(r.URL.Path, "/GetBondCoupons"):
			response = `{"events":[{"figi":"INVENTEDFIGI","couponNumber":"1","couponDate":"2027-04-01T00:00:00Z","couponType":"COUPON_TYPE_CONSTANT","payOneBond":{"currency":"RUB","units":"40","nano":0},"couponStartDate":"2026-10-01T00:00:00Z","couponEndDate":"2027-04-01T00:00:00Z"}]}`
		case strings.HasSuffix(r.URL.Path, "/GetBondEvents"):
			response = `{"events":[{"instrumentId":"invented-bond-1","eventNumber":1,"eventDate":"2027-04-01T00:00:00Z","eventType":"EVENT_TYPE_CPN","payDate":"2027-04-01T00:00:00Z","payOneBond":{"currency":"RUB","units":"40","nano":0},"operationType":"CP"}]}`
		case strings.HasSuffix(r.URL.Path, "/GetAccruedInterests"):
			response = `{"accruedInterests":[{"date":"2026-10-29T00:00:00Z","value":{"units":"12","nano":340000000},"nominal":{"units":"1000","nano":0}}]}`
		case strings.HasSuffix(r.URL.Path, "/GetOrderBook"):
			response = `{"instrumentUid":"invented-bond-1","depth":10,"orderbookTs":"2026-10-29T11:59:00Z","priceCurrency":"RUB","bids":[{"price":{"units":"99","nano":0},"quantity":"3"}],"asks":[{"price":{"units":"99","nano":500000000},"quantity":"5"}]}`
		case strings.HasSuffix(r.URL.Path, "/GetTradingStatus"):
			response = `{"instrumentUid":"invented-bond-1","tradingStatus":"SECURITY_TRADING_STATUS_NORMAL_TRADING","apiTradeAvailableFlag":true,"limitOrderAvailableFlag":true}`
		default:
			t.Errorf("unexpected fixture path: %s", r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(response))
	}))
	t.Cleanup(server.Close)
	p, err := tinvest.NewOfflineProbe(server.URL, true, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	s, err := p.CollectBondMarket(context.Background(), "invented-bond-1", now, now.Add(-24*time.Hour), time.Date(2027, 12, 31, 0, 0, 0, 0, time.UTC), 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCapturedBookQuoteRetainsRetrievalTime(t *testing.T) {
	s := capturedBookForQuote(t)
	q, err := ProjectTInvestBookQuote(s, s.AsOf)
	if err != nil {
		t.Fatal(err)
	}
	if q.InstrumentUID != "invented-bond-1" || q.ISIN != "RU000INVENTED" || q.BidKopecks != 100234 || q.AskKopecks != 100734 || q.BidDepthLots != 3 || q.AskDepthLots != 5 || q.ExchangeAt != s.Book.ExchangeAt || !q.RetrievedAt.Equal(s.Book.Lineage.RetrievedAt) || q.SourceRef == "" {
		t.Fatalf("wrong captured quote: %+v", q)
	}
	if _, err := ProjectTInvestBookQuote(s, s.AsOf.Add(-time.Minute)); err == nil {
		t.Fatal("quote projected before capture")
	}
	s.Indicative.Ask.DirtyKopecks++
	if _, err := ProjectTInvestBookQuote(s, s.AsOf); err == nil {
		t.Fatal("mutated indicative quote passed raw readback")
	}
}
