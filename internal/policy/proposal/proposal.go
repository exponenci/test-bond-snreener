// Package proposal applies deterministic portfolio gates to hypothetical trades.
package proposal

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"reflect"
	"sort"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/scenario"
)

const Version = "m5-proposal-policy-v1"

type Side string

const (
	Buy  Side = "BUY"
	Sell Side = "SELL"
)

type Trade struct {
	Side                 Side
	InstrumentRef        string
	IssuerRef            string
	GroupRef             string
	Sector               string
	Currency             string
	VerifiedReferenceRef string
	PriceKopecksPerLot   int64
	CommissionBPS        int64
	ImmediateTaxKopecks  int64
	QuoteAt              time.Time
	QuoteSourceRef       string
}

type Gates struct {
	AllAccountsComplete            bool
	Reconciled                     bool
	PendingOrdersKnown             bool
	NoPendingOrders                bool
	SnapshotFresh                  bool
	SourceCoverageComplete         bool
	EvidenceReviewed               bool
	GroupReviewed                  bool
	InvestorEligible               bool
	TradingEnabled                 bool
	TermsComplete                  bool
	LiquiditySourced               bool
	CostModelReviewed              bool
	MarginDisabled                 bool
	ShortDisabled                  bool
	FlowAdjustedHighWaterAvailable bool
	FlowAdjustedDrawdownBPS        int64
	HorizonExitVerified            bool
	HorizonExitEvidenceRef         string
	Synthetic                      bool
	EvidenceRefs                   []string
}

type Limits struct {
	StressLossBPS                  int64
	MinCashReserveBPS              int64
	MaxCorporateIssueBPS           int64
	MaxCorporateGroupBPS           int64
	MaxLegalIssuerBPS              int64
	MaxCorporateSectorBPS          int64
	MaxNonRUBBPS                   int64
	MaxWeightedDurationBPSYears    int64
	MaxLongDurationBPS             int64
	MaxVerifiedExitLongDurationBPS int64
	LongDurationThresholdBPSYears  int64
	MaxExitDays                    int64
	MaxParticipationBPS            int64
	MaxLiquidityAgeDays            int64
	MaxQuoteAgeSeconds             int64
	CommissionBPS                  int64
	MaxAlternativeAgeSeconds       int64
	MaxFlowAdjustedDrawdownBPS     int64
	MaxOFZDurationGapBPSYears      int64
}

func ConservativeLimits() Limits {
	return Limits{StressLossBPS: 500, MinCashReserveBPS: 1000, MaxCorporateIssueBPS: 200, MaxCorporateGroupBPS: 300, MaxLegalIssuerBPS: 300, MaxCorporateSectorBPS: 1500, MaxNonRUBBPS: 0, MaxWeightedDurationBPSYears: 10000, MaxLongDurationBPS: 0, MaxVerifiedExitLongDurationBPS: 500, LongDurationThresholdBPSYears: 30000, MaxExitDays: 5, MaxParticipationBPS: 1000, MaxLiquidityAgeDays: 7, MaxQuoteAgeSeconds: 300, CommissionBPS: 4, MaxAlternativeAgeSeconds: 86400, MaxFlowAdjustedDrawdownBPS: 500, MaxOFZDurationGapBPSYears: 2500}
}

type Alternative struct {
	Kind                         string
	TerminalNetKopecks           int64
	Priced                       bool
	SourceRef                    string
	AsOf                         time.Time
	Reason                       string
	Scenario                     *scenario.Portfolio
	DecisionCapitalKopecks       int64
	EntryDirtyPriceKopecksPerLot int64
	EntrySlippageKopecks         int64
	EntryTaxKopecks              int64
	FutureCostsKopecks           int64
	QuoteSourceRef               string
	CashflowSourceRef            string
	EligibilityVerified          bool
	LiquidityVerified            bool
	CostModelReviewed            bool
}

type Input struct {
	Current                    scenario.Portfolio
	Proposed                   scenario.Portfolio
	Trade                      Trade
	Gates                      Gates
	Limits                     Limits
	CurrentFutureCostsKopecks  int64
	ProposedFutureCostsKopecks int64
	CostModelRef               string
	Alternatives               []Alternative
}

type Result struct {
	Version                           string
	InputSHA256                       string
	TradeInstrumentRef                string
	Synthetic                         bool
	PolicyPass                        bool
	RecommendationAllowed             bool
	ReasonCodes                       []string
	CurrentBreachCodes                []string
	RiskReductionPreview              bool
	Current                           scenario.Result
	Proposed                          scenario.Result
	DecisionNAVKopecks                int64
	StressCapKopecks                  int64
	CombinedInterimLossKopecks        int64
	CombinedTerminalLossKopecks       int64
	BuyOrSellFeeKopecks               int64
	ProposedBaseTerminalNetKopecks    int64
	BestAlternativeKind               string
	BestAlternativeTerminalNetKopecks int64
	ImprovementKopecks                int64
	Alternatives                      []Alternative
	ConstraintSlackBPS                map[string]int64
}

// Evaluate validates a single rounded lot and rechecks every hard limit.
func Evaluate(in Input) (Result, error) {
	if !validLimits(in.Limits) || in.CurrentFutureCostsKopecks < 0 || in.ProposedFutureCostsKopecks < 0 || in.CostModelRef == "" {
		return Result{}, errors.New("invalid proposal limits or future cost model")
	}
	if len(in.Current.Positions) == 0 && in.CurrentFutureCostsKopecks != 0 {
		return Result{}, errors.New("uninvested cash cannot carry invented future costs")
	}
	if in.Current.AsOf.IsZero() || in.Current.Horizon.IsZero() || !in.Current.AsOf.Equal(in.Proposed.AsOf) || !in.Current.Horizon.Equal(in.Proposed.Horizon) || in.Current.VerifiedNAVKopecks <= 0 || in.Current.Synthetic != in.Proposed.Synthetic {
		return Result{}, errors.New("proposal snapshots do not share as-of, horizon, or synthetic state")
	}
	current, err := scenario.Evaluate(in.Current)
	if err != nil {
		return Result{}, err
	}
	proposed, err := scenario.Evaluate(in.Proposed)
	if err != nil {
		return Result{}, err
	}
	fee, err := checkOneLot(in)
	if err != nil {
		return Result{}, err
	}
	hash, err := inputHash(in)
	if err != nil {
		return Result{}, err
	}
	r := Result{Version: Version, InputSHA256: hash, TradeInstrumentRef: in.Trade.InstrumentRef, Synthetic: in.Current.Synthetic, Current: current, Proposed: proposed, DecisionNAVKopecks: in.Current.VerifiedNAVKopecks, BuyOrSellFeeKopecks: fee, ConstraintSlackBPS: map[string]int64{}}
	if in.Current.Synthetic || in.Gates.Synthetic {
		r.Synthetic = true
	}
	reasons := gateReasons(in)
	if in.Gates.Synthetic != in.Current.Synthetic {
		reasons = append(reasons, "SYNTHETIC_STATE_MISMATCH")
	}
	if in.Gates.FlowAdjustedDrawdownBPS < 0 || in.Gates.FlowAdjustedDrawdownBPS > in.Limits.MaxFlowAdjustedDrawdownBPS {
		reasons = append(reasons, "FLOW_ADJUSTED_DRAWDOWN_BREACH")
	}
	if in.Trade.QuoteAt.IsZero() || in.Trade.QuoteSourceRef == "" || in.Trade.QuoteAt.After(in.Current.AsOf) || in.Current.AsOf.Sub(in.Trade.QuoteAt) > time.Duration(in.Limits.MaxQuoteAgeSeconds)*time.Second {
		reasons = append(reasons, "QUOTE_STALE_OR_UNSOURCED")
	}
	if in.Proposed.MaxExitDays > in.Limits.MaxExitDays {
		reasons = append(reasons, "EXIT_WINDOW_EXCEEDS_LIMIT")
	}
	if in.Proposed.MaxLiquidityAgeDays > in.Limits.MaxLiquidityAgeDays || in.Proposed.MaxParticipationBPS > in.Limits.MaxParticipationBPS {
		reasons = append(reasons, "LIQUIDITY_POLICY_WINDOW_EXCEEDED")
	}
	if liquidityLimitBreach(in.Proposed, in.Limits) {
		reasons = append(reasons, "PORTFOLIO_LIQUIDITY_LIMIT_BREACH")
	}
	if distinctCorporateGroups(in.Proposed) > 1 {
		reasons = append(reasons, "COMMON_CREDIT_FACTOR_UNMODELED")
	}
	if proposed.NAVKopecks > current.NAVKopecks {
		reasons = append(reasons, "TRADE_CREATES_MARK_TO_MARKET_GAIN")
	}
	if in.Proposed.CashKopecks < minCash(in.Current.VerifiedNAVKopecks, in.Limits.MinCashReserveBPS) {
		reasons = append(reasons, "CASH_RESERVE_BREACH")
	}
	effectiveLimits := in.Limits
	if in.Trade.Side == Buy {
		for _, position := range in.Proposed.Positions {
			if position.InstrumentRef == in.Trade.InstrumentRef && position.DurationBPSYears > in.Limits.LongDurationThresholdBPSYears {
				if position.Maturity.After(in.Current.Horizon) && position.HorizonExitKopecks > 0 && position.ExitSourceRef != "" && in.Gates.HorizonExitVerified && in.Gates.HorizonExitEvidenceRef != "" {
					effectiveLimits.MaxLongDurationBPS = in.Limits.MaxVerifiedExitLongDurationBPS
				} else {
					reasons = append(reasons, "LONG_BUY_EXIT_UNVERIFIED")
				}
			}
		}
	}
	r.ConstraintSlackBPS, err = exposureSlack(in.Proposed, in.Current.VerifiedNAVKopecks, effectiveLimits)
	if err != nil {
		return Result{}, err
	}
	for code, slack := range r.ConstraintSlackBPS {
		if slack < 0 {
			reasons = append(reasons, code)
		}
	}
	cap, err := mulDivFloor(in.Current.VerifiedNAVKopecks, in.Limits.StressLossBPS, 10000)
	if err != nil {
		return Result{}, err
	}
	r.StressCapKopecks = cap
	currentBreaches := []string{}
	currentSlack, err := exposureSlack(in.Current, in.Current.VerifiedNAVKopecks, in.Limits)
	if err != nil {
		return Result{}, err
	}
	for code, slack := range currentSlack {
		if slack < 0 {
			currentBreaches = append(currentBreaches, code)
		}
	}
	if in.Current.CashKopecks < minCash(in.Current.VerifiedNAVKopecks, in.Limits.MinCashReserveBPS) {
		currentBreaches = append(currentBreaches, "CASH_RESERVE_BREACH")
	}
	if liquidityLimitBreach(in.Current, in.Limits) {
		currentBreaches = append(currentBreaches, "PORTFOLIO_LIQUIDITY_LIMIT_BREACH")
	}
	if distinctCorporateGroups(in.Current) > 1 {
		currentBreaches = append(currentBreaches, "COMMON_CREDIT_FACTOR_UNMODELED")
	}
	currentCombined, currentStressOK := combinedStress(current)
	currentInterimLoss, currentTerminalLoss := int64(0), int64(0)
	if currentStressOK {
		currentInterimLoss = shortfall(in.Current.VerifiedNAVKopecks, currentCombined.InterimWealthKopecks)
		currentTerminalNet, ok := subtract(currentCombined.TerminalWealthKopecks, in.CurrentFutureCostsKopecks)
		if !ok || currentTerminalNet < 0 {
			return Result{}, errors.New("current stressed costs exceed wealth or overflow")
		}
		currentTerminalLoss = shortfall(in.Current.VerifiedNAVKopecks, currentTerminalNet)
		if currentInterimLoss > cap {
			currentBreaches = append(currentBreaches, "INTERIM_STRESS_BUDGET_BREACH")
		}
		if currentTerminalLoss > cap {
			currentBreaches = append(currentBreaches, "TERMINAL_STRESS_BUDGET_BREACH")
		}
	}
	r.CurrentBreachCodes = uniqueSorted(currentBreaches)
	if len(r.CurrentBreachCodes) > 0 && in.Trade.Side == Buy {
		reasons = append(reasons, "CURRENT_PORTFOLIO_BREACH_BLOCKS_BUY")
	}
	combined, ok := combinedStress(proposed)
	if !ok {
		reasons = append(reasons, "COMBINED_STRESS_MISSING")
	} else {
		r.CombinedInterimLossKopecks = shortfall(in.Current.VerifiedNAVKopecks, combined.InterimWealthKopecks)
		terminalNet, ok := subtract(combined.TerminalWealthKopecks, in.ProposedFutureCostsKopecks)
		if !ok || terminalNet < 0 {
			return Result{}, errors.New("terminal costs exceed modeled wealth or overflow")
		}
		r.CombinedTerminalLossKopecks = shortfall(in.Current.VerifiedNAVKopecks, terminalNet)
		if r.CombinedInterimLossKopecks > cap {
			reasons = append(reasons, "INTERIM_STRESS_BUDGET_BREACH")
		}
		if r.CombinedTerminalLossKopecks > cap {
			reasons = append(reasons, "TERMINAL_STRESS_BUDGET_BREACH")
		}
		if len(r.CurrentBreachCodes) > 0 && in.Trade.Side == Sell && r.CombinedInterimLossKopecks <= currentInterimLoss && r.CombinedTerminalLossKopecks <= currentTerminalLoss && (r.CombinedInterimLossKopecks < currentInterimLoss || r.CombinedTerminalLossKopecks < currentTerminalLoss) {
			r.RiskReductionPreview = true
		}
	}
	currentNet, ok := subtract(current.BaseTerminalGrossKopecks, in.CurrentFutureCostsKopecks)
	if !ok || currentNet < 0 {
		return Result{}, errors.New("current terminal costs exceed wealth or overflow")
	}
	proposedNet, ok := subtract(proposed.BaseTerminalGrossKopecks, in.ProposedFutureCostsKopecks)
	if !ok || proposedNet < 0 {
		return Result{}, errors.New("proposed terminal costs exceed wealth or overflow")
	}
	r.ProposedBaseTerminalNetKopecks = proposedNet
	r.Alternatives = []Alternative{{Kind: "NO_TRADE", TerminalNetKopecks: currentNet, Priced: true, SourceRef: in.CostModelRef, AsOf: in.Current.AsOf}}
	if len(in.Current.Positions) == 0 {
		r.Alternatives = append(r.Alternatives, Alternative{Kind: "CASH", TerminalNetKopecks: in.Current.VerifiedNAVKopecks, Priced: true, SourceRef: "NO_INTEREST_ASSUMPTION", AsOf: in.Current.AsOf})
	} else {
		r.Alternatives = append(r.Alternatives, Alternative{Kind: "CASH", Reason: "FULL_LIQUIDATION_COSTS_UNPRICED"})
	}
	seen := map[string]bool{}
	for _, a := range in.Alternatives {
		if a.Kind != "OFZ" && a.Kind != "DEPOSIT" || seen[a.Kind] {
			return Result{}, errors.New("invalid or duplicate alternative")
		}
		seen[a.Kind] = true
		if a.Kind == "DEPOSIT" {
			a.Priced = false
			a.TerminalNetKopecks = 0
			a.Reason = "BANK_OFFER_TAX_AND_INSURANCE_UNVERIFIED"
		}
		if a.Kind == "OFZ" && a.Priced {
			if len(in.Current.Positions) > 0 {
				a.Priced = false
				a.Reason = "EXISTING_HOLDINGS_LIQUIDATION_UNPRICED"
			} else if a.SourceRef == "" || a.QuoteSourceRef == "" || a.CashflowSourceRef == "" || !a.EligibilityVerified || !a.LiquidityVerified || !a.CostModelReviewed || a.Scenario == nil || a.FutureCostsKopecks != 0 || a.DecisionCapitalKopecks != in.Current.VerifiedNAVKopecks || a.EntryDirtyPriceKopecksPerLot <= 0 || a.EntrySlippageKopecks != 0 || a.EntryTaxKopecks != 0 || a.AsOf.IsZero() || a.AsOf.After(in.Current.AsOf) || in.Current.AsOf.Sub(a.AsOf) > time.Duration(in.Limits.MaxAlternativeAgeSeconds)*time.Second {
				a.Priced = false
				a.Reason = "OFZ_EVIDENCE_OR_COSTS_UNVERIFIED"
			} else {
				p := *a.Scenario
				if !p.AsOf.Equal(in.Current.AsOf) || !p.Horizon.Equal(in.Current.Horizon) || p.Synthetic != in.Current.Synthetic || p.VerifiedNAVKopecks > in.Current.VerifiedNAVKopecks || len(p.Positions) == 0 {
					a.Priced = false
					a.Reason = "OFZ_PORTFOLIO_NOT_COMPARABLE"
				} else {
					allOFZ := true
					for _, position := range p.Positions {
						if !position.IsOFZ {
							allOFZ = false
						}
					}
					candidate := positionMap(in.Proposed.Positions)[in.Trade.InstrumentRef]
					matched := len(p.Positions) == 1 && absDiff(candidate.DurationBPSYears, p.Positions[0].DurationBPSYears) <= in.Limits.MaxOFZDurationGapBPSYears && containsRef(p.Positions[0].SourceRefs, a.QuoteSourceRef) && containsRef(p.Positions[0].SourceRefs, a.CashflowSourceRef)
					if !allOFZ || !matched || !ofzEntryCashMatches(in.Current.CashKopecks, p, a, in.Limits.CommissionBPS) {
						a.Priced = false
						a.Reason = "OFZ_BENCHMARK_NOT_DURATION_OR_SOURCE_MATCHED"
					} else {
						scenarioResult, e := scenario.Evaluate(p)
						if e != nil {
							a.Priced = false
							a.Reason = "OFZ_SCENARIO_INVALID"
						} else {
							value, ok := subtract(scenarioResult.BaseTerminalGrossKopecks, a.FutureCostsKopecks)
							if !ok || value < 0 {
								a.Priced = false
								a.Reason = "OFZ_COSTS_INVALID"
							} else {
								a.TerminalNetKopecks = value
							}
						}
					}
				}
			}
		}
		if a.Kind == "OFZ" && !a.Priced {
			reasons = append(reasons, "OFZ_ALTERNATIVE_UNVERIFIED")
		}
		r.Alternatives = append(r.Alternatives, a)
	}
	if !seen["OFZ"] || !pricedKind(r.Alternatives, "OFZ") {
		reasons = append(reasons, "OFZ_COMPARISON_UNAVAILABLE")
	}
	if !seen["DEPOSIT"] {
		r.Alternatives = append(r.Alternatives, Alternative{Kind: "DEPOSIT", Priced: false, Reason: "BANK_OFFER_TAX_AND_INSURANCE_UNVERIFIED"})
	}
	r.BestAlternativeKind = "NO_TRADE"
	r.BestAlternativeTerminalNetKopecks = currentNet
	for _, a := range r.Alternatives {
		if a.Priced && a.TerminalNetKopecks > r.BestAlternativeTerminalNetKopecks {
			r.BestAlternativeKind = a.Kind
			r.BestAlternativeTerminalNetKopecks = a.TerminalNetKopecks
		}
	}
	improvement, ok := subtract(proposedNet, r.BestAlternativeTerminalNetKopecks)
	if !ok {
		return Result{}, errors.New("comparison overflow")
	}
	r.ImprovementKopecks = improvement
	if improvement <= 0 {
		reasons = append(reasons, "NO_NET_BENEFIT_OVER_ALTERNATIVE")
	}
	r.ReasonCodes = uniqueSorted(reasons)
	r.PolicyPass = len(r.ReasonCodes) == 0
	// This milestone has synthetic fixtures only; live recommendation authority is not granted.
	r.RecommendationAllowed = false
	return r, nil
}

func validLimits(l Limits) bool {
	for _, v := range []int64{l.StressLossBPS, l.MinCashReserveBPS, l.MaxCorporateIssueBPS, l.MaxCorporateGroupBPS, l.MaxLegalIssuerBPS, l.MaxCorporateSectorBPS, l.MaxNonRUBBPS, l.MaxLongDurationBPS, l.MaxVerifiedExitLongDurationBPS, l.MaxFlowAdjustedDrawdownBPS, l.MaxParticipationBPS, l.CommissionBPS} {
		if v < 0 || v > 10000 {
			return false
		}
	}
	return l.StressLossBPS > 0 && l.MaxCorporateIssueBPS > 0 && l.MaxCorporateGroupBPS > 0 && l.MaxLegalIssuerBPS > 0 && l.MaxCorporateSectorBPS > 0 && l.MaxWeightedDurationBPSYears > 0 && l.LongDurationThresholdBPSYears > 0 && l.MaxExitDays > 0 && l.MaxParticipationBPS > 0 && l.MaxLiquidityAgeDays > 0 && l.MaxQuoteAgeSeconds > 0 && l.CommissionBPS > 0 && l.MaxAlternativeAgeSeconds > 0 && l.MaxOFZDurationGapBPSYears >= 0
}

func gateReasons(in Input) []string {
	g := in.Gates
	checks := []struct {
		pass bool
		code string
	}{{g.AllAccountsComplete, "ACCOUNTS_INCOMPLETE"}, {g.Reconciled, "PORTFOLIO_UNRECONCILED"}, {g.PendingOrdersKnown, "PENDING_ORDERS_UNKNOWN"}, {g.NoPendingOrders, "PENDING_ORDERS_PRESENT"}, {g.SnapshotFresh, "SNAPSHOT_STALE"}, {g.SourceCoverageComplete, "SOURCE_COVERAGE_INCOMPLETE"}, {g.EvidenceReviewed, "EVIDENCE_UNREVIEWED"}, {g.GroupReviewed, "GROUP_MAPPING_UNREVIEWED"}, {g.InvestorEligible, "INVESTOR_INELIGIBLE"}, {g.TradingEnabled, "TRADING_DISABLED"}, {g.TermsComplete, "TERMS_INCOMPLETE"}, {g.LiquiditySourced, "LIQUIDITY_UNSOURCED"}, {g.CostModelReviewed, "COST_MODEL_UNREVIEWED"}, {g.MarginDisabled, "MARGIN_NOT_DISABLED"}, {g.ShortDisabled, "SHORTS_NOT_DISABLED"}, {g.FlowAdjustedHighWaterAvailable, "FLOW_ADJUSTED_HIGH_WATER_UNAVAILABLE"}, {len(g.EvidenceRefs) > 0, "EVIDENCE_REFS_MISSING"}}
	var out []string
	for _, c := range checks {
		if !c.pass {
			out = append(out, c.code)
		}
	}
	return out
}

func combinedStress(r scenario.Result) (scenario.Outcome, bool) {
	for _, o := range r.Outcomes {
		if o.Shock.Code == "COMBINED_STRESS" {
			return o, true
		}
	}
	return scenario.Outcome{}, false
}
func inputHash(in Input) (string, error) {
	raw, err := json.Marshal(struct {
		PolicyVersion, ScenarioVersion string
		Input                          Input
	}{PolicyVersion: Version, ScenarioVersion: scenario.EngineVersion, Input: in})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
func pricedKind(a []Alternative, kind string) bool {
	for _, x := range a {
		if x.Kind == kind && x.Priced {
			return true
		}
	}
	return false
}
func containsRef(refs []string, target string) bool {
	for _, ref := range refs {
		if ref == target {
			return true
		}
	}
	return false
}
func absDiff(a, b int64) int64 {
	if a >= b {
		return a - b
	}
	return b - a
}
func uniqueSorted(in []string) []string {
	m := map[string]bool{}
	for _, s := range in {
		m[s] = true
	}
	out := make([]string, 0, len(m))
	for s := range m {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}
func shortfall(anchor, wealth int64) int64 {
	if wealth >= anchor {
		return 0
	}
	return anchor - wealth
}
func subtract(a, b int64) (int64, bool) {
	n := new(big.Int).Sub(big.NewInt(a), big.NewInt(b))
	return n.Int64(), n.IsInt64()
}
func minCash(nav, bps int64) int64 { n, _ := mulDivCeil(nav, bps, 10000); return n }
func mulDivFloor(a, b, d int64) (int64, error) {
	n := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	n.Quo(n, big.NewInt(d))
	if !n.IsInt64() {
		return 0, errors.New("policy arithmetic overflow")
	}
	return n.Int64(), nil
}
func mulDivCeil(a, b, d int64) (int64, error) {
	n := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	n.Add(n, big.NewInt(d-1))
	n.Quo(n, big.NewInt(d))
	if !n.IsInt64() {
		return 0, errors.New("policy arithmetic overflow")
	}
	return n.Int64(), nil
}

func checkOneLot(in Input) (int64, error) {
	t := in.Trade
	if t.Side != Buy && t.Side != Sell || t.InstrumentRef == "" || t.IssuerRef == "" || t.GroupRef == "" || t.Sector == "" || t.Currency == "" || t.VerifiedReferenceRef == "" || t.PriceKopecksPerLot <= 0 || t.CommissionBPS != in.Limits.CommissionBPS || t.ImmediateTaxKopecks < 0 {
		return 0, errors.New("invalid one-lot trade")
	}
	fee, err := mulDivCeil(t.PriceKopecksPerLot, t.CommissionBPS, 10000)
	if err != nil {
		return 0, err
	}
	old := positionMap(in.Current.Positions)
	next := positionMap(in.Proposed.Positions)
	for id, position := range old {
		other, ok := next[id]
		if id != t.InstrumentRef && (!ok || !reflect.DeepEqual(position, other)) {
			return 0, errors.New("non-traded position changed")
		}
	}
	for id := range next {
		if id != t.InstrumentRef {
			if _, ok := old[id]; !ok {
				return 0, errors.New("unexpected position added")
			}
		}
	}
	before, beforeOK := old[t.InstrumentRef]
	after, afterOK := next[t.InstrumentRef]
	checkReference := func(p scenario.Position) bool {
		return p.InstrumentRef == t.InstrumentRef && p.IssuerRef == t.IssuerRef && p.GroupRef == t.GroupRef && p.Sector == t.Sector && p.Currency == t.Currency
	}
	if beforeOK && !checkReference(before) || afterOK && !checkReference(after) {
		return 0, errors.New("trade conflicts with verified instrument reference")
	}
	if !beforeOK && t.Side != Buy || !afterOK && t.Side != Sell {
		return 0, errors.New("one-lot side inconsistent with positions")
	}
	var oldLots, newLots int64
	if beforeOK {
		oldLots = before.Lots
	}
	if afterOK {
		newLots = after.Lots
	}
	if t.Side == Buy && newLots != oldLots+1 || t.Side == Sell && oldLots != newLots+1 {
		return 0, errors.New("trade must change exactly one lot")
	}
	if beforeOK && afterOK && !samePerLot(before, after) {
		return 0, errors.New("traded position terms or per-lot values changed")
	}
	if t.Side == Buy {
		due := new(big.Int).Add(big.NewInt(t.PriceKopecksPerLot), big.NewInt(fee))
		due.Add(due, big.NewInt(t.ImmediateTaxKopecks))
		if !due.IsInt64() || new(big.Int).Sub(big.NewInt(in.Current.CashKopecks), due).Cmp(big.NewInt(in.Proposed.CashKopecks)) != 0 {
			return 0, errors.New("buy cash does not equal dirty quote plus costs")
		}
	} else {
		proceeds := new(big.Int).Sub(big.NewInt(t.PriceKopecksPerLot), big.NewInt(fee))
		proceeds.Sub(proceeds, big.NewInt(t.ImmediateTaxKopecks))
		if proceeds.Sign() < 0 || !proceeds.IsInt64() || new(big.Int).Add(big.NewInt(in.Current.CashKopecks), proceeds).Cmp(big.NewInt(in.Proposed.CashKopecks)) != 0 {
			return 0, errors.New("sell cash does not equal dirty quote less costs")
		}
	}
	return fee, nil
}

func positionMap(positions []scenario.Position) map[string]scenario.Position {
	out := map[string]scenario.Position{}
	for _, p := range positions {
		out[p.InstrumentRef] = p
	}
	return out
}

func samePerLot(a, b scenario.Position) bool {
	ma, mb := a, b
	ma.Lots = 0
	mb.Lots = 0
	ma.CurrentValueKopecks = 0
	mb.CurrentValueKopecks = 0
	ma.FutureReceiptsKopecks = 0
	mb.FutureReceiptsKopecks = 0
	ma.HorizonExitKopecks = 0
	mb.HorizonExitKopecks = 0
	ma.PrincipalRiskKopecks = 0
	mb.PrincipalRiskKopecks = 0
	ma.DV01KopecksPerBP = 0
	mb.DV01KopecksPerBP = 0
	ma.ExitDV01KopecksPerBP = 0
	mb.ExitDV01KopecksPerBP = 0
	ma.BaseLiquidationDays = 0
	mb.BaseLiquidationDays = 0
	ma.LiquidityAsOf = time.Time{}
	mb.LiquidityAsOf = time.Time{}
	ma.LiquiditySourceRef = ""
	mb.LiquiditySourceRef = ""
	if !reflect.DeepEqual(ma, mb) {
		return false
	}
	if b.LiquidityAsOf.Before(a.LiquidityAsOf) {
		return false
	}
	if b.Lots > a.Lots {
		minimum := new(big.Int).Mul(big.NewInt(a.BaseLiquidationDays), big.NewInt(b.Lots))
		minimum.Add(minimum, big.NewInt(a.Lots-1))
		minimum.Quo(minimum, big.NewInt(a.Lots))
		if !minimum.IsInt64() || b.BaseLiquidationDays < minimum.Int64() {
			return false
		}
	}
	for _, pair := range [][2]int64{{a.CurrentValueKopecks, b.CurrentValueKopecks}, {a.FutureReceiptsKopecks, b.FutureReceiptsKopecks}, {a.HorizonExitKopecks, b.HorizonExitKopecks}, {a.PrincipalRiskKopecks, b.PrincipalRiskKopecks}, {a.DV01KopecksPerBP, b.DV01KopecksPerBP}, {a.ExitDV01KopecksPerBP, b.ExitDV01KopecksPerBP}} {
		left := new(big.Int).Mul(big.NewInt(pair[0]), big.NewInt(b.Lots))
		right := new(big.Int).Mul(big.NewInt(pair[1]), big.NewInt(a.Lots))
		if left.Cmp(right) != 0 {
			return false
		}
	}
	return true
}

func liquidityLimitBreach(p scenario.Portfolio, l Limits) bool {
	if p.MaxExitDays > l.MaxExitDays || p.MaxParticipationBPS > l.MaxParticipationBPS || p.MaxLiquidityAgeDays > l.MaxLiquidityAgeDays {
		return true
	}
	for _, x := range p.Positions {
		if x.BaseLiquidationDays > l.MaxExitDays || x.BaseParticipationBPS > l.MaxParticipationBPS {
			return true
		}
	}
	return false
}

func distinctCorporateGroups(p scenario.Portfolio) int {
	groups := map[string]bool{}
	for _, x := range p.Positions {
		if !x.IsOFZ {
			groups[x.GroupRef] = true
		}
	}
	return len(groups)
}

func ofzEntryCashMatches(currentCash int64, p scenario.Portfolio, a Alternative, commissionBPS int64) bool {
	if len(p.Positions) != 1 || a.DecisionCapitalKopecks <= 0 || a.EntryDirtyPriceKopecksPerLot <= 0 {
		return false
	}
	gross := new(big.Int).Mul(big.NewInt(a.EntryDirtyPriceKopecksPerLot), big.NewInt(p.Positions[0].Lots))
	fee := new(big.Int).Mul(new(big.Int).Set(gross), big.NewInt(commissionBPS))
	fee.Add(fee, big.NewInt(9999)).Quo(fee, big.NewInt(10000))
	due := new(big.Int).Add(gross, fee)
	due.Add(due, big.NewInt(a.EntrySlippageKopecks))
	due.Add(due, big.NewInt(a.EntryTaxKopecks))
	remaining := new(big.Int).Sub(big.NewInt(currentCash), due)
	return remaining.IsInt64() && remaining.Int64() == p.CashKopecks && big.NewInt(p.Positions[0].CurrentValueKopecks).Cmp(gross) == 0
}

func exposureSlack(p scenario.Portfolio, nav int64, l Limits) (map[string]int64, error) {
	issue := map[string]*big.Int{}
	issuer := map[string]*big.Int{}
	group := map[string]*big.Int{}
	sector := map[string]*big.Int{}
	nonRUB, longValue := new(big.Int), new(big.Int)
	weighted := new(big.Int)
	for _, x := range p.Positions {
		value := big.NewInt(x.CurrentValueKopecks)
		weighted.Add(weighted, new(big.Int).Mul(value, big.NewInt(x.DurationBPSYears)))
		if x.Currency != "RUB" {
			nonRUB.Add(nonRUB, value)
		}
		if x.DurationBPSYears > l.LongDurationThresholdBPSYears {
			longValue.Add(longValue, value)
		}
		if !x.IsOFZ {
			if x.IssuerRef == "" || x.GroupRef == "" || x.Sector == "" {
				return nil, errors.New("corporate issuer/group/sector missing")
			}
			addMap(issue, x.InstrumentRef, value)
			addMap(issuer, x.IssuerRef, value)
			addMap(group, x.GroupRef, value)
			addMap(sector, x.Sector, value)
		}
	}
	slack := map[string]int64{}
	check := func(name string, amount *big.Int, limit int64) error {
		n := new(big.Int).Mul(amount, big.NewInt(10000))
		n.Add(n, big.NewInt(nav-1))
		n.Quo(n, big.NewInt(nav))
		if !n.IsInt64() {
			return errors.New("exposure overflow")
		}
		slack[name] = limit - n.Int64()
		return nil
	}
	for _, m := range []struct {
		name   string
		groups map[string]*big.Int
		limit  int64
	}{{"ISSUE_LIMIT_BREACH", issue, l.MaxCorporateIssueBPS}, {"ISSUER_LIMIT_BREACH", issuer, l.MaxLegalIssuerBPS}, {"GROUP_LIMIT_BREACH", group, l.MaxCorporateGroupBPS}, {"SECTOR_LIMIT_BREACH", sector, l.MaxCorporateSectorBPS}} {
		minSlack := m.limit
		for _, amount := range m.groups {
			if err := check(m.name, amount, m.limit); err != nil {
				return nil, err
			}
			if slack[m.name] < minSlack {
				minSlack = slack[m.name]
			}
		}
		slack[m.name] = minSlack
	}
	if err := check("NON_RUB_LIMIT_BREACH", nonRUB, l.MaxNonRUBBPS); err != nil {
		return nil, err
	}
	if err := check("LONG_DURATION_LIMIT_BREACH", longValue, l.MaxLongDurationBPS); err != nil {
		return nil, err
	}
	weighted.Add(weighted, big.NewInt(nav-1))
	weighted.Quo(weighted, big.NewInt(nav))
	if !weighted.IsInt64() {
		return nil, errors.New("duration exposure overflow")
	}
	slack["WEIGHTED_DURATION_BREACH"] = l.MaxWeightedDurationBPSYears - weighted.Int64()
	return slack, nil
}

func addMap(m map[string]*big.Int, key string, value *big.Int) {
	if m[key] == nil {
		m[key] = new(big.Int)
	}
	m[key].Add(m[key], value)
}
