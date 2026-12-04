package tinvest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

var minuteFrom = time.Date(2026, 11, 2, 11, 0, 0, 0, time.UTC)
var minuteTo = minuteFrom.Add(time.Hour)
var minuteNow = minuteTo.Add(time.Minute)

const goodMinuteResponse = `{"priceCurrency":"rub","candles":[{"time":"2026-11-02T11:58:00Z","open":{"units":"99","nano":0},"high":{"units":"101","nano":0},"low":{"units":"98","nano":0},"close":{"units":"100","nano":0},"volume":"12","isComplete":true,"candleSourceType":"CANDLE_SOURCE_EXCHANGE"}]}`

func minuteProbe(t *testing.T, response string) (*Probe, *httptest.Server) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != candlesPath || r.Method != http.MethodPost || r.Header.Get("Authorization") != "" {
			t.Errorf("unsafe candle request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var req struct {
			InstrumentID, Interval, Source string
			Limit                          int
			From, To                       string
		}
		var raw map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
			t.Errorf("decode request: %v", err)
		}
		_ = json.Unmarshal(raw["instrumentId"], &req.InstrumentID)
		_ = json.Unmarshal(raw["interval"], &req.Interval)
		_ = json.Unmarshal(raw["candleSourceType"], &req.Source)
		_ = json.Unmarshal(raw["limit"], &req.Limit)
		_ = json.Unmarshal(raw["from"], &req.From)
		_ = json.Unmarshal(raw["to"], &req.To)
		if req.InstrumentID != "invented-uid" || req.Interval != "CANDLE_INTERVAL_1_MIN" || req.Source != "CANDLE_SOURCE_EXCHANGE" || req.Limit != 2400 || req.From != minuteFrom.Format(time.RFC3339Nano) || req.To != minuteTo.Format(time.RFC3339Nano) {
			t.Errorf("wrong bounded candle request: %+v", req)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(response))
	}))
	p, err := NewOfflineProbe(server.URL, true, func() time.Time { return minuteNow })
	if err != nil {
		t.Fatal(err)
	}
	return p, server
}

func TestMinuteCandleOfflineContract(t *testing.T) {
	p, server := minuteProbe(t, goodMinuteResponse)
	defer server.Close()
	s, err := p.CollectMinuteCandles(context.Background(), "invented-uid", minuteFrom, minuteTo)
	if err != nil {
		t.Fatal(err)
	}
	if s.DecisionReady || s.Version != MinuteCandleContractVersion || len(s.Candles) != 1 || s.Candles[0].HighPercentNanos != 101_000_000_000 || s.Candles[0].ClosePercentNanos != 100_000_000_000 || s.Candles[0].VolumeLots != 12 || !s.Candles[0].ExchangeComplete || !s.Candles[0].EndAt.Equal(minuteFrom.Add(59*time.Minute)) || len(s.Gaps) == 0 || s.Candles[0].Lineage.PublishedAt != nil || digest(s.RawPage.RawCopy()) != s.RawPage.ResponseSHA256 {
		t.Fatalf("bad candle contract: %+v", s)
	}
	if err := s.Verify(); err != nil {
		t.Fatalf("valid raw readback failed: %v", err)
	}
	s.Candles[0].HighPercentNanos++
	if err := s.Verify(); err == nil {
		t.Fatal("mutated decoded high passed raw readback")
	}
}

func TestMinuteCandleRejectsUnsafeResponses(t *testing.T) {
	tests := []struct{ name, response string }{
		{"incomplete", `{"priceCurrency":"rub","candles":[{"time":"2026-11-02T11:58:00Z","open":{"units":"99","nano":0},"high":{"units":"101","nano":0},"low":{"units":"98","nano":0},"close":{"units":"100","nano":0},"volume":"12","isComplete":false,"candleSourceType":"CANDLE_SOURCE_EXCHANGE"}]}`},
		{"mixed source", `{"priceCurrency":"rub","candles":[{"time":"2026-11-02T11:58:00Z","open":{"units":"99","nano":0},"high":{"units":"101","nano":0},"low":{"units":"98","nano":0},"close":{"units":"100","nano":0},"volume":"12","isComplete":true,"candleSourceType":"CANDLE_SOURCE_UNSPECIFIED"}]}`},
		{"wrong currency", `{"priceCurrency":"usd","candles":[]}`},
		{"missing candles", `{"priceCurrency":"rub"}`},
		{"future candle", `{"priceCurrency":"rub","candles":[{"time":"2026-11-02T12:00:00Z","open":{"units":"99","nano":0},"high":{"units":"101","nano":0},"low":{"units":"98","nano":0},"close":{"units":"100","nano":0},"volume":"12","isComplete":true,"candleSourceType":"CANDLE_SOURCE_EXCHANGE"}]}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p, server := minuteProbe(t, tc.response)
			defer server.Close()
			if _, err := p.CollectMinuteCandles(context.Background(), "invented-uid", minuteFrom, minuteTo); err == nil {
				t.Fatal("unsafe candle accepted")
			}
		})
	}
}

func TestReadOnlyMinuteCandleFakeTransport(t *testing.T) {
	a, calls := fakeReadOnly(t, func(path, _, _ string, _ map[string]any) (string, int, bool) {
		if path == candlesPath {
			return goodMinuteResponse, http.StatusOK, true
		}
		return "", 0, false
	}, func() time.Time { return minuteNow })
	s, err := a.CollectMinuteCandles(context.Background(), "invented-uid", minuteFrom, minuteTo)
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 || s.Mode != ReadOnlyContractMode || s.DecisionReady || len(s.Candles) != 1 || s.Verify() != nil {
		t.Fatalf("unverified read-only candle contract: %+v", s)
	}
	for _, gap := range s.Gaps {
		if gap == "OFFLINE_FIXTURE_NOT_LIVE_RESPONSE" {
			t.Fatal("live-mode probe retained offline label")
		}
	}
}
