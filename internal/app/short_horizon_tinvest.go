package app

import (
	"errors"
	"math"
	"math/big"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/shorthorizon"
	"github.com/sigaziev/bond-screener/internal/connectors/tinvest"
)

// DatedBondPriceBasis must come from independently checked nominal and accrued
// records. Current nominal/ACI cannot be substituted for a historical date.
type DatedBondPriceBasis struct {
	MarketDate     string
	NominalKopecks int64
	AccruedKopecks int64
	EffectiveAt    time.Time
	PublishedAt    time.Time
	RetrievedAt    time.Time
	SourceRef      string
}

// SessionCloseEvidence is separate from the provider candle's isComplete flag.
type SessionCloseEvidence struct {
	MarketDate            string
	OpenAt                time.Time
	EndAt                 time.Time
	PublishedAt           time.Time
	RetrievedAt           time.Time
	SourceRef             string
	TradeCoverageComplete bool
}

func pointsToKopecks(percentNanos, nominalKopecks, accruedKopecks int64, roundUp bool) (int64, error) {
	if percentNanos <= 0 || nominalKopecks <= 0 || accruedKopecks < 0 {
		return 0, errors.New("invalid bond price basis")
	}
	den := big.NewInt(100_000_000_000)
	num := new(big.Int).Mul(big.NewInt(percentNanos), big.NewInt(nominalKopecks))
	q, rem := new(big.Int).QuoRem(num, den, new(big.Int))
	if roundUp && rem.Sign() > 0 {
		q.Add(q, big.NewInt(1))
	}
	q.Add(q, big.NewInt(accruedKopecks))
	if !q.IsInt64() || q.Int64() <= 0 || q.Int64() > math.MaxInt64/10000 {
		return 0, errors.New("bond price overflows kopecks")
	}
	return q.Int64(), nil
}

// ProjectTInvestMinuteBars converts a bounded, captured exchange-candle page
// into conservative dirty-kopek bars. A separate full-session trade-coverage
// attestation can close the final candle or append a zero-volume coverage bar
// from the last print to the session end. Candle isComplete alone never does.
func ProjectTInvestMinuteBars(s tinvest.MinuteCandleSnapshot, basis []DatedBondPriceBasis, sessions []SessionCloseEvidence, asOf time.Time) ([]shorthorizon.Bar, error) {
	if s.Verify() != nil || s.RawPage.RetrievedAt.After(asOf) || asOf.IsZero() {
		return nil, errors.New("unverified candle snapshot")
	}
	byDate := map[string]DatedBondPriceBasis{}
	for _, b := range basis {
		if b.MarketDate == "" || byDate[b.MarketDate].MarketDate != "" || b.NominalKopecks <= 0 || b.AccruedKopecks < 0 || b.SourceRef == "" || b.EffectiveAt.IsZero() || b.PublishedAt.IsZero() || b.RetrievedAt.IsZero() || b.PublishedAt.After(b.RetrievedAt) || b.RetrievedAt.After(asOf) {
			return nil, errors.New("invalid dated bond basis")
		}
		byDate[b.MarketDate] = b
	}
	bySession := map[string]SessionCloseEvidence{}
	for _, e := range sessions {
		if e.MarketDate == "" || bySession[e.MarketDate].MarketDate != "" || e.OpenAt.IsZero() || !e.OpenAt.Before(e.EndAt) || e.PublishedAt.Before(e.EndAt) || e.PublishedAt.IsZero() || e.RetrievedAt.IsZero() || e.PublishedAt.After(e.RetrievedAt) || e.RetrievedAt.After(asOf) || e.SourceRef == "" || e.OpenAt.In(time.FixedZone("MSK", 3*3600)).Format("2006-01-02") != e.MarketDate || e.EndAt.In(time.FixedZone("MSK", 3*3600)).Format("2006-01-02") != e.MarketDate || e.TradeCoverageComplete && (s.From.After(e.OpenAt) || s.To.Before(e.EndAt)) {
			return nil, errors.New("invalid session evidence")
		}
		bySession[e.MarketDate] = e
	}
	projected := make([]shorthorizon.Bar, 0, len(s.Candles))
	for _, c := range s.Candles {
		date := c.StartAt.In(time.FixedZone("MSK", 3*3600)).Format("2006-01-02")
		b, ok := byDate[date]
		if !ok || !c.ExchangeComplete || c.StartAt.IsZero() || !c.EndAt.Equal(c.StartAt.Add(time.Minute)) || c.EndAt.In(time.FixedZone("MSK", 3*3600)).Format("2006-01-02") != date || c.EndAt.After(s.RawPage.RetrievedAt) || c.EndAt.After(asOf) || b.EffectiveAt.After(c.StartAt) || c.Lineage.ResponseSHA256 != s.RawPage.ResponseSHA256 || !c.Lineage.RetrievedAt.Equal(s.RawPage.RetrievedAt) {
			return nil, errors.New("candle or historical basis unavailable")
		}
		if e, known := bySession[date]; known && (c.StartAt.Before(e.OpenAt) || c.EndAt.After(e.EndAt)) {
			return nil, errors.New("candle outside session evidence")
		}
		closePrice, e1 := pointsToKopecks(c.ClosePercentNanos, b.NominalKopecks, b.AccruedKopecks, true)
		highPrice, e2 := pointsToKopecks(c.HighPercentNanos, b.NominalKopecks, b.AccruedKopecks, false)
		if e1 != nil || e2 != nil || highPrice < closePrice || c.VolumeLots < 0 || c.VolumeLots == 0 && highPrice != closePrice {
			return nil, errors.New("unrepresentable dirty candle")
		}
		retrieved := s.RawPage.RetrievedAt
		if b.RetrievedAt.After(retrieved) {
			retrieved = b.RetrievedAt
		}
		ref := "tinvest-candle:" + s.RawPage.ResponseSHA256 + ";basis:" + b.SourceRef
		projected = append(projected, shorthorizon.Bar{StartAt: c.StartAt, At: c.EndAt, RetrievedAt: retrieved, MarketDate: date, CloseKopecks: closePrice, HighKopecks: highPrice, VolumeLots: c.VolumeLots, SourceRef: ref, BarComplete: true})
	}
	out := make([]shorthorizon.Bar, 0, len(projected)+len(sessions))
	for i, bar := range projected {
		out = append(out, bar)
		if i+1 < len(projected) && projected[i+1].MarketDate == bar.MarketDate {
			continue
		}
		e, known := bySession[bar.MarketDate]
		if !known || !e.TradeCoverageComplete {
			continue
		}
		retrieved := bar.RetrievedAt
		if e.RetrievedAt.After(retrieved) {
			retrieved = e.RetrievedAt
		}
		if e.EndAt.Equal(bar.At) {
			out[len(out)-1].SessionComplete = true
			out[len(out)-1].RetrievedAt = retrieved
			out[len(out)-1].SourceRef += ";session:" + e.SourceRef
			continue
		}
		if !e.EndAt.After(bar.At) {
			return nil, errors.New("session closes before final trade")
		}
		out = append(out, shorthorizon.Bar{StartAt: bar.At, At: e.EndAt, RetrievedAt: retrieved, MarketDate: bar.MarketDate, CloseKopecks: bar.CloseKopecks, HighKopecks: bar.CloseKopecks, VolumeLots: 0, SourceRef: bar.SourceRef + ";session:" + e.SourceRef + ";zero-trade-tail", BarComplete: true, SessionComplete: true})
	}
	return out, nil
}
