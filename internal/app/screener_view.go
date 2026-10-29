package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/sigaziev/bond-screener/internal/analytics/screener"
)

type ScreenRequest struct {
	RunID           string           `json:"run_id,omitempty"`
	Filters         screener.Filters `json:"filters"`
	IncludeExcluded bool             `json:"include_excluded"`
	Sort            string           `json:"sort"`
	Compare         []string         `json:"compare,omitempty"`
}

func ParseScreenRequest(values url.Values) (ScreenRequest, error) {
	r := ScreenRequest{RunID: values.Get("run_id"), Filters: screener.DefaultFilters(), IncludeExcluded: true, Sort: values.Get("sort")}
	if r.Sort == "" {
		r.Sort = "score"
	}
	if !slices.Contains([]string{"score", "isin", "duration", "maturity"}, r.Sort) {
		return r, errors.New("unsupported screener sort")
	}
	for _, name := range []string{"currency", "coupon_type"} {
		if v, ok := values[name]; ok && len(v) > 0 {
			if name == "currency" {
				r.Filters.Currency = v[0]
			} else {
				r.Filters.CouponType = v[0]
			}
		}
	}
	if raw := values.Get("ratings"); raw != "" {
		r.Filters.Ratings = strings.Split(raw, ",")
	}
	parseInt := func(name string, dest *int64) error {
		if raw := values.Get(name); raw != "" {
			v, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || v < 0 {
				return errors.New("invalid " + name)
			}
			*dest = v
		}
		return nil
	}
	var maxMaturity, maxZero, maxCurveAge, maxLiquidityAge int64
	for _, item := range []struct {
		name string
		dest *int64
	}{
		{"max_maturity_days", &maxMaturity}, {"max_lot_kopecks", &r.Filters.MaxLotKopecks},
		{"min_turnover_lots", &r.Filters.MinTurnoverLots}, {"max_zero_trade_days", &maxZero},
		{"max_group_weight_bps", &r.Filters.MaxGroupWeightBPS}, {"max_quote_age_seconds", &r.Filters.MaxQuoteAgeSeconds},
		{"max_curve_age_days", &maxCurveAge}, {"max_liquidity_age_days", &maxLiquidityAge},
		{"max_participation_bps", &r.Filters.MaxParticipationBPS}, {"max_liquidation_days", &r.Filters.MaxLiquidationDays},
	} {
		if err := parseInt(item.name, item.dest); err != nil {
			return r, err
		}
	}
	if maxMaturity > 36500 || maxZero > 36500 || maxCurveAge > 36500 || maxLiquidityAge > 36500 || r.Filters.MaxGroupWeightBPS > 10000 || r.Filters.MaxParticipationBPS == 0 || r.Filters.MaxParticipationBPS > 10000 || r.Filters.MaxLiquidationDays == 0 || r.Filters.MaxLiquidationDays > 3650 || r.Filters.MaxQuoteAgeSeconds == 0 {
		return r, errors.New("screener filter out of range")
	}
	r.Filters.MaxMaturityDays = int(maxMaturity)
	if _, ok := values["max_zero_trade_days"]; ok {
		r.Filters.MaxZeroTradeDays = int(maxZero)
	}
	if _, ok := values["max_curve_age_days"]; ok {
		r.Filters.MaxCurveAgeDays = int(maxCurveAge)
	}
	if _, ok := values["max_liquidity_age_days"]; ok {
		r.Filters.MaxLiquidityAgeDays = int(maxLiquidityAge)
	}
	if raw := values.Get("max_duration_years"); raw != "" {
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil || v < 0 || v > 100 {
			return r, errors.New("invalid max_duration_years")
		}
		r.Filters.MaxDurationYears = v
	}
	if raw := values.Get("include_excluded"); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return r, errors.New("invalid include_excluded")
		}
		r.IncludeExcluded = v
	}
	if raw := values.Get("compare"); raw != "" {
		for _, id := range strings.Split(raw, ",") {
			id = strings.TrimSpace(id)
			if id != "" && !slices.Contains(r.Compare, id) {
				r.Compare = append(r.Compare, id)
			}
		}
		if len(r.Compare) > 5 {
			return r, errors.New("compare supports at most five ISINs")
		}
	}
	return r, nil
}

func DisplayScreen(snapshot ScreenerSnapshot, request ScreenRequest) ScreenerSnapshot {
	if input, err := json.Marshal(request); err == nil {
		h := sha256.Sum256(append([]byte(snapshot.AnalysisInputSHA256+"\x00"), input...))
		snapshot.ViewInputSHA256 = hex.EncodeToString(h[:])
	}
	rows := make([]screener.Row, 0, len(snapshot.Rows))
	for _, row := range snapshot.Rows {
		if !request.IncludeExcluded && !row.Eligible {
			continue
		}
		if len(request.Compare) > 0 && !slices.Contains(request.Compare, row.ISIN) {
			continue
		}
		rows = append(rows, row)
	}
	switch request.Sort {
	case "isin":
		slices.SortFunc(rows, func(a, b screener.Row) int { return strings.Compare(a.ISIN, b.ISIN) })
	case "duration":
		slices.SortFunc(rows, func(a, b screener.Row) int {
			av, bv := a.Analysis, b.Analysis
			if av == nil {
				if bv == nil {
					return strings.Compare(a.ISIN, b.ISIN)
				}
				return 1
			}
			if bv == nil {
				return -1
			}
			x, y := av.ModifiedDurationYears.Value, bv.ModifiedDurationYears.Value
			if x < y {
				return -1
			}
			if x > y {
				return 1
			}
			return strings.Compare(a.ISIN, b.ISIN)
		})
	case "maturity":
		slices.SortFunc(rows, func(a, b screener.Row) int {
			if a.Maturity.IsZero() {
				if b.Maturity.IsZero() {
					return strings.Compare(a.ISIN, b.ISIN)
				}
				return 1
			}
			if b.Maturity.IsZero() {
				return -1
			}
			if a.Maturity.Before(b.Maturity) {
				return -1
			}
			if a.Maturity.After(b.Maturity) {
				return 1
			}
			return strings.Compare(a.ISIN, b.ISIN)
		})
	}
	snapshot.Rows = rows
	return snapshot
}

type Alert struct {
	Code            string `json:"code"`
	Severity        string `json:"severity"`
	Evidence        string `json:"evidence"`
	PolicyEffect    string `json:"policy_effect"`
	CaptureRunID    string `json:"capture_run_id"`
	Lookback        string `json:"lookback"`
	Threshold       string `json:"threshold"`
	Coverage        string `json:"coverage"`
	Cooldown        string `json:"cooldown"`
	Version         string `json:"version"`
	Synthetic       bool   `json:"synthetic"`
	DerivationState string `json:"derivation_state"`
}

func Alerts(snapshot ScreenerSnapshot) []Alert {
	alerts := []Alert{}
	derivation := "CURRENT_ALERT_RULES_FROM_CURRENT_SCREEN"
	if snapshot.AssumptionState == "FROZEN_RUN_CONFIG_ARCHIVED_STAGE" {
		derivation = "CURRENT_ALERT_RULES_FROM_FROZEN_SCREEN_NOT_ARCHIVED_ALERT"
	}
	if snapshot.CoverageState != "COMPLETE" {
		alerts = append(alerts, Alert{Code: "UNIVERSE_COVERAGE_INCOMPLETE", Severity: "WARNING", Evidence: snapshot.CoverageState, PolicyEffect: "no live recommendation", CaptureRunID: snapshot.CaptureRunID, Lookback: "capture snapshot", Threshold: "complete accessible inventory", Coverage: snapshot.CoverageState, Cooldown: "one per capture", Version: screener.EngineVersion, Synthetic: snapshot.Synthetic, DerivationState: derivation})
	}
	if snapshot.InventoryCount > 0 && snapshot.EligibleCount == 0 {
		alerts = append(alerts, Alert{Code: "NO_SCREEN_ELIGIBLE_BONDS", Severity: "INFO", Evidence: "all captured candidates have exclusion reason codes", PolicyEffect: "abstain from bond proposal", CaptureRunID: snapshot.CaptureRunID, Lookback: "capture snapshot", Threshold: "zero eligible rows", Coverage: snapshot.CoverageState, Cooldown: "one per capture", Version: screener.EngineVersion, Synthetic: snapshot.Synthetic, DerivationState: derivation})
	}
	return alerts
}
