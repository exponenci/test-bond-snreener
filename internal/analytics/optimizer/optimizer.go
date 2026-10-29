// Package optimizer compares bounded, lot-rounded synthetic research portfolios.
// It has no order or live recommendation interface.
package optimizer

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/dated"
	"github.com/sigaziev/bond-screener/internal/analytics/scenario"
	"github.com/sigaziev/bond-screener/internal/policy/proposal"
)

const Version = "m5b-synthetic-optimizer-v1"

// Instrument contains one-lot economics. Receipts include principal and coupon;
// the reviewed future tax and exit costs are separately deducted exactly once.
type Instrument struct {
	Position               scenario.Position `json:"position"`
	CurrentLots            int64             `json:"current_lots"`
	MaxLots                int64             `json:"max_lots"`
	AvailableSellLots      int64             `json:"available_sell_lots"`
	BidCleanKopecks        int64             `json:"bid_clean_kopecks"`
	AskCleanKopecks        int64             `json:"ask_clean_kopecks"`
	AccruedKopecks         int64             `json:"accrued_kopecks"`
	BuySlippageKopecks     int64             `json:"buy_slippage_kopecks"`
	SellSlippageKopecks    int64             `json:"sell_slippage_kopecks"`
	TaxBasisKopecks        int64             `json:"tax_basis_kopecks"`
	FuturePrincipalKopecks int64             `json:"future_principal_kopecks"`
	FutureCouponKopecks    int64             `json:"future_coupon_kopecks"`
	FutureTaxKopecks       int64             `json:"future_tax_kopecks"`
	FutureExitCostKopecks  int64             `json:"future_exit_cost_kopecks"`
	QuoteAsOf              time.Time         `json:"quote_as_of"`
	QuoteSourceRef         string            `json:"quote_source_ref"`
	TermsSourceRef         string            `json:"terms_source_ref"`
	TaxSourceRef           string            `json:"tax_source_ref"`
	CostSourceRef          string            `json:"cost_source_ref"`
	ReferenceSourceRef     string            `json:"reference_source_ref"`
	BuyDepthLots           int64             `json:"buy_depth_lots"`
	SellDepthLots          int64             `json:"sell_depth_lots"`
	TurnoverLotsPerDay     int64             `json:"turnover_lots_per_day"`
	DepthAsOf              time.Time         `json:"depth_as_of"`
	DepthSourceRef         string            `json:"depth_source_ref"`
	Eligible               bool              `json:"eligible"`
}

type Deposit struct {
	AsOf                          time.Time `json:"as_of"`
	SourceRef                     string    `json:"source_ref"`
	BankRef                       string    `json:"bank_ref"`
	RateBPS                       int64     `json:"rate_bps"`
	Maturity                      time.Time `json:"maturity"`
	EarlyWithdrawalTermsRef       string    `json:"early_withdrawal_terms_ref"`
	OwnerBankExposureRef          string    `json:"owner_bank_exposure_ref"`
	InsuranceReviewRef            string    `json:"insurance_review_ref"`
	AggregateTaxRef               string    `json:"aggregate_tax_ref"`
	ExistingBankExposureKopecks   int64     `json:"existing_bank_exposure_kopecks"`
	VerifiedInsuranceLimitKopecks int64     `json:"verified_insurance_limit_kopecks"`
	OtherInterest2027Kopecks      int64     `json:"other_interest_2027_kopecks"`
	ExemptInterest2027Kopecks     int64     `json:"exempt_interest_2027_kopecks"`
	InterestPaymentAtMaturity     bool      `json:"interest_payment_at_maturity"`
}

type Input struct {
	CaptureRef   string             `json:"capture_ref"`
	PortfolioRef string             `json:"portfolio_ref"`
	CostModelRef string             `json:"cost_model_ref"`
	Current      scenario.Portfolio `json:"current"`
	Gates        proposal.Gates     `json:"gates"`
	Limits       proposal.Limits    `json:"limits"`
	Instruments  []Instrument       `json:"instruments"`
	Deposit      *Deposit           `json:"deposit,omitempty"`
	MaxStates    int64              `json:"max_states"`
	datedProofs  map[string]dated.Verified
	datedHash    string
}

type Trade struct {
	InstrumentRef           string        `json:"instrument_ref"`
	Side                    proposal.Side `json:"side"`
	Lots                    int64         `json:"lots"`
	DirtyPriceKopecksPerLot int64         `json:"dirty_price_kopecks_per_lot"`
	SlippageKopecks         int64         `json:"slippage_kopecks"`
	FeeKopecks              int64         `json:"fee_kopecks"`
	TaxKopecks              int64         `json:"tax_kopecks"`
	QuoteAsOf               time.Time     `json:"quote_as_of"`
	QuoteSourceRef          string        `json:"quote_source_ref"`
}

type PortfolioView struct {
	Lots                        map[string]int64  `json:"lots"`
	CashKopecks                 int64             `json:"cash_kopecks"`
	NAVKopecks                  int64             `json:"nav_kopecks"`
	BaseTerminalNetKopecks      int64             `json:"base_terminal_net_kopecks"`
	CombinedInterimLossKopecks  int64             `json:"combined_interim_loss_kopecks"`
	CombinedTerminalLossKopecks int64             `json:"combined_terminal_loss_kopecks"`
	ConstraintSlackBPS          map[string]int64  `json:"constraint_slack_bps"`
	ConstraintSlackUnits        map[string]string `json:"constraint_slack_units"`
	Trades                      []Trade           `json:"trades"`
	TurnoverKopecks             int64             `json:"turnover_kopecks"`
}

type Alternative struct {
	Kind               string `json:"kind"`
	Priced             bool   `json:"priced"`
	TerminalNetKopecks int64  `json:"terminal_net_kopecks,omitempty"`
	Reason             string `json:"reason,omitempty"`
	SourceRef          string `json:"source_ref,omitempty"`
}

type Result struct {
	Version               string        `json:"version"`
	InputSHA256           string        `json:"input_sha256"`
	ResultSHA256          string        `json:"result_sha256"`
	State                 string        `json:"state"`
	Synthetic             bool          `json:"synthetic"`
	RecommendationAllowed bool          `json:"recommendation_allowed"`
	ReasonCodes           []string      `json:"reason_codes"`
	Confidence            string        `json:"confidence"`
	Current               PortfolioView `json:"current"`
	Greedy                PortfolioView `json:"greedy"`
	Proposed              PortfolioView `json:"proposed"`
	Alternatives          []Alternative `json:"alternatives"`
	BestAlternativeKind   string        `json:"best_alternative_kind"`
	ImprovementKopecks    int64         `json:"improvement_kopecks"`
	StatesEvaluated       int64         `json:"states_evaluated"`
	OneBPSCostCheckPass   bool          `json:"one_bps_cost_check_pass"`
	PerturbationReason    string        `json:"perturbation_reason,omitempty"`
}

// Evaluate is deliberately bounded. Every enumerated vector is rebuilt from
// immutable one-lot inputs and checked after rounding, including both stress gates.
func Evaluate(in Input) (Result, error) {
	if in.datedProofs != nil {
		return Result{}, errors.New("dated inputs require EvaluateDated")
	}
	return evaluate(in)
}

func evaluate(in Input) (Result, error) {
	if err := validate(in); err != nil {
		return Result{}, err
	}
	raw, _ := json.Marshal(struct {
		Version string
		Input   Input
	}{Version, in})
	h := sha256.Sum256(raw)
	r := Result{Version: Version, InputSHA256: hex.EncodeToString(h[:]), State: "ABSTAIN", Synthetic: true, Confidence: "SYNTHETIC_ONLY", ReasonCodes: []string{}, Alternatives: []Alternative{}}
	if in.datedProofs != nil {
		r.Version, r.InputSHA256 = DatedVersion, in.datedHash
	}
	for _, c := range gateCodes(in.Gates, in.Limits) {
		r.ReasonCodes = append(r.ReasonCodes, c)
	}
	currentLots := make([]int64, len(in.Instruments))
	for i, x := range in.Instruments {
		currentLots[i] = x.CurrentLots
	}
	current, ok, reason := build(in, currentLots, 0)
	if !ok {
		if reason == "HARD_LIMIT_BREACH" {
			r.Current = current
			r.Greedy = current
			r.Proposed = current
			r.ReasonCodes = append(r.ReasonCodes, "CURRENT_PORTFOLIO_POLICY_BREACH")
			r.ReasonCodes = unique(r.ReasonCodes)
			return finalize(r), nil
		}
		return Result{}, fmt.Errorf("current portfolio invalid: %s", reason)
	}
	r.Current = current
	r.Greedy = current
	r.Proposed = current
	r.Alternatives = append(r.Alternatives, Alternative{Kind: "NO_TRADE", Priced: true, TerminalNetKopecks: current.BaseTerminalNetKopecks, SourceRef: in.CostModelRef})
	cash := cashAlternative(in)
	r.Alternatives = append(r.Alternatives, cash)
	r.Alternatives = append(r.Alternatives, depositAlternative(in, cash))
	ofz := ofzAlternative(in, current)
	r.Alternatives = append(r.Alternatives, ofz)
	bestAlternative := r.Alternatives[0]
	for _, a := range r.Alternatives {
		if a.Priced && a.TerminalNetKopecks > bestAlternative.TerminalNetKopecks {
			bestAlternative = a
		}
	}
	r.BestAlternativeKind = bestAlternative.Kind
	if len(r.ReasonCodes) > 0 {
		r.ReasonCodes = unique(r.ReasonCodes)
		return finalize(r), nil
	}
	if !currentPass(in, current) {
		r.ReasonCodes = []string{"CURRENT_PORTFOLIO_POLICY_BREACH"}
		return finalize(r), nil
	}
	// The baseline adds the best feasible one-lot improvement at each step.
	greedyLots := append([]int64(nil), currentLots...)
	greedy := current
	for {
		best := greedy
		var next []int64
		for i, x := range in.Instruments {
			if x.Position.IsOFZ {
				continue
			}
			for _, d := range []int64{-1, 1} {
				if greedyLots[i]+d < 0 || greedyLots[i]+d > x.MaxLots {
					continue
				}
				trial := append([]int64(nil), greedyLots...)
				trial[i] += d
				p, pass, _ := build(in, trial, 0)
				if pass && (p.BaseTerminalNetKopecks > best.BaseTerminalNetKopecks || next != nil && p.BaseTerminalNetKopecks == best.BaseTerminalNetKopecks && lessLots(p.Lots, best.Lots)) {
					best, next = p, trial
				}
			}
		}
		if next == nil {
			break
		}
		greedy, greedyLots = best, next
	}
	r.Greedy = greedy
	chosen := current
	lots := make([]int64, len(in.Instruments))
	var walk func(int)
	walk = func(i int) {
		if i == len(lots) {
			r.StatesEvaluated++
			p, pass, _ := build(in, lots, 0)
			if pass && (p.BaseTerminalNetKopecks > chosen.BaseTerminalNetKopecks || p.BaseTerminalNetKopecks == chosen.BaseTerminalNetKopecks && lessLots(p.Lots, chosen.Lots)) {
				chosen = p
			}
			return
		}
		if in.Instruments[i].Position.IsOFZ {
			lots[i] = in.Instruments[i].CurrentLots
			walk(i + 1)
			return
		}
		for n := int64(0); n <= in.Instruments[i].MaxLots; n++ {
			lots[i] = n
			walk(i + 1)
		}
	}
	walk(0)
	r.Proposed = chosen
	r.Alternatives[3] = ofzAlternative(in, chosen)
	if len(chosen.Trades) > 0 && !r.Alternatives[3].Priced {
		r.ReasonCodes = append(r.ReasonCodes, "OFZ_COMPARISON_UNAVAILABLE")
	}
	bestAlternative = r.Alternatives[0]
	for _, a := range r.Alternatives {
		if a.Priced && a.TerminalNetKopecks > bestAlternative.TerminalNetKopecks {
			bestAlternative = a
		}
	}
	r.BestAlternativeKind = bestAlternative.Kind
	var improvementOK bool
	r.ImprovementKopecks, improvementOK = sum(chosen.BaseTerminalNetKopecks, -bestAlternative.TerminalNetKopecks)
	if !improvementOK {
		return Result{}, errors.New("objective improvement overflow")
	}
	if r.ImprovementKopecks <= 0 || len(chosen.Trades) == 0 {
		r.ReasonCodes = append(r.ReasonCodes, "NO_NET_BENEFIT_OVER_ALTERNATIVE")
	}
	// A one-basis-point higher fee and slippage on every leg is a deterministic
	// robustness check. It can only lower net wealth; a flip to no-trade abstains.
	stressed, stable, _ := build(in, lotsFor(in, chosen), 1)
	stable = stable && stressed.BaseTerminalNetKopecks > bestAlternative.TerminalNetKopecks
	r.OneBPSCostCheckPass = stable
	if !stable && len(chosen.Trades) > 0 {
		r.PerturbationReason = "ONE_BPS_COST_PERTURBATION_FLIPS_DECISION"
		r.ReasonCodes = append(r.ReasonCodes, r.PerturbationReason)
	}
	if len(r.ReasonCodes) == 0 {
		r.State = "SYNTHETIC_RESEARCH_PREVIEW"
	}
	r.ReasonCodes = unique(r.ReasonCodes)
	return finalize(r), nil
}

func finalize(r Result) Result {
	raw, _ := json.Marshal(r)
	h := sha256.Sum256(raw)
	r.ResultSHA256 = hex.EncodeToString(h[:])
	return r
}

func validate(in Input) error {
	if in.CaptureRef == "" || in.PortfolioRef == "" || in.CostModelRef == "" || !in.Current.Synthetic || !in.Gates.Synthetic || in.Current.VerifiedNAVKopecks <= 0 || in.Current.Horizon.Format("2006-01-02") != "2027-12-31" || len(in.Instruments) == 0 || len(in.Instruments) > 8 || in.MaxStates <= 0 || in.MaxStates > 1000000 || in.Limits != proposal.ConservativeLimits() || in.Current.MaxExitDays > in.Limits.MaxExitDays || in.Current.MaxLiquidityAgeDays > in.Limits.MaxLiquidityAgeDays || in.Current.MaxParticipationBPS > in.Limits.MaxParticipationBPS {
		return errors.New("optimizer requires pinned reconciled synthetic research inputs and conservative limits")
	}
	states := int64(1)
	seen := map[string]bool{}
	expected := map[string]scenario.Position{}
	for _, p := range in.Current.Positions {
		if seen[p.InstrumentRef] {
			return errors.New("duplicate current position")
		}
		seen[p.InstrumentRef] = true
		expected[p.InstrumentRef] = p
	}
	seen = map[string]bool{}
	for _, x := range in.Instruments {
		id := x.Position.InstrumentRef
		if id == "" || seen[id] || x.CurrentLots < 0 || x.MaxLots < x.CurrentLots || x.MaxLots > 100 || x.AvailableSellLots < x.CurrentLots || x.BidCleanKopecks <= 0 || x.AskCleanKopecks < x.BidCleanKopecks || x.AccruedKopecks < 0 || x.BuySlippageKopecks < 0 || x.SellSlippageKopecks < 0 || x.TaxBasisKopecks < 0 || x.FuturePrincipalKopecks < 0 || x.FutureCouponKopecks < 0 || x.FutureTaxKopecks < 0 || x.FutureExitCostKopecks < 0 || x.QuoteSourceRef == "" || x.TermsSourceRef == "" || x.TaxSourceRef == "" || x.CostSourceRef == "" || x.ReferenceSourceRef == "" || x.QuoteAsOf.IsZero() || x.QuoteAsOf.After(in.Current.AsOf) || in.Current.AsOf.Sub(x.QuoteAsOf) > time.Duration(in.Limits.MaxQuoteAgeSeconds)*time.Second || x.BuyDepthLots < 0 || x.SellDepthLots < 0 || x.TurnoverLotsPerDay <= 0 || x.DepthSourceRef == "" || x.DepthAsOf.IsZero() || x.DepthAsOf.After(in.Current.AsOf) || in.Current.AsOf.Sub(x.DepthAsOf) > time.Duration(in.Limits.MaxQuoteAgeSeconds)*time.Second || !x.Eligible || x.Position.Lots != 1 {
			return fmt.Errorf("unpriced or invalid instrument %q", id)
		}
		if !containsRef(x.Position.SourceRefs, x.QuoteSourceRef) || !containsRef(x.Position.SourceRefs, x.TermsSourceRef) || !containsRef(x.Position.SourceRefs, x.DepthSourceRef) || !containsRef(x.Position.SourceRefs, x.Position.LiquiditySourceRef) || x.Position.Maturity.After(in.Current.Horizon) && in.datedProofs == nil {
			return errors.New("position source lineage or horizon exit costs unverified")
		}
		receipts, receiptsOK := sum(x.FuturePrincipalKopecks, x.FutureCouponKopecks)
		if !receiptsOK || receipts != x.Position.FutureReceiptsKopecks {
			return errors.New("future receipts do not reconcile")
		}
		if in.datedProofs != nil {
			proof, ok := in.datedProofs[id]
			if !ok {
				return errors.New("dated instrument proof missing")
			}
			projection, err := proof.Projection()
			if err != nil || x.FuturePrincipalKopecks != projection.PrincipalCashKopecks || x.FutureCouponKopecks != projection.CouponKopecks || x.FutureTaxKopecks != projection.ProvisionalTaxKopecks || x.FutureExitCostKopecks != projection.ExitFeeKopecks+projection.ExitSlippageKopecks || x.Position.FutureReceiptsKopecks != projection.ReceiptsKopecks || x.Position.HorizonExitKopecks != projection.ExitGrossKopecks || x.Position.ExitStressKopecks != projection.ExitStressKopecks || x.Position.ResidualPrincipalKopecks != projection.ResidualPrincipalKopecks || x.Position.DatedProjectionSHA256 != projection.ResultSHA256 || x.TermsSourceRef != projection.TermsSourceRef || !x.Position.Maturity.After(in.Current.Horizon) && projection.ResidualPrincipalKopecks > 0 {
				return errors.New("dated aggregates or source lineage differ from projection")
			}
		} else {
			gain, gainOK := sum(x.FuturePrincipalKopecks, -x.TaxBasisKopecks)
			if gain < 0 {
				gain = 0
			}
			taxable, taxableOK := sum(x.FutureCouponKopecks, gain)
			futureTax, taxOK := bpsCeil(taxable, 1500)
			if !gainOK || !taxableOK || !taxOK || futureTax != x.FutureTaxKopecks {
				return errors.New("provisional tax does not reconcile")
			}
		}
		seen[id] = true
		if x.CurrentLots > 0 {
			old, ok := expected[id]
			if !ok || !equalScaled(old, x.Position, x.CurrentLots) {
				return errors.New("current holding differs from pinned one-lot input")
			}
		} else if _, ok := expected[id]; ok {
			return errors.New("current lots mismatch")
		}
		bid, ok := sum(x.BidCleanKopecks, x.AccruedKopecks)
		if !ok {
			return errors.New("dirty bid overflow")
		}
		ask, ok := sum(x.AskCleanKopecks, x.AccruedKopecks)
		if !ok || x.Position.CurrentValueKopecks < bid || x.Position.CurrentValueKopecks > ask {
			return errors.New("mark outside sourced dirty spread")
		}
		if x.CurrentLots == 0 && x.TaxBasisKopecks != ask || x.CurrentLots > 0 && x.MaxLots > x.CurrentLots {
			return errors.New("new-lot tax basis must equal dirty acquisition ask; mixed historical lots unsupported")
		}
		exitDuration := x.Position.DurationBPSYears
		if in.datedProofs != nil {
			proof, ok := in.datedProofs[x.Position.InstrumentRef]
			if !ok {
				return errors.New("dated risk proof missing")
			}
			projection, err := proof.Projection()
			if err != nil || x.Position.DurationBPSYears != projection.DurationBPSYears || x.Position.DV01KopecksPerBP != projection.DV01KopecksPerBP || x.Position.ExitDV01KopecksPerBP != projection.ExitDV01KopecksPerBP {
				return errors.New("dated risk differs from source projection")
			}
			exitDuration = projection.ExitDurationBPSYears
		}
		if !adequateDV01(x.Position.CurrentValueKopecks, x.Position.DurationBPSYears, x.Position.DV01KopecksPerBP) || x.Position.HorizonExitKopecks > 0 && !adequateDV01(x.Position.HorizonExitKopecks, exitDuration, x.Position.ExitDV01KopecksPerBP) {
			return errors.New("duration and DV01 sensitivity inconsistent")
		}
		if !x.Position.IsOFZ {
			if states > in.MaxStates/(x.MaxLots+1) {
				return errors.New("optimizer state limit exceeded")
			}
			states *= x.MaxLots + 1
		}
	}
	if len(expected) != countHeld(in.Instruments) {
		return errors.New("current holdings absent from universe")
	}
	var err error
	if in.datedProofs != nil {
		_, err = scenario.EvaluateDated(in.Current, in.datedProofs)
	} else {
		_, err = scenario.Evaluate(in.Current)
	}
	return err
}

func countHeld(xs []Instrument) int {
	n := 0
	for _, x := range xs {
		if x.CurrentLots > 0 {
			n++
		}
	}
	return n
}
func equalScaled(actual, unit scenario.Position, n int64) bool {
	p, ok := scale(unit, n)
	if !ok {
		return false
	}
	rawA, _ := json.Marshal(actual)
	rawP, _ := json.Marshal(p)
	return string(rawA) == string(rawP)
}
func gateCodes(g proposal.Gates, l proposal.Limits) []string {
	out := []string{}
	checks := []struct {
		ok   bool
		code string
	}{{g.AllAccountsComplete, "ACCOUNTS_INCOMPLETE"}, {g.Reconciled, "PORTFOLIO_UNRECONCILED"}, {g.PendingOrdersKnown, "PENDING_ORDERS_UNKNOWN"}, {g.NoPendingOrders, "PENDING_ORDERS_PRESENT"}, {g.SnapshotFresh, "SNAPSHOT_STALE"}, {g.SourceCoverageComplete, "SOURCE_COVERAGE_INCOMPLETE"}, {g.EvidenceReviewed, "EVIDENCE_UNREVIEWED"}, {g.GroupReviewed, "GROUP_MAPPING_UNREVIEWED"}, {g.InvestorEligible, "INVESTOR_INELIGIBLE"}, {g.TradingEnabled, "TRADING_DISABLED"}, {g.TermsComplete, "TERMS_INCOMPLETE"}, {g.LiquiditySourced, "LIQUIDITY_UNSOURCED"}, {g.CostModelReviewed, "COST_MODEL_UNREVIEWED"}, {g.MarginDisabled, "MARGIN_NOT_DISABLED"}, {g.ShortDisabled, "SHORTS_NOT_DISABLED"}, {g.FlowAdjustedHighWaterAvailable, "HIGH_WATER_UNAVAILABLE"}, {len(g.EvidenceRefs) > 0, "EVIDENCE_MISSING"}, {g.FlowAdjustedDrawdownBPS >= 0 && g.FlowAdjustedDrawdownBPS <= l.MaxFlowAdjustedDrawdownBPS, "DRAWDOWN_BREACH"}}
	for _, c := range checks {
		if !c.ok {
			out = append(out, c.code)
		}
	}
	return out
}

func build(in Input, lots []int64, extraBPS int64) (PortfolioView, bool, string) {
	p := in.Current
	p.Positions = nil
	p.CashKopecks = in.Current.CashKopecks
	v := PortfolioView{Lots: map[string]int64{}, ConstraintSlackBPS: map[string]int64{}, ConstraintSlackUnits: constraintSlackUnits(), Trades: []Trade{}}
	futureCosts := int64(0)
	cashDelta := int64(0)
	buyDue := int64(0)
	for i, x := range in.Instruments {
		n := lots[i]
		if n < 0 || n > x.MaxLots || x.CurrentLots-n > x.AvailableSellLots {
			return v, false, "LOT_OR_QUANTITY_LIMIT"
		}
		v.Lots[x.Position.InstrumentRef] = n
		if n > 0 {
			pos, ok := scale(x.Position, n)
			if !ok {
				return v, false, "POSITION_OVERFLOW"
			}
			p.Positions = append(p.Positions, pos)
			one, ok := sum(x.FutureTaxKopecks, x.FutureExitCostKopecks)
			if !ok {
				return v, false, "FUTURE_COST_OVERFLOW"
			}
			cost, ok := product(one, n)
			if !ok {
				return v, false, "FUTURE_COST_OVERFLOW"
			}
			futureCosts, ok = sum(futureCosts, cost)
			if !ok {
				return v, false, "FUTURE_COST_OVERFLOW"
			}
		}
		delta := n - x.CurrentLots
		if delta == 0 {
			continue
		}
		side := proposal.Buy
		count := delta
		price := x.AskCleanKopecks
		slip := x.BuySlippageKopecks
		if delta < 0 {
			side = proposal.Sell
			count = -delta
			price = x.BidCleanKopecks
			slip = x.SellSlippageKopecks
		}
		if side == proposal.Buy && count > x.BuyDepthLots || side == proposal.Sell && count > x.SellDepthLots {
			return v, false, "SIDE_DEPTH_INSUFFICIENT"
		}
		capacity := new(big.Int).Mul(big.NewInt(x.TurnoverLotsPerDay), big.NewInt(in.Limits.MaxParticipationBPS))
		need := new(big.Int).Mul(big.NewInt(count), big.NewInt(10000))
		if need.Cmp(capacity) > 0 {
			return v, false, "TRADE_PARTICIPATION_CAPACITY"
		}
		dirty, ok := sum(price, x.AccruedKopecks)
		if !ok {
			return v, false, "PRICE_OVERFLOW"
		}
		gross, ok := product(dirty, count)
		if !ok {
			return v, false, "PRICE_OVERFLOW"
		}
		fee, ok := bpsCeil(gross, in.Limits.CommissionBPS+extraBPS)
		if !ok {
			return v, false, "FEE_OVERFLOW"
		}
		slippage, ok := product(slip, count)
		if !ok {
			return v, false, "SLIPPAGE_OVERFLOW"
		}
		perturb, ok := bpsCeil(gross, extraBPS)
		if !ok {
			return v, false, "SLIPPAGE_OVERFLOW"
		}
		slippage, ok = sum(slippage, perturb)
		if !ok {
			return v, false, "SLIPPAGE_OVERFLOW"
		}
		tax := int64(0)
		if side == proposal.Sell {
			proceeds, proceedsOK := sum(gross, -fee)
			basis, basisOK := product(x.TaxBasisKopecks, count)
			gain, gainOK := sum(proceeds, -basis)
			if !proceedsOK || !basisOK || !gainOK {
				return v, false, "TAX_BASIS_OVERFLOW"
			}
			if gain > 0 {
				tax, ok = bpsCeil(gain, 1500)
				if !ok {
					return v, false, "TAX_OVERFLOW"
				}
			}
		}
		flow := gross
		if side == proposal.Buy {
			flow, ok = sum(gross, fee)
			if ok {
				flow, ok = sum(flow, slippage)
			}
			if ok {
				flow, ok = sum(flow, tax)
			}
			if !ok {
				return v, false, "CASH_OVERFLOW"
			}
			buyDue, ok = sum(buyDue, flow)
			if !ok {
				return v, false, "BUY_DUE_OVERFLOW"
			}
			cashDelta, ok = sum(cashDelta, -flow)
		} else {
			flow, ok = sum(gross, -fee)
			if ok {
				flow, ok = sum(flow, -slippage)
			}
			if ok {
				flow, ok = sum(flow, -tax)
			}
			if !ok || flow < 0 {
				return v, false, "NEGATIVE_SELL_PROCEEDS"
			}
			cashDelta, ok = sum(cashDelta, flow)
		}
		if !ok {
			return v, false, "CASH_OR_LEVERAGE_BREACH"
		}
		v.Trades = append(v.Trades, Trade{x.Position.InstrumentRef, side, count, dirty, slippage, fee, tax, x.QuoteAsOf, x.QuoteSourceRef})
		v.TurnoverKopecks, ok = sum(v.TurnoverKopecks, gross)
		if !ok {
			return v, false, "TURNOVER_OVERFLOW"
		}
	}
	// Sale proceeds are not presumed settled or reusable for a same-snapshot buy.
	if buyDue > in.Current.CashKopecks {
		return v, false, "SETTLED_CASH_INSUFFICIENT"
	}
	var cashOK bool
	p.CashKopecks, cashOK = sum(p.CashKopecks, cashDelta)
	if !cashOK || p.CashKopecks < 0 {
		return v, false, "CASH_OR_LEVERAGE_BREACH"
	}
	sort.Slice(p.Positions, func(i, j int) bool { return p.Positions[i].InstrumentRef < p.Positions[j].InstrumentRef })
	sort.Slice(v.Trades, func(i, j int) bool { return v.Trades[i].InstrumentRef < v.Trades[j].InstrumentRef })
	nav := p.CashKopecks
	for _, x := range p.Positions {
		var ok bool
		nav, ok = sum(nav, x.CurrentValueKopecks)
		if !ok {
			return v, false, "NAV_OVERFLOW"
		}
	}
	p.VerifiedNAVKopecks = nav
	v.CashKopecks = p.CashKopecks
	v.NAVKopecks = nav
	var s scenario.Result
	var err error
	if in.datedProofs != nil {
		s, err = scenario.EvaluateDated(p, in.datedProofs)
	} else {
		s, err = scenario.Evaluate(p)
	}
	if err != nil {
		return v, false, "SCENARIO_" + err.Error()
	}
	net, ok := sum(s.BaseTerminalGrossKopecks, -futureCosts)
	if !ok || net < 0 {
		return v, false, "TERMINAL_COST_BREACH"
	}
	v.BaseTerminalNetKopecks = net
	combined := scenario.Outcome{}
	found := false
	for _, o := range s.Outcomes {
		if o.Shock.Code == "COMBINED_STRESS" {
			combined = o
			found = true
		}
	}
	if !found {
		return v, false, "COMBINED_STRESS_MISSING"
	}
	terminal, ok := sum(combined.TerminalWealthKopecks, -futureCosts)
	if !ok || terminal < 0 {
		return v, false, "STRESSED_COST_BREACH"
	}
	interimLoss, interimOK := sum(in.Current.VerifiedNAVKopecks, -combined.InterimWealthKopecks)
	terminalLoss, terminalOK := sum(in.Current.VerifiedNAVKopecks, -terminal)
	if !interimOK || !terminalOK {
		return v, false, "STRESS_LOSS_OVERFLOW"
	}
	v.CombinedInterimLossKopecks = max(0, interimLoss)
	v.CombinedTerminalLossKopecks = max(0, terminalLoss)
	if !hardPass(in, p, v) {
		return v, false, "HARD_LIMIT_BREACH"
	}
	return v, true, ""
}

func hardPass(in Input, p scenario.Portfolio, v PortfolioView) bool {
	nav := in.Current.VerifiedNAVKopecks
	l := in.Limits
	pass := true
	if !withinBPS(v.CombinedInterimLossKopecks, nav, l.StressLossBPS) || !withinBPS(v.CombinedTerminalLossKopecks, nav, l.StressLossBPS) || !atLeastBPS(p.CashKopecks, nav, l.MinCashReserveBPS) {
		pass = false
	}
	issue := map[string]*big.Int{}
	issuer := map[string]*big.Int{}
	group := map[string]*big.Int{}
	sector := map[string]*big.Int{}
	weighted := new(big.Int)
	nonRUB := new(big.Int)
	long := new(big.Int)
	liquidityDaysSlack := l.MaxExitDays
	participationSlack := l.MaxParticipationBPS
	liquidityAgeSlack := l.MaxLiquidityAgeDays
	for _, x := range p.Positions {
		age := int64((p.AsOf.Sub(x.LiquidityAsOf) + 24*time.Hour - 1) / (24 * time.Hour))
		liquidityDaysSlack = min(liquidityDaysSlack, l.MaxExitDays-x.BaseLiquidationDays)
		participationSlack = min(participationSlack, l.MaxParticipationBPS-x.BaseParticipationBPS)
		liquidityAgeSlack = min(liquidityAgeSlack, l.MaxLiquidityAgeDays-age)
		if liquidityDaysSlack < 0 || participationSlack < 0 || liquidityAgeSlack < 0 {
			pass = false
		}
		weighted.Add(weighted, new(big.Int).Mul(big.NewInt(x.CurrentValueKopecks), big.NewInt(x.DurationBPSYears)))
		if x.Currency != "RUB" {
			nonRUB.Add(nonRUB, big.NewInt(x.CurrentValueKopecks))
		}
		if x.DurationBPSYears > l.LongDurationThresholdBPSYears {
			long.Add(long, big.NewInt(x.CurrentValueKopecks))
			if x.ExitSourceRef == "" || !in.Gates.HorizonExitVerified || x.ExitSourceRef != in.Gates.HorizonExitEvidenceRef {
				pass = false
			}
		}
		if !x.IsOFZ {
			if x.IssuerRef == "" || x.GroupRef == "" || x.Sector == "" {
				pass = false
			}
			addExposure(issue, x.InstrumentRef, x.CurrentValueKopecks)
			addExposure(issuer, x.IssuerRef, x.CurrentValueKopecks)
			addExposure(group, x.GroupRef, x.CurrentValueKopecks)
			addExposure(sector, x.Sector, x.CurrentValueKopecks)
		}
	}
	longCap := l.MaxLongDurationBPS
	if long.Sign() > 0 {
		longCap = l.MaxVerifiedExitLongDurationBPS
	}
	if len(group) > 1 || weighted.Cmp(new(big.Int).Mul(big.NewInt(nav), big.NewInt(l.MaxWeightedDurationBPSYears))) > 0 || !withinBigBPS(nonRUB, nav, l.MaxNonRUBBPS) || !withinBigBPS(long, nav, longCap) {
		pass = false
	}
	for _, m := range []struct {
		values map[string]*big.Int
		limit  int64
	}{{issue, l.MaxCorporateIssueBPS}, {issuer, l.MaxLegalIssuerBPS}, {group, l.MaxCorporateGroupBPS}, {sector, l.MaxCorporateSectorBPS}} {
		for _, value := range m.values {
			if !withinBigBPS(value, nav, m.limit) {
				pass = false
			}
		}
	}
	v.ConstraintSlackBPS["STRESS_INTERIM"] = slackBPS(big.NewInt(v.CombinedInterimLossKopecks), nav, l.StressLossBPS)
	v.ConstraintSlackBPS["STRESS_TERMINAL"] = slackBPS(big.NewInt(v.CombinedTerminalLossKopecks), nav, l.StressLossBPS)
	v.ConstraintSlackBPS["CASH_RESERVE"] = observedBPS(big.NewInt(p.CashKopecks), nav) - l.MinCashReserveBPS
	duration := ceilBigDiv(weighted, big.NewInt(nav))
	if duration.IsInt64() {
		v.ConstraintSlackBPS["DURATION"] = l.MaxWeightedDurationBPSYears - duration.Int64()
	} else {
		v.ConstraintSlackBPS["DURATION"] = -1
		pass = false
	}
	v.ConstraintSlackBPS["NON_RUB"] = slackBPS(nonRUB, nav, l.MaxNonRUBBPS)
	v.ConstraintSlackBPS["LONG_DURATION"] = slackBPS(long, nav, longCap)
	v.ConstraintSlackBPS["LIQUIDATION_DAYS"] = liquidityDaysSlack
	v.ConstraintSlackBPS["PARTICIPATION"] = participationSlack
	v.ConstraintSlackBPS["LIQUIDITY_AGE_DAYS"] = liquidityAgeSlack
	for _, item := range []struct {
		name   string
		values map[string]*big.Int
		limit  int64
	}{{"ISSUE", issue, l.MaxCorporateIssueBPS}, {"ISSUER", issuer, l.MaxLegalIssuerBPS}, {"GROUP", group, l.MaxCorporateGroupBPS}, {"SECTOR", sector, l.MaxCorporateSectorBPS}} {
		min := item.limit
		for _, amount := range item.values {
			if s := slackBPS(amount, nav, item.limit); s < min {
				min = s
			}
		}
		v.ConstraintSlackBPS[item.name] = min
	}
	return pass
}
func constraintSlackUnits() map[string]string {
	return map[string]string{
		"STRESS_INTERIM": "bps", "STRESS_TERMINAL": "bps", "CASH_RESERVE": "bps",
		"DURATION": "bps-years", "NON_RUB": "bps", "LONG_DURATION": "bps",
		"LIQUIDATION_DAYS": "days", "PARTICIPATION": "bps", "LIQUIDITY_AGE_DAYS": "days",
		"ISSUE": "bps", "ISSUER": "bps", "GROUP": "bps", "SECTOR": "bps",
	}
}
func addExposure(m map[string]*big.Int, key string, value int64) {
	if m[key] == nil {
		m[key] = new(big.Int)
	}
	m[key].Add(m[key], big.NewInt(value))
}
func withinBPS(amount, nav, limit int64) bool { return withinBigBPS(big.NewInt(amount), nav, limit) }
func withinBigBPS(amount *big.Int, nav, limit int64) bool {
	return new(big.Int).Mul(amount, big.NewInt(10000)).Cmp(new(big.Int).Mul(big.NewInt(nav), big.NewInt(limit))) <= 0
}
func atLeastBPS(amount, nav, minimum int64) bool {
	return new(big.Int).Mul(big.NewInt(amount), big.NewInt(10000)).Cmp(new(big.Int).Mul(big.NewInt(nav), big.NewInt(minimum))) >= 0
}
func ceilBigDiv(a, b *big.Int) *big.Int {
	n := new(big.Int).Add(a, new(big.Int).Sub(b, big.NewInt(1)))
	return n.Quo(n, b)
}
func observedBPS(amount *big.Int, nav int64) int64 {
	n := new(big.Int).Mul(amount, big.NewInt(10000))
	n.Quo(n, big.NewInt(nav))
	if !n.IsInt64() {
		return 0
	}
	return n.Int64()
}
func slackBPS(amount *big.Int, nav, limit int64) int64 {
	n := ceilBigDiv(new(big.Int).Mul(amount, big.NewInt(10000)), big.NewInt(nav))
	if !n.IsInt64() {
		return -1
	}
	return limit - n.Int64()
}
func currentPass(in Input, v PortfolioView) bool { return hardPass(in, in.Current, v) }
func scale(p scenario.Position, n int64) (scenario.Position, bool) {
	p.Lots = n
	values := []*int64{&p.CurrentValueKopecks, &p.FutureReceiptsKopecks, &p.HorizonExitKopecks, &p.PrincipalRiskKopecks, &p.DV01KopecksPerBP, &p.ExitDV01KopecksPerBP, &p.ResidualPrincipalKopecks, &p.ExitStressKopecks}
	for _, v := range values {
		z, ok := product(*v, n)
		if !ok {
			return p, false
		}
		*v = z
	}
	days, ok := product(p.BaseLiquidationDays, n)
	if !ok {
		return p, false
	}
	p.BaseLiquidationDays = days
	if p.DatedReceipts != nil {
		p.DatedReceipts = append([]scenario.DatedReceipt{}, p.DatedReceipts...)
		for i := range p.DatedReceipts {
			amount, ok := product(p.DatedReceipts[i].AmountKopecks, n)
			if !ok {
				return p, false
			}
			p.DatedReceipts[i].AmountKopecks = amount
		}
	}
	return p, true
}
func product(a, b int64) (int64, bool) {
	z := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	return z.Int64(), z.IsInt64()
}
func sum(a, b int64) (int64, bool) {
	z := new(big.Int).Add(big.NewInt(a), big.NewInt(b))
	return z.Int64(), z.IsInt64()
}
func bpsCeil(a, b int64) (int64, bool) {
	z := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	z.Add(z, big.NewInt(9999))
	z.Quo(z, big.NewInt(10000))
	return z.Int64(), z.IsInt64()
}
func ceilDiv(a, b int64) int64 { return (a + b - 1) / b }
func unique(xs []string) []string {
	sort.Strings(xs)
	out := []string{}
	for _, x := range xs {
		if len(out) == 0 || out[len(out)-1] != x {
			out = append(out, x)
		}
	}
	return out
}
func lessLots(a, b map[string]int64) bool {
	keys := make([]string, 0, len(a))
	for k := range a {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if a[k] != b[k] {
			return a[k] < b[k]
		}
	}
	return false
}
func lotsFor(in Input, v PortfolioView) []int64 {
	out := make([]int64, len(in.Instruments))
	for i, x := range in.Instruments {
		out[i] = v.Lots[x.Position.InstrumentRef]
	}
	return out
}
func cashAlternative(in Input) Alternative {
	a := Alternative{Kind: "CASH", Reason: "FULL_LIQUIDATION_UNPRICED"}
	lots := make([]int64, len(in.Instruments))
	p, ok, _ := build(in, lots, 0)
	if !ok {
		return a
	}
	a.Priced = true
	a.Reason = ""
	a.TerminalNetKopecks = p.CashKopecks
	a.SourceRef = in.CostModelRef
	return a
}
func depositAlternative(in Input, cash Alternative) Alternative {
	a := Alternative{Kind: "DEPOSIT", Reason: "DATED_TERMS_BANK_EXPOSURE_AND_AGGREGATE_TAX_UNVERIFIED"}
	d := in.Deposit
	if d == nil || !cash.Priced {
		return a
	}
	if d.SourceRef == "" || d.BankRef == "" || d.RateBPS < 0 || d.RateBPS > 10000 || !d.Maturity.Equal(in.Current.Horizon) || d.EarlyWithdrawalTermsRef == "" || d.OwnerBankExposureRef == "" || d.InsuranceReviewRef == "" || d.AggregateTaxRef == "" || d.ExistingBankExposureKopecks < 0 || d.VerifiedInsuranceLimitKopecks <= 0 || d.OtherInterest2027Kopecks < 0 || d.ExemptInterest2027Kopecks < 0 || !d.InterestPaymentAtMaturity || d.AsOf.IsZero() || d.AsOf.After(in.Current.AsOf) || in.Current.AsOf.Sub(d.AsOf) > time.Duration(in.Limits.MaxAlternativeAgeSeconds)*time.Second {
		return a
	}
	start := time.Date(in.Current.AsOf.Year(), in.Current.AsOf.Month(), in.Current.AsOf.Day(), 0, 0, 0, 0, time.UTC)
	days := int64(d.Maturity.Sub(start) / (24 * time.Hour))
	if days <= 0 {
		return a
	}
	interestN := new(big.Int).Mul(big.NewInt(cash.TerminalNetKopecks), big.NewInt(d.RateBPS))
	interestN.Mul(interestN, big.NewInt(days))
	interestN.Quo(interestN, big.NewInt(3650000))
	if !interestN.IsInt64() {
		return a
	}
	interest := interestN.Int64()
	grossBalance, ok := sum(cash.TerminalNetKopecks, interest)
	if !ok {
		return a
	}
	// Accrued interest can exceed the insurance cap before tax is withheld.
	if !atMostSum(d.ExistingBankExposureKopecks, grossBalance, d.VerifiedInsuranceLimitKopecks) {
		a.Reason = "BANK_EXPOSURE_EXCEEDS_VERIFIED_INSURANCE_LIMIT"
		return a
	}
	withInterest, ok := sum(d.OtherInterest2027Kopecks, interest)
	if !ok {
		return a
	}
	taxableWith := max(0, withInterest-d.ExemptInterest2027Kopecks)
	taxableWithout := max(0, d.OtherInterest2027Kopecks-d.ExemptInterest2027Kopecks)
	increment, ok := sum(taxableWith, -taxableWithout)
	if !ok || increment < 0 {
		return a
	}
	tax, ok := bpsCeil(increment, 1500)
	if !ok {
		return a
	}
	value, ok := sum(grossBalance, -tax)
	if !ok {
		return a
	}
	a.Priced = true
	a.Reason = ""
	a.SourceRef = d.SourceRef
	a.TerminalNetKopecks = value
	return a
}
func atMostSum(a, b, limit int64) bool {
	return new(big.Int).Add(big.NewInt(a), big.NewInt(b)).Cmp(big.NewInt(limit)) <= 0
}
func ofzAlternative(in Input, target PortfolioView) Alternative {
	a := Alternative{Kind: "OFZ", Reason: "DURATION_AND_CAPITAL_MATCHED_OFZ_UNAVAILABLE"}
	if len(in.Current.Positions) > 0 {
		a.Reason = "EXISTING_HOLDINGS_OFZ_COMPARISON_UNPRICED"
		return a
	}
	capital := int64(0)
	weighted := new(big.Int)
	for _, x := range in.Instruments {
		if x.Position.IsOFZ {
			continue
		}
		lots := target.Lots[x.Position.InstrumentRef]
		mark, ok := product(x.Position.CurrentValueKopecks, lots)
		if !ok {
			return a
		}
		capital, ok = sum(capital, mark)
		if !ok {
			return a
		}
		weighted.Add(weighted, new(big.Int).Mul(big.NewInt(mark), big.NewInt(x.Position.DurationBPSYears)))
	}
	if capital <= 0 {
		return a
	}
	targetDuration := ceilBigDiv(weighted, big.NewInt(capital))
	if !targetDuration.IsInt64() {
		return a
	}
	for i, x := range in.Instruments {
		if !x.Position.IsOFZ || x.Position.CurrentValueKopecks <= 0 || capital%x.Position.CurrentValueKopecks != 0 || absInt(targetDuration.Int64()-x.Position.DurationBPSYears) > in.Limits.MaxOFZDurationGapBPSYears {
			continue
		}
		lotsN := capital / x.Position.CurrentValueKopecks
		if lotsN <= 0 || lotsN > x.MaxLots {
			continue
		}
		lots := make([]int64, len(in.Instruments))
		lots[i] = lotsN
		p, ok, _ := build(in, lots, 0)
		if !ok || p.CashKopecks != target.CashKopecks {
			continue
		}
		if !a.Priced || p.BaseTerminalNetKopecks > a.TerminalNetKopecks {
			a.Priced = true
			a.Reason = ""
			a.SourceRef = x.QuoteSourceRef
			a.TerminalNetKopecks = p.BaseTerminalNetKopecks
		}
	}
	return a
}
func absInt(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}
func containsRef(refs []string, target string) bool {
	for _, ref := range refs {
		if ref == target {
			return true
		}
	}
	return false
}
func adequateDV01(value, duration, reported int64) bool {
	if value < 0 || duration < 0 || reported < 0 {
		return false
	}
	n := new(big.Int).Mul(big.NewInt(value), big.NewInt(duration))
	n.Add(n, big.NewInt(99999999))
	n.Quo(n, big.NewInt(100000000))
	return n.IsInt64() && reported >= n.Int64()
}
