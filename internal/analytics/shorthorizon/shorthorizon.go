// Package shorthorizon produces read-only, point-in-time price-visit research.
package shorthorizon

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"time"
)

const Version = "short-horizon-v7"

type Settings struct {
	Mode              string `json:"mode"` // intraday or swing
	HorizonSessions   int    `json:"horizon_sessions"`
	LookbackSamples   int    `json:"lookback_samples"`
	MinSamples        int    `json:"min_samples"`
	MinHitRateBPS     int64  `json:"min_hit_rate_bps"`
	MinNetKopecks     int64  `json:"min_net_kopecks"`
	MaxQuoteAgeSec    int64  `json:"max_quote_age_seconds"`
	MaxBarAgeSec      int64  `json:"max_bar_age_seconds"`
	MinTurnoverLots   int64  `json:"min_turnover_lots"`
	MaxSpreadBPS      int64  `json:"max_spread_bps"`
	SlippageBPS       int64  `json:"slippage_bps"`
	CommissionBPS     int64  `json:"commission_bps"`
	CapitalGainTaxBPS int64  `json:"capital_gain_tax_bps"`
}

func (s Settings) Validate() error {
	if s.Mode != "intraday" && s.Mode != "swing" || s.HorizonSessions < 1 || s.HorizonSessions > 5 || s.Mode == "intraday" && s.HorizonSessions != 1 || s.LookbackSamples < 2 || s.MinSamples < 2 || s.MinSamples > s.LookbackSamples || s.MinHitRateBPS < 0 || s.MinHitRateBPS > 10000 || s.MinNetKopecks < 0 || s.MaxQuoteAgeSec < 1 || s.MaxQuoteAgeSec > 86400 || s.MaxBarAgeSec < 1 || s.MaxBarAgeSec > 604800 || s.MinTurnoverLots < 1 || s.MaxSpreadBPS < 0 || s.MaxSpreadBPS > 10000 || s.SlippageBPS < 0 || s.SlippageBPS > 10000 || s.CommissionBPS < 0 || s.CommissionBPS > 10000 || s.CapitalGainTaxBPS < 0 || s.CapitalGainTaxBPS > 10000 {
		return errors.New("invalid short-horizon settings")
	}
	return nil
}

type Bar struct {
	StartAt         time.Time `json:"start_at"`
	At              time.Time `json:"at"`
	PublishedAt     time.Time `json:"published_at,omitempty"`
	RetrievedAt     time.Time `json:"retrieved_at,omitempty"`
	MarketDate      string    `json:"market_date"`
	CloseKopecks    int64     `json:"close_kopecks"`
	HighKopecks     int64     `json:"high_kopecks"`
	VolumeLots      int64     `json:"volume_lots"`
	SourceRef       string    `json:"source_ref"`
	BarComplete     bool      `json:"bar_complete"`
	SessionComplete bool      `json:"session_complete"`
}

type Bond struct {
	InstrumentRef           string    `json:"instrument_ref"`
	ISIN                    string    `json:"isin"`
	Currency                string    `json:"currency"`
	CouponType              string    `json:"coupon_type"`
	LotSize                 int64     `json:"lot_size"`
	QualifiedOnly           bool      `json:"qualified_only"`
	RequiredTest            bool      `json:"required_test"`
	Trading                 bool      `json:"trading"`
	BuyAvailable            bool      `json:"buy_available"`
	SellAvailable           bool      `json:"sell_available"`
	TermsVerified           bool      `json:"terms_verified"`
	CreditReviewed          bool      `json:"credit_reviewed"`
	HistoryComplete         bool      `json:"history_complete"`
	EligibilitySourceRef    string    `json:"eligibility_source_ref"`
	EligibilityPublishedAt  time.Time `json:"eligibility_published_at"`
	EligibilityRetrievedAt  time.Time `json:"eligibility_retrieved_at"`
	EligibilityEffectiveAt  time.Time `json:"eligibility_effective_at"`
	HistorySourceRef        string    `json:"history_source_ref"`
	HistoryPublishedAt      time.Time `json:"history_published_at"`
	HistoryRetrievedAt      time.Time `json:"history_retrieved_at"`
	PriceConvention         string    `json:"price_convention"`
	NoCashflowOrOptionEvent bool      `json:"no_cashflow_or_option_event_through_horizon"`
	EventCoverageThrough    string    `json:"event_coverage_through"`
	EventSourceRef          string    `json:"event_source_ref"`
	EventPublishedAt        time.Time `json:"event_published_at"`
	EventRetrievedAt        time.Time `json:"event_retrieved_at"`
	AskKopecks              int64     `json:"ask_kopecks"`
	BidKopecks              int64     `json:"bid_kopecks"`
	AskDepthLots            int64     `json:"ask_depth_lots"`
	BidDepthLots            int64     `json:"bid_depth_lots"`
	QuoteAt                 time.Time `json:"quote_at"`
	QuotePublishedAt        time.Time `json:"quote_published_at,omitempty"`
	QuoteRetrievedAt        time.Time `json:"quote_retrieved_at,omitempty"`
	QuoteSourceRef          string    `json:"quote_source_ref"`
	Bars                    []Bar     `json:"bars"`
}

type Input struct {
	AsOf      time.Time `json:"as_of"`
	SourceRef string    `json:"source_ref"`
	Synthetic bool      `json:"synthetic"`
	Calendar  Calendar  `json:"calendar"`
	Bonds     []Bond    `json:"bonds"`
}

type Row struct {
	InstrumentRef       string          `json:"instrument_ref"`
	ISIN                string          `json:"isin"`
	State               string          `json:"state"`
	Reasons             []string        `json:"reasons"`
	TargetKopecks       *int64          `json:"target_kopecks,omitempty"`
	EstimatedNetKopecks *int64          `json:"estimated_net_kopecks,omitempty"`
	TrainingSamples     int             `json:"training_samples"`
	ValidationSamples   int             `json:"validation_samples"`
	ObservedVisits      int             `json:"observed_visits"`
	ObservedHitRateBPS  *int64          `json:"observed_hit_rate_bps,omitempty"`
	EarliestWindowEnd   string          `json:"earliest_window_end,omitempty"`
	SessionTargets      []SessionTarget `json:"session_targets,omitempty"`
}

// SessionTarget is a dated research estimate, not an executable price or a
// guarantee that a future trade will occur at that level.
type SessionTarget struct {
	MarketDate          string   `json:"market_date"`
	TargetKopecks       *int64   `json:"target_kopecks,omitempty"`
	EstimatedNetKopecks *int64   `json:"estimated_net_kopecks,omitempty"`
	TrainingSamples     int      `json:"training_samples"`
	ValidationSamples   int      `json:"validation_samples"`
	ObservedVisits      int      `json:"observed_visits"`
	ObservedHitRateBPS  *int64   `json:"observed_hit_rate_bps,omitempty"`
	Reasons             []string `json:"reasons"`
}

type Report struct {
	Version             string    `json:"version"`
	Mode                string    `json:"mode"`
	AsOf                time.Time `json:"as_of"`
	InputSHA256         string    `json:"input_sha256"`
	ExpectedSessions    []string  `json:"expected_sessions"`
	CalendarSourceRef   string    `json:"calendar_source_ref"`
	CalendarRetrievedAt time.Time `json:"calendar_retrieved_at"`
	Settings            Settings  `json:"settings"`
	SourceRef           string    `json:"source_ref"`
	Synthetic           bool      `json:"synthetic"`
	DecisionReady       bool      `json:"decision_ready"`
	Rows                []Row     `json:"rows"`
	Limitations         []string  `json:"limitations"`
}

type excursion struct {
	at, end, available time.Time
	bps                int64
	high               int64
	entryPrice         int64
	dailyHigh          []int64
	dailyBPS           []int64
}

func moscow() *time.Location { return time.FixedZone("MSK", 3*3600) }

func availableAt(published, retrieved time.Time) time.Time {
	if retrieved.After(published) {
		return retrieved
	}
	return published
}

func validBar(bar Bar, asOf time.Time) bool {
	known := availableAt(bar.PublishedAt, bar.RetrievedAt)
	return !bar.StartAt.IsZero() && bar.StartAt.Before(bar.At) && !bar.At.IsZero() && !known.IsZero() && !known.After(asOf) && (bar.PublishedAt.IsZero() || !bar.PublishedAt.Before(bar.At)) && (bar.RetrievedAt.IsZero() || !bar.RetrievedAt.Before(bar.At)) && bar.At.Before(asOf) && bar.SourceRef != "" && bar.BarComplete && bar.MarketDate == bar.At.In(moscow()).Format("2006-01-02") && bar.MarketDate == bar.StartAt.In(moscow()).Format("2006-01-02") && bar.CloseKopecks > 0 && bar.HighKopecks >= bar.CloseKopecks && bar.HighKopecks <= math.MaxInt64/10000 && bar.VolumeLots >= 0 && (bar.VolumeLots > 0 || bar.HighKopecks == bar.CloseKopecks)
}

func ceilBPS(v, bps int64) (int64, bool) {
	if v < 0 || bps < 0 || bps > 10000 || v > math.MaxInt64/10000 {
		return 0, false
	}
	return (v/10000)*bps + ((v%10000)*bps+9999)/10000, true
}

func oneLotNet(ask, exit, lot int64, s Settings) (int64, string) {
	if ask <= 0 || exit <= 0 || lot <= 0 || lot > math.MaxInt64/ask || lot > math.MaxInt64/exit {
		return 0, "PRICE_OVERFLOW"
	}
	buy, sell := ask*lot, exit*lot
	buyFee, o1 := ceilBPS(buy, s.CommissionBPS)
	sellFee, o2 := ceilBPS(sell, s.CommissionBPS)
	buySlip, o3 := ceilBPS(buy, s.SlippageBPS)
	sellSlip, o4 := ceilBPS(sell, s.SlippageBPS)
	if !o1 || !o2 || !o3 || !o4 || buy > math.MaxInt64-buyFee || buy+buyFee > math.MaxInt64-buySlip || sellFee > sell || sellSlip > sell-sellFee {
		return 0, "PRICE_OVERFLOW"
	}
	gross := (sell - sellFee - sellSlip) - (buy + buyFee + buySlip)
	if gross < 0 {
		return 0, "NEGATIVE_NET_AFTER_COSTS"
	}
	tax, ok := ceilBPS(gross, s.CapitalGainTaxBPS)
	if !ok {
		return 0, "PRICE_OVERFLOW"
	}
	net := gross - tax
	if net == 0 {
		return 0, "NONPOSITIVE_NET_AFTER_COSTS"
	}
	if net < s.MinNetKopecks {
		return net, "NET_BELOW_THRESHOLD"
	}
	return net, ""
}

func target(entry, bps int64) (int64, bool) {
	if entry <= 0 || bps < 0 || bps > 10000 || entry > math.MaxInt64/(10000+bps) {
		return 0, false
	}
	return entry + entry*bps/10000, true
}

func median(xs []int64) int64 {
	slices.Sort(xs)
	return xs[(len(xs)-1)/2]
}

func prior(ops []excursion, at time.Time, n int) []int64 {
	var out []int64
	for _, o := range ops {
		if o.available.Before(at) {
			out = append(out, o.bps)
		}
	}
	if len(out) > n {
		out = out[len(out)-n:]
	}
	return out
}

func priorDaily(ops []excursion, at time.Time, n, offset int) []int64 {
	var out []int64
	for _, o := range ops {
		if o.available.Before(at) && offset < len(o.dailyBPS) {
			out = append(out, o.dailyBPS[offset])
		}
	}
	if len(out) > n {
		out = out[len(out)-n:]
	}
	return out
}

func marketClock(t time.Time) time.Duration {
	local := t.In(moscow())
	return time.Duration(local.Hour())*time.Hour + time.Duration(local.Minute())*time.Minute + time.Duration(local.Second())*time.Second + time.Duration(local.Nanosecond())
}

func opportunities(bars []Bar, calendar Calendar, s Settings, asOf time.Time) []excursion {
	var groups [][]Bar
	for _, bar := range bars {
		if len(groups) == 0 || groups[len(groups)-1][0].MarketDate != bar.MarketDate {
			groups = append(groups, []Bar{bar})
		} else {
			groups[len(groups)-1] = append(groups[len(groups)-1], bar)
		}
	}
	byDate := make(map[string][]Bar, len(groups))
	for _, group := range groups {
		byDate[group[0].MarketDate] = group
	}
	var out []excursion
	for _, g := range groups {
		sessionEnd := g[len(g)-1]
		entry := sessionEnd
		var future []Bar
		var futureDates []string
		if s.Mode == "intraday" {
			cutoff := marketClock(asOf)
			entryIndex := -1
			for k, b := range g {
				if clock := marketClock(b.At); clock <= cutoff && cutoff-clock <= time.Duration(s.MaxBarAgeSec)*time.Second {
					entryIndex = k
				}
			}
			if entryIndex < 0 {
				continue
			}
			entry = g[entryIndex]
			future = g[entryIndex+1:]
			futureDates = []string{entry.MarketDate}
		} else if i, found := slices.BinarySearch(calendar.Dates, entry.MarketDate); found && i+s.HorizonSessions < len(calendar.Dates) && sessionEnd.SessionComplete {
			for k := len(g) - 1; k >= 0; k-- {
				if g[k].VolumeLots > 0 {
					entry = g[k]
					break
				}
			}
			if sessionEnd.At.Sub(entry.At) > time.Duration(s.MaxBarAgeSec)*time.Second {
				continue
			}
			futureDates = calendar.Dates[i+1 : i+1+s.HorizonSessions]
			for _, date := range futureDates {
				group := byDate[date]
				if len(group) == 0 || !group[len(group)-1].SessionComplete {
					future = nil
					break
				}
				future = append(future, group...)
			}
		}
		if entry.CloseKopecks <= 0 || entry.VolumeLots == 0 || len(future) == 0 || len(futureDates) != s.HorizonSessions || !future[len(future)-1].SessionComplete {
			continue
		}
		decisionAt := availableAt(entry.PublishedAt, entry.RetrievedAt)
		if s.Mode == "swing" {
			if closedAt := availableAt(sessionEnd.PublishedAt, sessionEnd.RetrievedAt); closedAt.After(decisionAt) {
				decisionAt = closedAt
			}
		}
		if calendar.RetrievedAt.After(decisionAt) {
			decisionAt = calendar.RetrievedAt
		}
		if !decisionAt.Before(future[0].StartAt) {
			continue
		}
		available := availableAt(future[len(future)-1].PublishedAt, future[len(future)-1].RetrievedAt)
		high := int64(0)
		dailyHigh := make([]int64, len(futureDates))
		for _, b := range future {
			if known := availableAt(b.PublishedAt, b.RetrievedAt); known.After(available) {
				available = known
			}
			if b.VolumeLots > 0 && b.HighKopecks > high {
				high = b.HighKopecks
			}
			if b.VolumeLots > 0 {
				if offset := slices.Index(futureDates, b.MarketDate); offset >= 0 && b.HighKopecks > dailyHigh[offset] {
					dailyHigh[offset] = b.HighKopecks
				}
			}
		}
		if high > math.MaxInt64/10000 {
			continue
		}
		bps := int64(0)
		if high > 0 {
			bps = max(0, high*10000/entry.CloseKopecks-10000)
		}
		dailyBPS := make([]int64, len(dailyHigh))
		for i, value := range dailyHigh {
			if value > 0 {
				dailyBPS[i] = max(0, value*10000/entry.CloseKopecks-10000)
			}
		}
		out = append(out, excursion{at: decisionAt, end: future[len(future)-1].At, available: available, bps: bps, high: high, entryPrice: entry.CloseKopecks, dailyHigh: dailyHigh, dailyBPS: dailyBPS})
	}
	return out
}

func datedTargets(ops []excursion, dates []string, asOf time.Time, ask, lot int64, s Settings) []SessionTarget {
	out := make([]SessionTarget, 0, len(dates))
	for offset, date := range dates {
		row := SessionTarget{MarketDate: date, Reasons: []string{}}
		p := priorDaily(ops, asOf, s.LookbackSamples, offset)
		row.TrainingSamples = len(p)
		for _, op := range ops {
			if offset >= len(op.dailyHigh) {
				continue
			}
			history := priorDaily(ops, op.at, s.LookbackSamples, offset)
			if len(history) < s.MinSamples {
				continue
			}
			row.ValidationSamples++
			forecast, ok := target(op.entryPrice, median(history))
			if ok && op.dailyHigh[offset] > 0 && op.dailyHigh[offset] >= forecast {
				row.ObservedVisits++
			}
		}
		if row.ValidationSamples > 0 {
			rate := int64(row.ObservedVisits) * 10000 / int64(row.ValidationSamples)
			row.ObservedHitRateBPS = &rate
		}
		if len(p) < s.MinSamples {
			row.Reasons = append(row.Reasons, "TRAINING_SAMPLE_TOO_SMALL")
		} else if ask <= 0 {
			row.Reasons = append(row.Reasons, "ASK_INVALID")
		} else if value, ok := target(ask, median(p)); !ok {
			row.Reasons = append(row.Reasons, "PRICE_OVERFLOW")
		} else if value <= ask {
			row.Reasons = append(row.Reasons, "NO_POSITIVE_TARGET")
		} else {
			row.TargetKopecks = &value
			if net, reason := oneLotNet(ask, value, lot, s); reason != "" {
				row.Reasons = append(row.Reasons, reason)
				if reason == "NET_BELOW_THRESHOLD" {
					row.EstimatedNetKopecks = &net
				}
			} else {
				row.EstimatedNetKopecks = &net
			}
		}
		if row.ValidationSamples < s.MinSamples {
			row.Reasons = append(row.Reasons, "VALIDATION_SAMPLE_TOO_SMALL")
		} else if *row.ObservedHitRateBPS < s.MinHitRateBPS {
			row.Reasons = append(row.Reasons, "HIT_RATE_BELOW_THRESHOLD")
		}
		out = append(out, row)
	}
	return out
}

// Evaluate uses only observations available by as-of and prior completed windows.
// A historical high visiting a target is evidence of a print, never a fill guarantee.
func Evaluate(in Input, s Settings) (Report, error) {
	if err := s.Validate(); err != nil {
		return Report{}, err
	}
	if in.AsOf.IsZero() || in.SourceRef == "" {
		return Report{}, errors.New("as_of and source_ref are required")
	}
	data, err := json.Marshal(struct {
		Input    Input
		Settings Settings
		Version  string
	}{in, s, Version})
	if err != nil {
		return Report{}, err
	}
	h := sha256.Sum256(data)
	expected := expectedSessions(in.Calendar, in.AsOf, s)
	report := Report{Version: Version, Mode: s.Mode, AsOf: in.AsOf, InputSHA256: hex.EncodeToString(h[:]), ExpectedSessions: expected, CalendarSourceRef: in.Calendar.SourceRef, CalendarRetrievedAt: in.Calendar.RetrievedAt, Settings: s, SourceRef: in.SourceRef, Synthetic: in.Synthetic, Rows: []Row{}, Limitations: []string{"Research only: bar highs show traded prices, not executable bid depth or a fill at the target.", "The supplied session calendar and zero-trade coverage are source assertions, not independently verified exchange evidence.", "No owner-account, coupon/ex-date, tax-basis, settlement, portfolio-risk, or live source-rights verification; no recommendation or order."}}
	seen := map[string]bool{}
	for _, b := range in.Bonds {
		if b.InstrumentRef == "" || seen[b.InstrumentRef] {
			return Report{}, errors.New("missing or duplicate instrument_ref")
		}
		seen[b.InstrumentRef] = true
		r := Row{InstrumentRef: b.InstrumentRef, ISIN: b.ISIN, State: "INSUFFICIENT_EVIDENCE", Reasons: []string{}}
		add := func(code string) {
			if !slices.Contains(r.Reasons, code) {
				r.Reasons = append(r.Reasons, code)
			}
		}
		if b.ISIN == "" || b.Currency != "RUB" || b.CouponType != "FIXED" || b.LotSize < 1 || !b.TermsVerified {
			add("BOND_TERMS_UNVERIFIED")
		}
		if !b.CreditReviewed {
			add("CREDIT_UNREVIEWED")
		}
		if b.QualifiedOnly {
			add("QUALIFIED_ONLY")
		}
		if b.RequiredTest {
			add("REQUIRED_TEST_UNVERIFIED")
		}
		if !b.Trading || !b.BuyAvailable || !b.SellAvailable {
			add("TRADING_UNAVAILABLE")
		}
		if b.EligibilitySourceRef == "" || b.EligibilityPublishedAt.IsZero() || b.EligibilityRetrievedAt.IsZero() || b.EligibilityPublishedAt.After(b.EligibilityRetrievedAt) || b.EligibilityRetrievedAt.After(in.AsOf) || b.EligibilityEffectiveAt.IsZero() || b.EligibilityEffectiveAt.After(in.AsOf) {
			add("ELIGIBILITY_PROVENANCE_UNVERIFIED")
		}
		coverageDate, coverageErr := time.Parse("2006-01-02", b.EventCoverageThrough)
		if !b.NoCashflowOrOptionEvent || len(expected) == 0 || b.EventSourceRef == "" || b.EventPublishedAt.IsZero() || b.EventRetrievedAt.IsZero() || b.EventPublishedAt.After(b.EventRetrievedAt) || b.EventRetrievedAt.After(in.AsOf) || coverageErr != nil || coverageDate.Format("2006-01-02") != b.EventCoverageThrough || len(expected) > 0 && b.EventCoverageThrough < expected[len(expected)-1] {
			add("EVENT_WINDOW_UNVERIFIED")
		}
		if !b.HistoryComplete || b.HistorySourceRef == "" || b.HistoryPublishedAt.IsZero() || b.HistoryRetrievedAt.IsZero() || b.HistoryPublishedAt.After(b.HistoryRetrievedAt) || b.HistoryRetrievedAt.After(in.AsOf) {
			add("HISTORY_COVERAGE_UNVERIFIED")
		}
		quoteKnownAt := availableAt(b.QuotePublishedAt, b.QuoteRetrievedAt)
		if b.AskKopecks <= 0 || b.BidKopecks <= 0 || b.BidKopecks > b.AskKopecks || b.AskDepthLots < 1 || b.BidDepthLots < 1 || b.QuoteSourceRef == "" || b.QuoteAt.IsZero() || b.QuoteAt.After(in.AsOf) || quoteKnownAt.IsZero() || quoteKnownAt.After(in.AsOf) || !b.QuotePublishedAt.IsZero() && b.QuotePublishedAt.Before(b.QuoteAt) || !b.QuoteRetrievedAt.IsZero() && b.QuoteRetrievedAt.Before(b.QuoteAt) || in.AsOf.Sub(b.QuoteAt) > time.Duration(s.MaxQuoteAgeSec)*time.Second {
			add("QUOTE_INVALID_OR_STALE")
		}
		if b.PriceConvention != "DIRTY_KOPECKS_PER_BOND" {
			add("PRICE_CONVENTION_UNVERIFIED")
		}
		if b.AskKopecks > 0 && b.BidKopecks > 0 && b.BidKopecks <= b.AskKopecks && b.AskKopecks <= math.MaxInt64/10000 && (b.AskKopecks-b.BidKopecks)*10000/b.AskKopecks > s.MaxSpreadBPS {
			add("SPREAD_TOO_WIDE")
		}
		bars := slices.Clone(b.Bars)
		slices.SortFunc(bars, func(a, c Bar) int { return a.At.Compare(c.At) })
		for i, bar := range bars {
			if !validBar(bar, in.AsOf) || i > 0 && bar.StartAt.Before(bars[i-1].At) {
				add("BAR_PROVENANCE_OR_VALUES_INVALID")
				break
			}
		}
		if slices.Contains(r.Reasons, "BAR_PROVENANCE_OR_VALUES_INVALID") {
			report.Rows = append(report.Rows, r)
			continue
		}
		if len(expected) == 0 {
			add("CALENDAR_WINDOW_UNVERIFIED")
		}
		if !calendarCoversBars(in.Calendar, bars) {
			add("HISTORY_COVERAGE_UNVERIFIED")
		}
		if len(expected) == 0 || !calendarCoversBars(in.Calendar, bars) {
			slices.Sort(r.Reasons)
			report.Rows = append(report.Rows, r)
			continue
		}
		if len(bars) > 0 {
			if in.AsOf.Sub(bars[len(bars)-1].At) > time.Duration(s.MaxBarAgeSec)*time.Second {
				add("TRADE_BARS_STALE")
			}
			if s.Mode == "intraday" && (bars[len(bars)-1].MarketDate != in.AsOf.In(moscow()).Format("2006-01-02") || bars[len(bars)-1].SessionComplete) {
				add("INTRADAY_SESSION_UNAVAILABLE")
			}
			for i, bar := range bars {
				if i+1 < len(bars) && bar.MarketDate != bars[i+1].MarketDate && !bar.SessionComplete {
					add("HISTORY_COVERAGE_UNVERIFIED")
				}
				if bar.SessionComplete && i+1 < len(bars) && bar.MarketDate == bars[i+1].MarketDate {
					add("BAR_PROVENANCE_OR_VALUES_INVALID")
				}
			}
		}
		ops := opportunities(bars, in.Calendar, s, in.AsOf)
		r.TrainingSamples = len(prior(ops, in.AsOf, s.LookbackSamples))
		for _, op := range ops {
			p := prior(ops, op.at, s.LookbackSamples)
			if len(p) < s.MinSamples {
				continue
			}
			r.ValidationSamples++
			forecast := median(p)
			t, ok := target(op.entryPrice, forecast)
			if ok && op.high >= t {
				r.ObservedVisits++
			}
		}
		if r.ValidationSamples > 0 {
			rate := int64(r.ObservedVisits) * 10000 / int64(r.ValidationSamples)
			r.ObservedHitRateBPS = &rate
		}
		p := prior(ops, in.AsOf, s.LookbackSamples)
		r.SessionTargets = datedTargets(ops, expected, in.AsOf, b.AskKopecks, b.LotSize, s)
		supportedDates := 0
		for _, day := range r.SessionTargets {
			if day.TargetKopecks != nil && len(day.Reasons) == 0 {
				supportedDates++
			}
		}
		if supportedDates == 0 {
			add("NO_VALIDATED_SESSION_TARGET")
		}
		if len(p) < s.MinSamples {
			add("TRAINING_SAMPLE_TOO_SMALL")
		} else if len(ops) > 0 {
			r.EarliestWindowEnd = ops[0].end.Format(time.RFC3339)
		}
		if r.ValidationSamples < s.MinSamples {
			add("VALIDATION_SAMPLE_TOO_SMALL")
		} else if *r.ObservedHitRateBPS < s.MinHitRateBPS {
			add("HIT_RATE_BELOW_THRESHOLD")
		}
		if len(p) >= s.MinSamples && b.AskKopecks > 0 {
			t, ok := target(b.AskKopecks, median(p))
			if !ok {
				add("PRICE_OVERFLOW")
			} else {
				if t <= b.AskKopecks {
					add("NO_POSITIVE_TARGET")
				} else {
					r.TargetKopecks = &t
				}
				net, reason := oneLotNet(b.AskKopecks, t, b.LotSize, s)
				if reason != "" {
					add(reason)
				}
				if reason == "" || reason == "NET_BELOW_THRESHOLD" {
					r.EstimatedNetKopecks = &net
				}
			}
		}
		if len(bars) == 0 {
			add("NO_TRADE_BARS")
		} else {
			var volume int64
			lastDate := bars[len(bars)-1].MarketDate
			for _, bar := range bars {
				if bar.MarketDate == lastDate && bar.VolumeLots <= math.MaxInt64-volume {
					volume += bar.VolumeLots
				}
			}
			if volume < s.MinTurnoverLots {
				add("TURNOVER_TOO_LOW")
			}
		}
		slices.Sort(r.Reasons)
		if len(r.Reasons) == 0 {
			r.State = "RESEARCH_CANDIDATE"
		}
		report.Rows = append(report.Rows, r)
	}
	slices.SortFunc(report.Rows, func(a, b Row) int {
		if a.State != b.State {
			if a.State == "RESEARCH_CANDIDATE" {
				return -1
			}
			return 1
		}
		if a.ISIN < b.ISIN {
			return -1
		}
		if a.ISIN > b.ISIN {
			return 1
		}
		return 0
	})
	return report, nil
}
