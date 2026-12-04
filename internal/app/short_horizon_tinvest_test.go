package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/connectors/tinvest"
)

func capturedMinute(t *testing.T) tinvest.MinuteCandleSnapshot {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("nonread request")
			w.WriteHeader(400)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("request JSON: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"priceCurrency":"rub","candles":[{"time":"2026-11-02T11:58:00Z","open":{"units":"99","nano":0},"high":{"units":"101","nano":0},"low":{"units":"98","nano":0},"close":{"units":"100","nano":0},"volume":"12","isComplete":true,"candleSourceType":"CANDLE_SOURCE_EXCHANGE"}]}`))
	}))
	t.Cleanup(server.Close)
	captured := time.Date(2026, 11, 2, 12, 1, 0, 0, time.UTC)
	p, err := tinvest.NewOfflineProbe(server.URL, true, func() time.Time { return captured })
	if err != nil {
		t.Fatal(err)
	}
	s, err := p.CollectMinuteCandles(context.Background(), "invented-uid", captured.Add(-time.Hour-time.Minute), captured.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestTInvestMinuteDirtyProjection(t *testing.T) {
	s := capturedMinute(t)
	asOf := time.Date(2026, 11, 2, 12, 3, 0, 0, time.UTC)
	basis := []DatedBondPriceBasis{{MarketDate: "2026-11-02", NominalKopecks: 100000, AccruedKopecks: 1234, EffectiveAt: time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC), PublishedAt: time.Date(2026, 11, 2, 11, 0, 0, 0, time.UTC), RetrievedAt: time.Date(2026, 11, 2, 11, 1, 0, 0, time.UTC), SourceRef: "invented-basis"}}
	sessions := []SessionCloseEvidence{{MarketDate: "2026-11-02", OpenAt: time.Date(2026, 11, 2, 11, 0, 0, 0, time.UTC), EndAt: time.Date(2026, 11, 2, 11, 59, 0, 0, time.UTC), PublishedAt: time.Date(2026, 11, 2, 12, 2, 0, 0, time.UTC), RetrievedAt: time.Date(2026, 11, 2, 12, 2, 0, 0, time.UTC), SourceRef: "invented-session", TradeCoverageComplete: true}}
	bars, err := ProjectTInvestMinuteBars(s, basis, sessions, asOf)
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 1 || bars[0].CloseKopecks != 101234 || bars[0].HighKopecks != 102234 || !bars[0].BarComplete || !bars[0].SessionComplete || !bars[0].PublishedAt.IsZero() || !bars[0].RetrievedAt.Equal(sessions[0].RetrievedAt) || bars[0].VolumeLots != 12 {
		t.Fatalf("wrong dirty projection: %+v", bars)
	}
	bars, err = ProjectTInvestMinuteBars(s, basis, nil, asOf)
	if err != nil {
		t.Fatal(err)
	}
	if bars[0].SessionComplete {
		t.Fatal("provider candle completeness became session completion")
	}
	sessions[0].EndAt = time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	bars, err = ProjectTInvestMinuteBars(s, basis, sessions, asOf)
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 2 || bars[0].SessionComplete || !bars[1].SessionComplete || bars[1].VolumeLots != 0 || bars[1].HighKopecks != bars[1].CloseKopecks || bars[1].CloseKopecks != bars[0].CloseKopecks || !bars[1].StartAt.Equal(bars[0].At) || !bars[1].At.Equal(sessions[0].EndAt) || !bars[1].RetrievedAt.Equal(sessions[0].RetrievedAt) {
		t.Fatalf("missing conservative zero-trade tail: %+v", bars)
	}
	sessions[0].TradeCoverageComplete = false
	bars, err = ProjectTInvestMinuteBars(s, basis, sessions, asOf)
	if err != nil || len(bars) != 1 || bars[0].SessionComplete {
		t.Fatalf("unattested trade coverage closed session: %+v %v", bars, err)
	}
	sessions[0].TradeCoverageComplete = true
	sessions[0].OpenAt = sessions[0].OpenAt.Add(-time.Minute)
	if _, err = ProjectTInvestMinuteBars(s, basis, sessions, asOf); err == nil {
		t.Fatal("partial candle request accepted as full-session coverage")
	}
	sessions[0].OpenAt = sessions[0].OpenAt.Add(time.Minute)
	if _, err = ProjectTInvestMinuteBars(s, nil, sessions, asOf); err == nil {
		t.Fatal("missing historical nominal/ACI accepted")
	}
	s.RawPage.ResponseSHA256 = "tampered"
	if _, err = ProjectTInvestMinuteBars(s, basis, sessions, asOf); err == nil {
		t.Fatal("mutated source hash accepted")
	}
}

func TestConservativePercentPointRounding(t *testing.T) {
	// 99.5% of 100001 kopecks is 99500.995 kopecks.
	up, err := pointsToKopecks(99_500_000_000, 100001, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	down, err := pointsToKopecks(99_500_000_000, 100001, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if up != 99501 || down != 99500 {
		t.Fatalf("bad conservative rounding: up=%d down=%d", up, down)
	}
}
