package tinvest

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"time"
)

const MinuteCandleContractVersion = "tinvest-minute-candle-contract-v1"

// MinuteCandleFact retains provider points, before any nominal/accrual conversion.
// StartAt is the documented interval start, not a trade or publication time.
type MinuteCandleFact struct {
	StartAt           time.Time `json:"start_at"`
	EndAt             time.Time `json:"end_at"`
	OpenPercentNanos  int64     `json:"open_percent_nanos"`
	HighPercentNanos  int64     `json:"high_percent_nanos"`
	LowPercentNanos   int64     `json:"low_percent_nanos"`
	ClosePercentNanos int64     `json:"close_percent_nanos"`
	VolumeLots        int64     `json:"volume_lots"`
	ExchangeComplete  bool      `json:"exchange_candle_complete"`
	Lineage           Lineage   `json:"lineage"`
}

type MinuteCandleSnapshot struct {
	Version       string             `json:"version"`
	Mode          string             `json:"mode"`
	UID           string             `json:"uid"`
	From          time.Time          `json:"from"`
	To            time.Time          `json:"to"`
	PriceCurrency string             `json:"price_currency"`
	Candles       []MinuteCandleFact `json:"candles"`
	RawPage       RawPage            `json:"raw_page"`
	DecisionReady bool               `json:"decision_ready"`
	Gaps          []string           `json:"gaps"`
}

func minuteCandleRequest(uid string, from, to time.Time) map[string]any {
	return map[string]any{"instrumentId": uid, "from": from.UTC().Format(time.RFC3339Nano), "to": to.UTC().Format(time.RFC3339Nano), "interval": "CANDLE_INTERVAL_1_MIN", "candleSourceType": "CANDLE_SOURCE_EXCHANGE", "limit": 2400}
}

// Verify checks the decoded candle facts against the retained response bytes.
func (s MinuteCandleSnapshot) Verify() error {
	if s.Version != MinuteCandleContractVersion || s.DecisionReady || s.Mode != "OFFLINE_LOOPBACK_CANDLE_PROBE" && s.Mode != ReadOnlyContractMode || s.RawPage.Method != candlesPath || s.RawPage.ResponseSHA256 == "" || digest(s.RawPage.raw) != s.RawPage.ResponseSHA256 {
		return ErrUnsafeData
	}
	req, err := json.Marshal(minuteCandleRequest(s.UID, s.From, s.To))
	if err != nil || digest(req) != s.RawPage.RequestSHA256 {
		return ErrUnsafeData
	}
	decoded, err := parseMinuteCandlePage(s.RawPage, s.UID, s.From, s.To)
	if err != nil || decoded.PriceCurrency != s.PriceCurrency || !reflect.DeepEqual(decoded.Candles, s.Candles) {
		return ErrUnsafeData
	}
	return nil
}

// CollectMinuteCandles is a one-day exchange-candle contract probe. The probe
// transport may be loopback or an explicitly enabled read-only adapter.
// It cannot establish session coverage, owner access, historical publication
// time, nominal/ACI history, executable quotes, or any owner decision.
func (p *Probe) CollectMinuteCandles(ctx context.Context, uid string, from, to time.Time) (MinuteCandleSnapshot, error) {
	if p == nil || uid == "" || len(uid) > 128 || from.IsZero() || to.IsZero() || !from.Before(to) || to.Sub(from) > 24*time.Hour {
		return MinuteCandleSnapshot{}, ErrUnsafeData
	}
	page, err := p.post(ctx, candlesPath, "", "", minuteCandleRequest(uid, from, to))
	if err != nil {
		return MinuteCandleSnapshot{}, err
	}
	return parseMinuteCandlePage(page, uid, from, to)
}

func parseMinuteCandlePage(page RawPage, uid string, from, to time.Time) (MinuteCandleSnapshot, error) {
	if uid == "" || from.IsZero() || to.IsZero() || !from.Before(to) || to.Sub(from) > 24*time.Hour || page.Method != candlesPath || page.RetrievedAt.IsZero() {
		return MinuteCandleSnapshot{}, ErrUnsafeData
	}
	var body struct {
		PriceCurrency string `json:"priceCurrency"`
		Candles       []struct {
			Time     string          `json:"time"`
			Open     json.RawMessage `json:"open"`
			High     json.RawMessage `json:"high"`
			Low      json.RawMessage `json:"low"`
			Close    json.RawMessage `json:"close"`
			Volume   json.RawMessage `json:"volume"`
			Complete *bool           `json:"isComplete"`
			Source   string          `json:"candleSourceType"`
		} `json:"candles"`
	}
	if json.Unmarshal(page.raw, &body) != nil || !strings.EqualFold(body.PriceCurrency, "RUB") || body.Candles == nil || len(body.Candles) > 2400 {
		return MinuteCandleSnapshot{}, ErrUnsafeData
	}
	out := MinuteCandleSnapshot{Version: MinuteCandleContractVersion, Mode: "OFFLINE_LOOPBACK_CANDLE_PROBE", UID: uid, From: from.UTC(), To: to.UTC(), PriceCurrency: "RUB", Candles: make([]MinuteCandleFact, 0, len(body.Candles)), RawPage: page, DecisionReady: false, Gaps: []string{"OFFLINE_FIXTURE_NOT_LIVE_RESPONSE", "NO_OWNER_ELIGIBILITY", "HISTORICAL_PUBLICATION_TIME_UNKNOWN", "SESSION_COVERAGE_UNKNOWN", "NOMINAL_AND_ACCRUED_HISTORY_UNVERIFIED", "NO_EXECUTABLE_BOOK_OR_FILL"}}
	var lastEnd time.Time
	for _, c := range body.Candles {
		at, err := requiredDate(c.Time)
		if err != nil {
			return MinuteCandleSnapshot{}, ErrUnsafeData
		}
		end := at.Add(time.Minute)
		if at.Before(from) || end.After(to) || end.After(page.RetrievedAt) || !lastEnd.IsZero() && at.Before(lastEnd) || c.Complete == nil || !*c.Complete || c.Source != "CANDLE_SOURCE_EXCHANGE" {
			return MinuteCandleSnapshot{}, ErrUnsafeData
		}
		open, e1 := parseQuote(c.Open)
		high, e2 := parseQuote(c.High)
		low, e3 := parseQuote(c.Low)
		close, e4 := parseQuote(c.Close)
		volume, e5 := parseInt(c.Volume)
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil || low <= 0 || low > open || low > close || high < open || high < close || volume < 0 {
			return MinuteCandleSnapshot{}, ErrUnsafeData
		}
		lineage := pageLineage(page)
		lineage.EffectiveAt = &at
		lineage.TimeQuality = "CANDLE_START_AND_RETRIEVAL_NO_PUBLICATION"
		out.Candles = append(out.Candles, MinuteCandleFact{StartAt: at, EndAt: end, OpenPercentNanos: open, HighPercentNanos: high, LowPercentNanos: low, ClosePercentNanos: close, VolumeLots: volume, ExchangeComplete: true, Lineage: lineage})
		lastEnd = end
	}
	return out, nil
}
