package market

import (
	"errors"
	"math/big"
	"sort"
	"time"
)

const EngineVersion = "m4-market-observations-v1"

type Point struct {
	IssuerRef     string    `json:"issuer_ref"`
	InstrumentRef string    `json:"instrument_ref"`
	ObservedAt    time.Time `json:"observed_at"`
	PublishedAt   time.Time `json:"published_at"`
	YieldGapBPS   int64     `json:"yield_gap_bps"`
	CleanKopecks  int64     `json:"clean_kopecks"`
	VolumeLots    int64     `json:"volume_lots"`
	SourceRef     string    `json:"source_ref"`
}

type Config struct {
	LookbackDays      int   `json:"lookback_days"`
	MaxPointAgeDays   int   `json:"max_point_age_days"`
	MinIssues         int   `json:"min_issues"`
	SpreadWideningBPS int64 `json:"spread_widening_bps"`
	PriceDropBPS      int64 `json:"price_drop_bps"`
	BreadthBPS        int64 `json:"breadth_bps"`
	VolumeMultiple    int64 `json:"volume_multiple"`
}

func DefaultConfig() Config {
	return Config{LookbackDays: 20, MaxPointAgeDays: 3, MinIssues: 2, SpreadWideningBPS: 200, PriceDropBPS: 500, BreadthBPS: 5000, VolumeMultiple: 3}
}

type Observation struct {
	Code         string    `json:"code"`
	Severity     string    `json:"severity"`
	State        string    `json:"state"`
	AsOf         time.Time `json:"as_of"`
	Evidence     []string  `json:"evidence"`
	Context      string    `json:"context"`
	PolicyEffect string    `json:"policy_effect"`
}

type Result struct {
	EngineVersion string        `json:"engine_version"`
	AsOf          time.Time     `json:"as_of"`
	State         string        `json:"state"`
	Observations  []Observation `json:"observations"`
	Gaps          []string      `json:"gaps"`
}

// Evaluate emits review observations only; it never returns an order action.
func Evaluate(issuer string, at time.Time, cfg Config, points []Point) (Result, error) {
	if issuer == "" || at.IsZero() || cfg.LookbackDays <= 0 || cfg.MaxPointAgeDays <= 0 || cfg.MinIssues < 2 || cfg.SpreadWideningBPS <= 0 || cfg.PriceDropBPS <= 0 || cfg.BreadthBPS <= 0 || cfg.BreadthBPS > 10000 || cfg.VolumeMultiple < 2 {
		return Result{}, errors.New("invalid market observation configuration")
	}
	result := Result{EngineVersion: EngineVersion, AsOf: at.UTC(), State: "INSUFFICIENT_HISTORY", Observations: []Observation{}, Gaps: []string{}}
	byIssue := map[string][]Point{}
	cutoff := at.AddDate(0, 0, -cfg.LookbackDays)
	for _, p := range points {
		if p.IssuerRef != issuer || p.ObservedAt.After(at) || p.PublishedAt.After(at) || p.ObservedAt.Before(cutoff) {
			continue
		}
		if p.InstrumentRef == "" || p.SourceRef == "" || p.CleanKopecks <= 0 || p.VolumeLots < 0 || p.PublishedAt.IsZero() || p.YieldGapBPS < -1000000 || p.YieldGapBPS > 1000000 {
			result.Gaps = append(result.Gaps, "INVALID_MARKET_POINT")
			continue
		}
		byIssue[p.InstrumentRef] = append(byIssue[p.InstrumentRef], p)
	}
	var drops, comparable int64
	var evidence []string
	issues := make([]string, 0, len(byIssue))
	for issue := range byIssue {
		issues = append(issues, issue)
	}
	sort.Strings(issues)
	for _, issue := range issues {
		series := byIssue[issue]
		sort.Slice(series, func(i, j int) bool { return series[i].ObservedAt.Before(series[j].ObservedAt) })
		if len(series) < 2 {
			result.Gaps = append(result.Gaps, "NO_BASELINE:"+issue)
			continue
		}
		first, last := series[0], series[len(series)-1]
		if first.ObservedAt.Equal(last.ObservedAt) {
			result.Gaps = append(result.Gaps, "NO_TIME_SEPARATION:"+issue)
			continue
		}
		if last.ObservedAt.Before(at.AddDate(0, 0, -cfg.MaxPointAgeDays)) {
			result.Gaps = append(result.Gaps, "STALE_MARKET_POINT:"+issue)
			continue
		}
		comparable++
		gapChange := new(big.Int).Sub(big.NewInt(last.YieldGapBPS), big.NewInt(first.YieldGapBPS))
		if gapChange.Cmp(big.NewInt(cfg.SpreadWideningBPS)) >= 0 {
			result.Observations = append(result.Observations, Observation{Code: "SPREAD_WIDENING", Severity: "REVIEW", State: "TRIGGERED", AsOf: at.UTC(), Evidence: []string{first.SourceRef, last.SourceRef}, Context: issue, PolicyEffect: "REVIEW_ONLY"})
		}
		// Cross-multiplication avoids float rounding for the threshold comparison.
		if ratioAtLeast(first.CleanKopecks-last.CleanKopecks, first.CleanKopecks, cfg.PriceDropBPS) {
			drops++
			evidence = append(evidence, first.SourceRef, last.SourceRef)
		}
		if first.VolumeLots > 0 && new(big.Int).SetInt64(last.VolumeLots).Cmp(new(big.Int).Mul(big.NewInt(first.VolumeLots), big.NewInt(cfg.VolumeMultiple))) >= 0 && last.CleanKopecks < first.CleanKopecks {
			result.Observations = append(result.Observations, Observation{Code: "PRICE_VOLUME_ANOMALY", Severity: "REVIEW", State: "TRIGGERED", AsOf: at.UTC(), Evidence: []string{first.SourceRef, last.SourceRef}, Context: issue, PolicyEffect: "REVIEW_ONLY"})
		}
	}
	if comparable < int64(cfg.MinIssues) {
		result.Gaps = append(result.Gaps, "INSUFFICIENT_CROSS_ISSUE_COVERAGE")
		result.Observations = []Observation{}
		sort.Strings(result.Gaps)
		return result, nil
	}
	result.State = "COVERED"
	if new(big.Int).Mul(big.NewInt(drops), big.NewInt(10000)).Cmp(new(big.Int).Mul(big.NewInt(comparable), big.NewInt(cfg.BreadthBPS))) >= 0 {
		sort.Strings(evidence)
		result.Observations = append(result.Observations, Observation{Code: "FALLING_PRICE_BREADTH", Severity: "REVIEW", State: "TRIGGERED", AsOf: at.UTC(), Evidence: evidence, Context: issuer, PolicyEffect: "REVIEW_ONLY"})
	}
	sort.Slice(result.Observations, func(i, j int) bool {
		if result.Observations[i].Code == result.Observations[j].Code {
			return result.Observations[i].Context < result.Observations[j].Context
		}
		return result.Observations[i].Code < result.Observations[j].Code
	})
	sort.Strings(result.Gaps)
	return result, nil
}

func ratioAtLeast(numerator, denominator, minimumBPS int64) bool {
	if denominator <= 0 || numerator < 0 {
		return false
	}
	left := new(big.Int).Mul(big.NewInt(numerator), big.NewInt(10000))
	right := new(big.Int).Mul(big.NewInt(denominator), big.NewInt(minimumBPS))
	return left.Cmp(right) >= 0
}
