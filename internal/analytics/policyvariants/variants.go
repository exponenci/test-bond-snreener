// Package policyvariants compares invented policy thresholds without promoting them.
package policyvariants

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"slices"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/scenario"
	"github.com/sigaziev/bond-screener/internal/policy/proposal"
)

const Version = "synthetic-policy-variants-v2"

type Evidence struct {
	QuotePublishedAt  time.Time `json:"quote_published_at"`
	QuoteAt           time.Time `json:"quote_at"`
	QuoteRetrievedAt  time.Time `json:"quote_retrieved_at"`
	QuoteRef          string    `json:"quote_ref"`
	TermsKnown        bool      `json:"terms_known"`
	TaxBasisKnown     bool      `json:"tax_basis_known"`
	InvestorEligible  bool      `json:"investor_eligible"`
	DepositTermsKnown bool      `json:"deposit_terms_known"`
}

type Variant struct {
	Name                       string `json:"name"`
	CashFloorBPS               int64  `json:"cash_floor_bps"`
	IssueLimitBPS              int64  `json:"issue_limit_bps"`
	GroupLimitBPS              int64  `json:"group_limit_bps"`
	DurationLimitBPSYears      int64  `json:"duration_limit_bps_years"`
	MaxExitDays                int64  `json:"max_exit_days"`
	MaxParticipationBPS        int64  `json:"max_participation_bps"`
	ResearchMaxQuoteAgeSeconds int64  `json:"research_max_quote_age_seconds"`
	MinNetImprovementKopecks   int64  `json:"min_net_improvement_kopecks"`
}

type Input struct {
	Synthetic                      bool      `json:"synthetic"`
	AsOf                           time.Time `json:"as_of"`
	Horizon                        time.Time `json:"horizon"`
	NAVKopecks                     int64     `json:"nav_kopecks"`
	OpeningCashKopecks             int64     `json:"opening_cash_kopecks"`
	ExistingOFZValueKopecks        int64     `json:"existing_ofz_value_kopecks"`
	ExistingOFZReceiptsKopecks     int64     `json:"existing_ofz_receipts_kopecks"`
	ExistingOFZDV01KopecksPerBP    int64     `json:"existing_ofz_dv01_kopecks_per_bp"`
	CandidateCostKopecks           int64     `json:"candidate_cost_kopecks"`
	CandidateMarkKopecks           int64     `json:"candidate_mark_kopecks"`
	CandidateReceiptsKopecks       int64     `json:"candidate_receipts_kopecks"`
	CandidatePrincipalKopecks      int64     `json:"candidate_principal_kopecks"`
	CandidateCouponKopecks         int64     `json:"candidate_coupon_kopecks"`
	CandidateTaxBasisKopecks       int64     `json:"candidate_tax_basis_kopecks"`
	CandidateMaturity              time.Time `json:"candidate_maturity"`
	CandidateDurationBPSYears      int64     `json:"candidate_duration_bps_years"`
	CandidateDV01KopecksPerBP      int64     `json:"candidate_dv01_kopecks_per_bp"`
	CandidateExitDays              int64     `json:"candidate_exit_days"`
	CandidateParticipationBPS      int64     `json:"candidate_participation_bps"`
	BuySlippageKopecks             int64     `json:"buy_slippage_kopecks"`
	ForcedExitSlippageKopecks      int64     `json:"forced_exit_slippage_kopecks"`
	OFZAlternativeIncrementKopecks int64     `json:"ofz_alternative_increment_kopecks"`
	Evidence                       Evidence  `json:"evidence"`
	Variant                        Variant   `json:"variant"`
}

type TaxCase struct {
	RateBPS                    int64    `json:"rate_bps"`
	EstimatedTaxKopecks        *int64   `json:"estimated_tax_kopecks,omitempty"`
	EstimatedCouponTaxKopecks  *int64   `json:"estimated_coupon_tax_kopecks,omitempty"`
	EstimatedCapitalTaxKopecks *int64   `json:"estimated_capital_tax_kopecks,omitempty"`
	IncrementVsCashKopecks     *int64   `json:"increment_vs_cash_kopecks,omitempty"`
	ImprovementVsOFZKopecks    *int64   `json:"improvement_vs_ofz_kopecks,omitempty"`
	ResearchState              string   `json:"research_state"`
	ProposalGateState          string   `json:"proposal_gate_state"`
	ReasonCodes                []string `json:"reason_codes"`
	ProposalReasonCodes        []string `json:"proposal_reason_codes"`
}

type Result struct {
	Version                        string    `json:"version"`
	InputSHA256                    string    `json:"input_sha256"`
	ResultSHA256                   string    `json:"result_sha256"`
	Synthetic                      bool      `json:"synthetic"`
	RecommendationAllowed          bool      `json:"recommendation_allowed"`
	OrdersAllowed                  bool      `json:"orders_allowed"`
	Variant                        Variant   `json:"variant"`
	AsOf                           time.Time `json:"as_of"`
	Horizon                        time.Time `json:"horizon"`
	QuoteAt                        time.Time `json:"quote_at"`
	QuotePublishedAt               time.Time `json:"quote_published_at"`
	QuoteRetrievedAt               time.Time `json:"quote_retrieved_at"`
	QuoteRef                       string    `json:"quote_ref"`
	NAVKopecks                     int64     `json:"nav_kopecks"`
	CandidateCostKopecks           int64     `json:"candidate_cost_kopecks"`
	CandidateReceiptsKopecks       int64     `json:"candidate_receipts_kopecks"`
	CandidatePrincipalKopecks      int64     `json:"candidate_principal_kopecks"`
	CandidateCouponKopecks         int64     `json:"candidate_coupon_kopecks"`
	CandidateMaturity              time.Time `json:"candidate_maturity"`
	OFZAlternativeIncrementKopecks int64     `json:"ofz_alternative_increment_kopecks"`
	PostBuyCashKopecks             int64     `json:"post_buy_cash_kopecks"`
	PostBuyMarkedNAVKopecks        int64     `json:"post_buy_marked_nav_kopecks"`
	BuyFeeKopecks                  int64     `json:"buy_fee_kopecks"`
	ForcedExitFeeKopecks           int64     `json:"forced_exit_fee_kopecks"`
	EntryTurnoverKopecks           int64     `json:"entry_turnover_kopecks"`
	StressCapKopecks               int64     `json:"stress_cap_kopecks"`
	InterimStressLossKopecks       *int64    `json:"interim_stress_loss_kopecks,omitempty"`
	TerminalStressLossKopecks      *int64    `json:"terminal_stress_loss_kopecks,omitempty"`
	WeightedDurationBPSYears       int64     `json:"weighted_duration_bps_years"`
	TaxRankingReversal             bool      `json:"tax_ranking_reversal"`
	TaxCases                       []TaxCase `json:"tax_cases"`
	Alternatives                   []string  `json:"alternatives"`
}

func mulDiv(a, b, d int64, ceil bool) (int64, error) {
	if a < 0 || b < 0 || d <= 0 {
		return 0, errors.New("invalid nonnegative arithmetic")
	}
	n := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	q, rem := new(big.Int).QuoRem(n, big.NewInt(d), new(big.Int))
	if ceil && rem.Sign() != 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() {
		return 0, errors.New("money overflow")
	}
	return q.Int64(), nil
}

func checkedSum(values ...int64) (int64, error) {
	n := new(big.Int)
	for _, v := range values {
		n.Add(n, big.NewInt(v))
	}
	if !n.IsInt64() {
		return 0, errors.New("money overflow")
	}
	return n.Int64(), nil
}

func evaluateInput(in Input) error {
	v := in.Variant
	if !in.Synthetic || in.AsOf.IsZero() || !in.Horizon.After(in.AsOf) || in.Horizon.Format("2006-01-02") != "2027-12-31" || in.NAVKopecks <= 0 || in.OpeningCashKopecks < 0 || in.ExistingOFZValueKopecks <= 0 || in.ExistingOFZReceiptsKopecks <= 0 || in.ExistingOFZDV01KopecksPerBP < 0 || in.CandidateCostKopecks <= 0 || in.CandidateMarkKopecks <= 0 || in.CandidateReceiptsKopecks <= 0 || in.CandidatePrincipalKopecks < 0 || in.CandidateCouponKopecks < 0 || in.CandidateTaxBasisKopecks < 0 || in.CandidateMaturity.IsZero() || in.CandidateDurationBPSYears <= 0 || in.CandidateDV01KopecksPerBP < 0 || in.CandidateExitDays <= 0 || in.CandidateParticipationBPS <= 0 || in.BuySlippageKopecks < 0 || in.ForcedExitSlippageKopecks < 0 || in.OFZAlternativeIncrementKopecks < 0 || v.Name == "" || v.CashFloorBPS < 0 || v.CashFloorBPS > 10000 || v.IssueLimitBPS < 0 || v.IssueLimitBPS > 10000 || v.GroupLimitBPS < 0 || v.GroupLimitBPS > 10000 || v.DurationLimitBPSYears <= 0 || v.MaxExitDays <= 0 || v.MaxParticipationBPS <= 0 || v.MaxParticipationBPS > 10000 || v.ResearchMaxQuoteAgeSeconds <= 0 || v.MinNetImprovementKopecks < 0 {
		return errors.New("invalid synthetic variant")
	}
	nav, err := checkedSum(in.OpeningCashKopecks, in.ExistingOFZValueKopecks)
	receipts, receiptsErr := checkedSum(in.CandidatePrincipalKopecks, in.CandidateCouponKopecks)
	if err != nil || receiptsErr != nil || in.NAVKopecks != nav || in.CandidateTaxBasisKopecks != in.CandidateCostKopecks || in.CandidateReceiptsKopecks != receipts {
		return errors.New("synthetic NAV, receipts, or fresh-purchase basis does not reconcile")
	}
	return nil
}

// Evaluate reports gates and economics; a passing research gate is never a proposal.
func Evaluate(in Input) (Result, error) {
	if err := evaluateInput(in); err != nil {
		return Result{}, err
	}
	raw, err := json.Marshal(struct {
		Version string
		Input   Input
	}{Version, in})
	if err != nil {
		return Result{}, err
	}
	h := sha256.Sum256(raw)
	r := Result{Version: Version, InputSHA256: hex.EncodeToString(h[:]), Synthetic: true, Variant: in.Variant, AsOf: in.AsOf.UTC(), Horizon: in.Horizon.UTC(), QuotePublishedAt: in.Evidence.QuotePublishedAt.UTC(), QuoteAt: in.Evidence.QuoteAt.UTC(), QuoteRetrievedAt: in.Evidence.QuoteRetrievedAt.UTC(), QuoteRef: in.Evidence.QuoteRef, NAVKopecks: in.NAVKopecks, CandidateCostKopecks: in.CandidateCostKopecks, CandidateReceiptsKopecks: in.CandidateReceiptsKopecks, CandidatePrincipalKopecks: in.CandidatePrincipalKopecks, CandidateCouponKopecks: in.CandidateCouponKopecks, CandidateMaturity: in.CandidateMaturity, OFZAlternativeIncrementKopecks: in.OFZAlternativeIncrementKopecks, Alternatives: []string{"CASH_PRICED_ZERO_YIELD", "OFZ_INVENTED_COMPARATOR", "DEPOSIT_UNPRICED_WITHOUT_DATED_TERMS", "MONEY_FUND_NOT_CASH"}}
	buyFee, err := mulDiv(in.CandidateCostKopecks, 4, 10000, true)
	if err != nil {
		return Result{}, err
	}
	forcedExitFee, err := mulDiv(in.CandidateMarkKopecks, 4, 10000, true)
	if err != nil {
		return Result{}, err
	}
	r.BuyFeeKopecks = buyFee
	r.ForcedExitFeeKopecks = forcedExitFee
	debit, err := checkedSum(in.CandidateCostKopecks, buyFee, in.BuySlippageKopecks)
	if err != nil {
		return Result{}, err
	}
	r.PostBuyCashKopecks, err = checkedSum(in.OpeningCashKopecks, -debit)
	if err != nil || r.PostBuyCashKopecks < 0 {
		return Result{}, errors.New("candidate requires borrowing")
	}
	r.PostBuyMarkedNAVKopecks, err = checkedSum(r.PostBuyCashKopecks, in.ExistingOFZValueKopecks, in.CandidateMarkKopecks)
	if err != nil || r.PostBuyMarkedNAVKopecks <= 0 {
		return Result{}, errors.New("post-buy marked NAV invalid")
	}
	r.EntryTurnoverKopecks = in.CandidateCostKopecks
	r.StressCapKopecks, err = mulDiv(in.NAVKopecks, 500, 10000, false)
	if err != nil {
		return Result{}, err
	}
	ofzw, err := mulDiv(in.ExistingOFZValueKopecks, 9000, 1, false)
	if err != nil {
		return Result{}, err
	}
	corpw, err := mulDiv(in.CandidateMarkKopecks, in.CandidateDurationBPSYears, 1, false)
	if err != nil {
		return Result{}, err
	}
	weighted, err := checkedSum(ofzw, corpw)
	if err != nil {
		return Result{}, err
	}
	r.WeightedDurationBPSYears, err = mulDiv(weighted, 1, r.PostBuyMarkedNAVKopecks, true)
	if err != nil {
		return Result{}, err
	}
	baseCodes := []string{}
	add := func(ok bool, code string) {
		if !ok {
			baseCodes = append(baseCodes, code)
		}
	}
	cashFloor, err := mulDiv(in.NAVKopecks, in.Variant.CashFloorBPS, 10000, true)
	if err != nil {
		return Result{}, err
	}
	issueCap, err := mulDiv(in.NAVKopecks, in.Variant.IssueLimitBPS, 10000, false)
	if err != nil {
		return Result{}, err
	}
	groupCap, err := mulDiv(in.NAVKopecks, in.Variant.GroupLimitBPS, 10000, false)
	if err != nil {
		return Result{}, err
	}
	add(r.PostBuyCashKopecks >= cashFloor, "CASH_FLOOR_BREACH")
	add(in.CandidateMarkKopecks <= issueCap, "ISSUE_LIMIT_BREACH")
	add(in.CandidateMarkKopecks <= groupCap, "GROUP_LIMIT_BREACH")
	add(r.WeightedDurationBPSYears <= in.Variant.DurationLimitBPSYears, "DURATION_LIMIT_BREACH")
	add(in.CandidateExitDays <= in.Variant.MaxExitDays, "EXIT_DAYS_BREACH")
	add(in.CandidateParticipationBPS <= in.Variant.MaxParticipationBPS, "PARTICIPATION_BREACH")
	add(in.Evidence.InvestorEligible, "QUALIFIED_ONLY_OR_ELIGIBILITY_UNKNOWN")
	add(in.Evidence.TermsKnown, "TERMS_UNKNOWN")
	add(in.Evidence.TaxBasisKnown, "TAX_BASIS_UNKNOWN")
	add(!in.CandidateMaturity.After(in.Horizon), "POST_HORIZON_EXIT_UNPRICED")
	quoteChronologyOK := in.Evidence.QuoteRef != "" && !in.Evidence.QuotePublishedAt.IsZero() && !in.Evidence.QuoteAt.IsZero() && !in.Evidence.QuoteRetrievedAt.IsZero() && !in.Evidence.QuotePublishedAt.After(in.Evidence.QuoteAt) && !in.Evidence.QuoteAt.After(in.Evidence.QuoteRetrievedAt) && !in.Evidence.QuoteRetrievedAt.After(in.AsOf)
	add(quoteChronologyOK, "QUOTE_UNSOURCED_OR_FUTURE")
	quoteAge := in.AsOf.Sub(in.Evidence.QuoteAt)
	add(quoteAge >= 0 && quoteAge <= time.Duration(in.Variant.ResearchMaxQuoteAgeSeconds)*time.Second, "RESEARCH_QUOTE_STALE")
	if in.Evidence.DepositTermsKnown {
		r.Alternatives[2] = "DEPOSIT_TERMS_PRESENT_BUT_TAX_INSURANCE_UNVERIFIED"
	}
	if !in.CandidateMaturity.After(in.Horizon) && in.Evidence.TermsKnown {
		p := scenario.Portfolio{AsOf: in.AsOf, Horizon: in.Horizon, CashKopecks: r.PostBuyCashKopecks, VerifiedNAVKopecks: r.PostBuyMarkedNAVKopecks, MaxExitDays: 5, MaxLiquidityAgeDays: 7, MaxParticipationBPS: 1000, Synthetic: true}
		p.Positions = []scenario.Position{
			{InstrumentRef: "invented-existing-ofz", IssuerRef: "invented-sovereign", GroupRef: "invented-sovereign", Sector: "sovereign", Currency: "RUB", IsOFZ: true, Lots: 1, CurrentValueKopecks: in.ExistingOFZValueKopecks, FutureReceiptsKopecks: in.ExistingOFZReceiptsKopecks, PrincipalRiskKopecks: in.ExistingOFZValueKopecks, DV01KopecksPerBP: in.ExistingOFZDV01KopecksPerBP, DurationBPSYears: 9000, BaseLiquidationDays: 1, BaseParticipationBPS: 500, LiquidityAsOf: in.AsOf, LiquiditySourceRef: "invented-ofz-liquidity", Maturity: in.Horizon.Add(-30 * 24 * time.Hour), SourceRefs: []string{"invented-ofz-terms", "invented-ofz-quote"}},
			{InstrumentRef: "invented-corporate", IssuerRef: "invented-issuer", GroupRef: "invented-group", Sector: "corporate", Currency: "RUB", Lots: 1, CurrentValueKopecks: in.CandidateMarkKopecks, FutureReceiptsKopecks: in.CandidateReceiptsKopecks, PrincipalRiskKopecks: in.CandidateMarkKopecks, DV01KopecksPerBP: in.CandidateDV01KopecksPerBP, DurationBPSYears: in.CandidateDurationBPSYears, BaseLiquidationDays: in.CandidateExitDays, BaseParticipationBPS: in.CandidateParticipationBPS, LiquidityAsOf: in.AsOf, LiquiditySourceRef: "invented-corporate-liquidity", Maturity: in.CandidateMaturity, SourceRefs: []string{"invented-corporate-terms", "invented-corporate-quote"}},
		}
		stress, stressErr := scenario.Evaluate(p)
		if stressErr != nil {
			baseCodes = append(baseCodes, "COMBINED_STRESS_UNPRICED")
		} else {
			found := false
			for _, outcome := range stress.Outcomes {
				if outcome.Shock.Code == "COMBINED_STRESS" {
					found = true
					forcedExitCosts, costErr := checkedSum(forcedExitFee, in.ForcedExitSlippageKopecks)
					if costErr != nil {
						return Result{}, costErr
					}
					interimLoss, interimErr := checkedSum(in.NAVKopecks, -outcome.InterimWealthKopecks, forcedExitCosts)
					if interimErr != nil {
						return Result{}, interimErr
					}
					interimLoss = max(0, interimLoss)
					terminalLoss, terminalErr := checkedSum(in.NAVKopecks, -outcome.TerminalWealthKopecks)
					if terminalErr != nil {
						return Result{}, terminalErr
					}
					terminalLoss = max(0, terminalLoss)
					r.InterimStressLossKopecks = &interimLoss
					r.TerminalStressLossKopecks = &terminalLoss
					if interimLoss > r.StressCapKopecks {
						baseCodes = append(baseCodes, "INTERIM_5PCT_STRESS_BREACH")
					}
					if terminalLoss > r.StressCapKopecks {
						baseCodes = append(baseCodes, "TERMINAL_5PCT_STRESS_BREACH")
					}
				}
			}
			if !found {
				baseCodes = append(baseCodes, "COMBINED_STRESS_MISSING")
			}
		}
	} else {
		baseCodes = append(baseCodes, "COMBINED_STRESS_UNPRICED")
	}
	for _, taxBPS := range []int64{1500, 1700} {
		if !in.Evidence.TermsKnown || !in.Evidence.TaxBasisKnown || in.CandidateMaturity.After(in.Horizon) || !quoteChronologyOK {
			codes := slices.Clone(baseCodes)
			slices.Sort(codes)
			codes = slices.Compact(codes)
			r.TaxCases = append(r.TaxCases, TaxCase{RateBPS: taxBPS, ResearchState: "SYNTHETIC_RESEARCH_UNPRICED", ProposalGateState: "HYPOTHETICAL_GATE_BLOCKED_NO_LIVE_PROPOSAL", ReasonCodes: codes, ProposalReasonCodes: slices.Clone(codes)})
			continue
		}
		couponTax, err := mulDiv(in.CandidateCouponKopecks, taxBPS, 10000, true)
		if err != nil {
			return Result{}, err
		}
		capitalGain := max(0, in.CandidatePrincipalKopecks-in.CandidateTaxBasisKopecks)
		capitalTax, err := mulDiv(capitalGain, taxBPS, 10000, true)
		if err != nil {
			return Result{}, err
		}
		tax, err := checkedSum(couponTax, capitalTax)
		if err != nil {
			return Result{}, err
		}
		increment, err := checkedSum(in.CandidateReceiptsKopecks, -tax, -debit)
		if err != nil {
			return Result{}, err
		}
		improvement, err := checkedSum(increment, -in.OFZAlternativeIncrementKopecks)
		if err != nil {
			return Result{}, err
		}
		codes := slices.Clone(baseCodes)
		if improvement <= 0 {
			codes = append(codes, "NO_NET_BENEFIT_VS_OFZ")
		}
		if improvement < in.Variant.MinNetImprovementKopecks {
			codes = append(codes, "MIN_NET_BENEFIT_NOT_MET")
		}
		slices.Sort(codes)
		codes = slices.Compact(codes)
		state := "SYNTHETIC_RESEARCH_PASS"
		if len(codes) > 0 {
			state = "SYNTHETIC_RESEARCH_BLOCKED"
		}
		proposalReasons := slices.Clone(codes)
		if quoteAge > 300*time.Second {
			proposalReasons = append(proposalReasons, "PROPOSAL_QUOTE_STALE_300S")
		}
		slices.Sort(proposalReasons)
		proposalReasons = slices.Compact(proposalReasons)
		proposalState := "HYPOTHETICAL_GATE_PASS_NO_LIVE_PROPOSAL"
		if len(proposalReasons) > 0 {
			proposalState = "HYPOTHETICAL_GATE_BLOCKED_NO_LIVE_PROPOSAL"
		}
		r.TaxCases = append(r.TaxCases, TaxCase{RateBPS: taxBPS, EstimatedTaxKopecks: &tax, EstimatedCouponTaxKopecks: &couponTax, EstimatedCapitalTaxKopecks: &capitalTax, IncrementVsCashKopecks: &increment, ImprovementVsOFZKopecks: &improvement, ResearchState: state, ProposalGateState: proposalState, ReasonCodes: codes, ProposalReasonCodes: proposalReasons})
	}
	if len(r.TaxCases) == 2 && r.TaxCases[0].ImprovementVsOFZKopecks != nil && r.TaxCases[1].ImprovementVsOFZKopecks != nil && *r.TaxCases[0].ImprovementVsOFZKopecks > 0 && *r.TaxCases[1].ImprovementVsOFZKopecks <= 0 {
		r.TaxRankingReversal = true
		for i := range r.TaxCases {
			c := &r.TaxCases[i]
			c.ResearchState = "SYNTHETIC_RESEARCH_BLOCKED"
			c.ProposalGateState = "HYPOTHETICAL_GATE_BLOCKED_NO_LIVE_PROPOSAL"
			c.ReasonCodes = append(c.ReasonCodes, "TAX_SENSITIVITY_RANKING_REVERSAL")
			c.ProposalReasonCodes = append(c.ProposalReasonCodes, "TAX_SENSITIVITY_RANKING_REVERSAL")
			slices.Sort(c.ReasonCodes)
			c.ReasonCodes = slices.Compact(c.ReasonCodes)
			slices.Sort(c.ProposalReasonCodes)
			c.ProposalReasonCodes = slices.Compact(c.ProposalReasonCodes)
		}
	}
	resultBytes, err := json.Marshal(r)
	if err != nil {
		return Result{}, err
	}
	resultHash := sha256.Sum256(resultBytes)
	r.ResultSHA256 = hex.EncodeToString(resultHash[:])
	return r, nil
}

type Report struct {
	Version               string   `json:"version"`
	ReportSHA256          string   `json:"report_sha256"`
	Synthetic             bool     `json:"synthetic"`
	RecommendationAllowed bool     `json:"recommendation_allowed"`
	OrdersAllowed         bool     `json:"orders_allowed"`
	ScenarioLabel         string   `json:"scenario_label"`
	Results               []Result `json:"results"`
}

func SyntheticFixture() Input {
	asOf := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	horizon := time.Date(2027, 12, 31, 23, 59, 59, 999999999, time.FixedZone("Europe/Moscow", 3*60*60)).UTC()
	base := proposal.ConservativeLimits()
	return Input{Synthetic: true, AsOf: asOf, Horizon: horizon, NAVKopecks: 30000000, OpeningCashKopecks: 10000000, ExistingOFZValueKopecks: 20000000, ExistingOFZReceiptsKopecks: 21500000, ExistingOFZDV01KopecksPerBP: 1800, CandidateCostKopecks: 700000, CandidateMarkKopecks: 700000, CandidateReceiptsKopecks: 770000, CandidatePrincipalKopecks: 700000, CandidateCouponKopecks: 70000, CandidateTaxBasisKopecks: 700000, CandidateMaturity: time.Date(2027, 11, 30, 0, 0, 0, 0, time.UTC), CandidateDurationBPSYears: 9000, CandidateDV01KopecksPerBP: 63, CandidateExitDays: 2, CandidateParticipationBPS: 800, BuySlippageKopecks: 1000, ForcedExitSlippageKopecks: 1000, OFZAlternativeIncrementKopecks: 50000, Evidence: Evidence{QuotePublishedAt: asOf.Add(-5 * time.Minute), QuoteAt: asOf.Add(-4 * time.Minute), QuoteRetrievedAt: asOf.Add(-3 * time.Minute), QuoteRef: "invented-quote", TermsKnown: true, TaxBasisKnown: true, InvestorEligible: true}, Variant: Variant{Name: "CONSERVATIVE_HYPOTHESIS", CashFloorBPS: base.MinCashReserveBPS, IssueLimitBPS: base.MaxCorporateIssueBPS, GroupLimitBPS: base.MaxCorporateGroupBPS, DurationLimitBPSYears: base.MaxWeightedDurationBPSYears, MaxExitDays: base.MaxExitDays, MaxParticipationBPS: base.MaxParticipationBPS, ResearchMaxQuoteAgeSeconds: 3600}}
}

func BuildSyntheticReport() (Report, error) {
	r := Report{Version: Version, Synthetic: true, ScenarioLabel: "INVENTED_300K_AND_1_5M_RUB_ONE_BOND_RESEARCH_NOT_MARKET_DATA", Results: []Result{}}
	setQuoteAge := func(x *Input, age time.Duration) {
		x.Evidence.QuoteAt = x.AsOf.Add(-age)
		x.Evidence.QuotePublishedAt = x.Evidence.QuoteAt.Add(-time.Minute)
		x.Evidence.QuoteRetrievedAt = x.Evidence.QuoteAt.Add(time.Minute)
	}
	for _, scale := range []int64{1, 5} {
		base := SyntheticFixture()
		for _, target := range []*int64{&base.NAVKopecks, &base.OpeningCashKopecks, &base.ExistingOFZValueKopecks, &base.ExistingOFZReceiptsKopecks, &base.ExistingOFZDV01KopecksPerBP, &base.CandidateCostKopecks, &base.CandidateMarkKopecks, &base.CandidateReceiptsKopecks, &base.CandidatePrincipalKopecks, &base.CandidateCouponKopecks, &base.CandidateTaxBasisKopecks, &base.CandidateDV01KopecksPerBP, &base.BuySlippageKopecks, &base.ForcedExitSlippageKopecks, &base.OFZAlternativeIncrementKopecks} {
			*target *= scale
		}
		variants := []Input{base}
		appendVariant := func(name string, change func(*Input)) {
			x := base
			x.Variant.Name = name
			change(&x)
			variants = append(variants, x)
		}
		appendVariant("ISSUE_3PCT_HYPOTHESIS", func(x *Input) { x.Variant.IssueLimitBPS = 300 })
		appendVariant("CASH_35PCT", func(x *Input) { x.Variant.IssueLimitBPS = 300; x.Variant.CashFloorBPS = 3500 })
		appendVariant("GROUP_2PCT", func(x *Input) { x.Variant.IssueLimitBPS = 300; x.Variant.GroupLimitBPS = 200 })
		appendVariant("DURATION_0_6Y", func(x *Input) { x.Variant.IssueLimitBPS = 300; x.Variant.DurationLimitBPSYears = 6000 })
		appendVariant("EXIT_1_DAY", func(x *Input) { x.Variant.IssueLimitBPS = 300; x.Variant.MaxExitDays = 1 })
		appendVariant("PARTICIPATION_5PCT", func(x *Input) { x.Variant.IssueLimitBPS = 300; x.Variant.MaxParticipationBPS = 500 })
		appendVariant("MIN_BENEFIT_100_RUB", func(x *Input) { x.Variant.IssueLimitBPS = 300; x.Variant.MinNetImprovementKopecks = 10000 * scale })
		appendVariant("TAX_RANKING_REVERSAL_NEAR_TIE", func(x *Input) { x.Variant.IssueLimitBPS = 300; x.OFZAlternativeIncrementKopecks = 57000 * scale })
		appendVariant("RESEARCH_15_MIN_30_MIN_OLD", func(x *Input) {
			x.Variant.IssueLimitBPS = 300
			x.Variant.ResearchMaxQuoteAgeSeconds = 900
			setQuoteAge(x, 30*time.Minute)
		})
		appendVariant("RESEARCH_1_HOUR_30_MIN_OLD", func(x *Input) { x.Variant.IssueLimitBPS = 300; setQuoteAge(x, 30*time.Minute) })
		appendVariant("POST_2027_EXIT_UNPRICED", func(x *Input) {
			x.Variant.IssueLimitBPS = 300
			x.CandidateMaturity = time.Date(2028, 6, 30, 0, 0, 0, 0, time.UTC)
		})
		appendVariant("QUALIFIED_ONLY_EXCLUDED", func(x *Input) { x.Variant.IssueLimitBPS = 300; x.Evidence.InvestorEligible = false })
		for _, in := range variants {
			result, err := Evaluate(in)
			if err != nil {
				return Report{}, err
			}
			r.Results = append(r.Results, result)
		}
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return Report{}, err
	}
	h := sha256.Sum256(raw)
	r.ReportSHA256 = hex.EncodeToString(h[:])
	return r, nil
}
