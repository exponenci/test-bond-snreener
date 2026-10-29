package app

import (
	"encoding/csv"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"unicode"
)

func csvSafe(s string) string {
	trimmed := strings.TrimLeftFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
	if trimmed != "" && strings.ContainsRune("=+-@", rune(trimmed[0])) {
		return "'" + s
	}
	return s
}

// WriteScreenCSV exports only the already filtered and sorted rows in snapshot.
func WriteScreenCSV(dst io.Writer, snapshot ScreenerSnapshot) error {
	w := csv.NewWriter(dst)
	if err := w.Write([]string{"capture_run_id", "capture_as_of_utc", "fact_set_sha256", "engine_version", "coverage_state", "isin", "instrument_ref", "eligible", "rank", "reason_codes", "warning_codes", "ask_kopecks_per_bond", "bid_kopecks_per_bond", "lot_size", "ytw_decimal", "duration_years", "duration_matched_yield_gap_bps", "illustrative_hold_yield_bps", "immediate_round_trip_friction_kopecks_per_lot", "analysis_input_sha256", "view_input_sha256", "decision_horizon", "commission_bps", "estimated_coupon_tax_bps", "assumption_state", "filters_json", "quote_convention"}); err != nil {
		return err
	}
	filtersJSON, err := json.Marshal(snapshot.Filters)
	if err != nil {
		return err
	}
	for _, row := range snapshot.Rows {
		text := func(v int64) string { return strconv.FormatInt(v, 10) }
		ask, bid, ytw, duration, gap, score, cost := "", "", "", "", "", "", ""
		if row.Ask != nil {
			ask = text(row.Ask.PriceKopecks)
		}
		if row.Bid != nil {
			bid = text(row.Bid.PriceKopecks)
		}
		if row.Analysis != nil {
			if row.Analysis.YTW.State == "OK" {
				ytw = strconv.FormatFloat(row.Analysis.YTW.Value, 'g', -1, 64)
			}
			if row.Analysis.ModifiedDurationYears.State == "OK" {
				duration = strconv.FormatFloat(row.Analysis.ModifiedDurationYears.Value, 'g', -1, 64)
			}
		}
		if row.Curve.State == "OK" {
			gap = strconv.FormatFloat(row.Curve.GapBPS, 'g', -1, 64)
		}
		if row.ScoreBPS != nil {
			score = strconv.FormatFloat(*row.ScoreBPS, 'g', -1, 64)
		}
		if row.Cost != nil {
			cost = text(row.Cost.RoundTripKopecks)
		}
		reasons := make([]string, len(row.Reasons))
		for i, r := range row.Reasons {
			reasons[i] = string(r)
		}
		warnings := make([]string, len(row.Warnings))
		for i, r := range row.Warnings {
			warnings[i] = string(r)
		}
		convention := ""
		if row.Ask != nil {
			convention = row.Ask.Convention
		}
		if err := w.Write([]string{csvSafe(snapshot.CaptureRunID), snapshot.CaptureAsOf.UTC().Format("2006-01-02T15:04:05Z"), snapshot.FactSetSHA256, snapshot.EngineVersion, csvSafe(snapshot.CoverageState), csvSafe(row.ISIN), csvSafe(row.InstrumentRef), strconv.FormatBool(row.Eligible), strconv.Itoa(row.Rank), strings.Join(reasons, "|"), strings.Join(warnings, "|"), ask, bid, text(row.LotSize), ytw, duration, gap, score, cost, snapshot.AnalysisInputSHA256, snapshot.ViewInputSHA256, snapshot.DecisionHorizon, text(snapshot.CommissionBPS), text(snapshot.EstimatedCouponTaxBPS), snapshot.AssumptionState, csvSafe(string(filtersJSON)), convention}); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}
