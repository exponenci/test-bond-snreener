// Package fundcash compares invented cash and fund scenarios without authorizing a trade.
package fundcash

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"time"
)

const Version = "synthetic-fund-cash-v2"

type Input struct {
	Synthetic                         bool      `json:"synthetic"`
	AsOf                              time.Time `json:"as_of"`
	Horizon                           time.Time `json:"horizon"`
	NAVKopecks                        int64     `json:"nav_kopecks"`
	OpeningCashKopecks                int64     `json:"opening_cash_kopecks"`
	AllocationBPS                     int64     `json:"allocation_bps"`
	CashFloorBPS                      int64     `json:"cash_floor_bps"`
	StressLimitBPS                    int64     `json:"stress_limit_bps"`
	OtherStressLossKopecks            int64     `json:"other_stress_loss_kopecks"`
	FundStressBPS                     int64     `json:"fund_stress_bps"`
	CommissionBPS                     int64     `json:"commission_bps"`
	BuySlippageKopecks                int64     `json:"buy_slippage_kopecks"`
	SellSlippageKopecks               int64     `json:"sell_slippage_kopecks"`
	TaxBasisKnown                     bool      `json:"tax_basis_known"`
	TaxBasisKopecks                   int64     `json:"tax_basis_kopecks"`
	TaxBasisAssumptionRef             string    `json:"tax_basis_assumption_ref"`
	QuotePublishedAt                  time.Time `json:"quote_published_at"`
	QuoteRetrievedAt                  time.Time `json:"quote_retrieved_at"`
	QuoteAt                           time.Time `json:"quote_at"`
	EvidencePublishedAt               time.Time `json:"evidence_published_at"`
	EvidenceRetrievedAt               time.Time `json:"evidence_retrieved_at"`
	BidKopecksPerUnit                 int64     `json:"bid_kopecks_per_unit"`
	AskKopecksPerUnit                 int64     `json:"ask_kopecks_per_unit"`
	HypotheticalExitBidKopecksPerUnit int64     `json:"hypothetical_exit_bid_kopecks_per_unit"`
	LotSizeUnits                      int64     `json:"lot_size_units"`
	BidDepthUnits                     int64     `json:"bid_depth_units"`
	AskDepthUnits                     int64     `json:"ask_depth_units"`
	HypotheticalExitDepthUnits        int64     `json:"hypothetical_exit_depth_units"`
	DailyTurnoverUnits                int64     `json:"daily_turnover_units"`
	ExitDays                          int64     `json:"exit_days"`
	BuySettlesAt                      time.Time `json:"buy_settles_at"`
	SellSettlesAt                     time.Time `json:"sell_settles_at"`
	QuoteRef                          string    `json:"quote_ref"`
	FeeRef                            string    `json:"fee_ref"`
	LiquidityRef                      string    `json:"liquidity_ref"`
	RiskRef                           string    `json:"risk_ref"`
	SettlementRef                     string    `json:"settlement_ref"`
	ScenarioRef                       string    `json:"scenario_ref"`
	FundExpenseRef                    string    `json:"fund_expense_ref"`
	ExitBidNetOfFundExpenses          bool      `json:"exit_bid_net_of_fund_expenses"`
}

type TaxCase struct {
	RateBPS                int64 `json:"rate_bps"`
	TaxKopecks             int64 `json:"tax_kopecks"`
	FundNetKopecks         int64 `json:"fund_net_kopecks"`
	IncrementVsCashKopecks int64 `json:"increment_vs_cash_kopecks"`
}

type Result struct {
	Version                   string    `json:"version"`
	State                     string    `json:"state"`
	ReasonCodes               []string  `json:"reason_codes"`
	Synthetic                 bool      `json:"synthetic"`
	RecommendationAllowed     bool      `json:"recommendation_allowed"`
	OrdersAllowed             bool      `json:"orders_allowed"`
	InputSHA256               string    `json:"input_sha256"`
	AsOf                      time.Time `json:"as_of"`
	Horizon                   time.Time `json:"horizon"`
	QuotePublishedAt          time.Time `json:"quote_published_at"`
	QuoteRetrievedAt          time.Time `json:"quote_retrieved_at"`
	QuoteAt                   time.Time `json:"quote_at"`
	EvidencePublishedAt       time.Time `json:"evidence_published_at"`
	EvidenceRetrievedAt       time.Time `json:"evidence_retrieved_at"`
	QuoteRef                  string    `json:"quote_ref"`
	FundExpenseRef            string    `json:"fund_expense_ref"`
	TaxBasisAssumptionRef     string    `json:"tax_basis_assumption_ref"`
	NAVKopecks                int64     `json:"nav_kopecks"`
	AllocationBPS             int64     `json:"allocation_bps"`
	CapitalKopecks            int64     `json:"fund_capital_kopecks"`
	Units                     int64     `json:"fund_units"`
	CurrentBidMarkKopecks     int64     `json:"current_bid_mark_kopecks"`
	CashAlternativeKopecks    int64     `json:"cash_alternative_kopecks"`
	PostBuyCashKopecks        int64     `json:"post_buy_cash_kopecks"`
	CashFloorKopecks          int64     `json:"cash_floor_kopecks"`
	BuyFeeKopecks             int64     `json:"buy_fee_kopecks"`
	SellFeeKopecks            int64     `json:"sell_fee_kopecks"`
	BuySlippageKopecks        int64     `json:"buy_slippage_kopecks"`
	SellSlippageKopecks       int64     `json:"sell_slippage_kopecks"`
	FundGrossProceedsKopecks  int64     `json:"fund_gross_proceeds_kopecks"`
	InterimStressLossKopecks  int64     `json:"interim_stress_loss_kopecks"`
	TerminalStressLossKopecks int64     `json:"terminal_stress_loss_kopecks"`
	StressCapKopecks          int64     `json:"stress_cap_kopecks"`
	TaxCases                  []TaxCase `json:"tax_cases,omitempty"`
	RankingStable             bool      `json:"ranking_stable"`
}

func mulDiv(a, b, d int64, ceil bool) (int64, bool) {
	if a < 0 || b < 0 || d <= 0 {
		return 0, false
	}
	n := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	q, r := new(big.Int).QuoRem(n, big.NewInt(d), new(big.Int))
	if ceil && r.Sign() != 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() {
		return 0, false
	}
	return q.Int64(), true
}

func sum(v ...int64) (int64, bool) {
	n := new(big.Int)
	for _, x := range v {
		n.Add(n, big.NewInt(x))
	}
	if !n.IsInt64() {
		return 0, false
	}
	return n.Int64(), true
}

func Compare(in Input) Result {
	raw, _ := json.Marshal(in)
	h := sha256.Sum256(raw)
	r := Result{Version: Version, State: "UNPRICED", Synthetic: true, InputSHA256: hex.EncodeToString(h[:]), AsOf: in.AsOf, Horizon: in.Horizon, QuotePublishedAt: in.QuotePublishedAt, QuoteRetrievedAt: in.QuoteRetrievedAt, QuoteAt: in.QuoteAt, EvidencePublishedAt: in.EvidencePublishedAt, EvidenceRetrievedAt: in.EvidenceRetrievedAt, QuoteRef: in.QuoteRef, FundExpenseRef: in.FundExpenseRef, TaxBasisAssumptionRef: in.TaxBasisAssumptionRef, NAVKopecks: in.NAVKopecks, AllocationBPS: in.AllocationBPS, ReasonCodes: []string{}}
	block := func(code string) Result { r.ReasonCodes = append(r.ReasonCodes, code); return r }
	if !in.Synthetic || in.AsOf.IsZero() || !in.Horizon.After(in.AsOf) || in.NAVKopecks <= 0 || in.OpeningCashKopecks < 0 || in.OpeningCashKopecks > in.NAVKopecks || in.AllocationBPS < 500 || in.AllocationBPS > 1000 || in.CashFloorBPS < 0 || in.CashFloorBPS > 10000 || in.StressLimitBPS != 500 || in.OtherStressLossKopecks < 0 || in.FundStressBPS <= 0 || in.FundStressBPS > 10000 || in.CommissionBPS != 4 || in.BuySlippageKopecks < 0 || in.SellSlippageKopecks < 0 || in.ExitDays < 1 || in.ExitDays > 5 || in.BidKopecksPerUnit <= 0 || in.AskKopecksPerUnit <= 0 || in.HypotheticalExitBidKopecksPerUnit <= 0 || in.LotSizeUnits <= 0 {
		return block("INVALID_SYNTHETIC_SCENARIO")
	}
	if in.QuoteRef == "" || in.FeeRef == "" || in.LiquidityRef == "" || in.RiskRef == "" || in.SettlementRef == "" || in.ScenarioRef == "" || in.FundExpenseRef == "" || !in.ExitBidNetOfFundExpenses || in.QuotePublishedAt.IsZero() || in.QuoteRetrievedAt.IsZero() || in.QuoteAt.IsZero() || in.QuotePublishedAt.After(in.QuoteAt) || in.QuoteAt.After(in.QuoteRetrievedAt) || in.QuoteRetrievedAt.After(in.AsOf) || in.AsOf.Sub(in.QuotePublishedAt) > 300*time.Second || in.AsOf.Sub(in.QuoteAt) > 300*time.Second || in.AsOf.Sub(in.QuoteRetrievedAt) > 300*time.Second || in.EvidencePublishedAt.IsZero() || in.EvidenceRetrievedAt.IsZero() || in.EvidencePublishedAt.After(in.EvidenceRetrievedAt) || in.EvidenceRetrievedAt.After(in.AsOf) || in.AsOf.Sub(in.EvidencePublishedAt) > 7*24*time.Hour || in.AsOf.Sub(in.EvidenceRetrievedAt) > 7*24*time.Hour || !in.BuySettlesAt.Equal(in.AsOf) || !in.SellSettlesAt.Equal(in.Horizon) {
		return block("MISSING_OR_STALE_EVIDENCE")
	}
	var ok bool
	target, ok := mulDiv(in.NAVKopecks, in.AllocationBPS, 10000, false)
	if !ok || target == 0 {
		return block("MONEY_OVERFLOW_OR_DUST")
	}
	lotGross, ok := mulDiv(in.AskKopecksPerUnit, in.LotSizeUnits, 1, false)
	if !ok || lotGross == 0 {
		return block("MONEY_OVERFLOW")
	}
	lots := target / lotGross
	r.Units, ok = mulDiv(lots, in.LotSizeUnits, 1, false)
	if !ok || r.Units == 0 {
		return block("MONEY_OVERFLOW_OR_DUST")
	}
	r.CapitalKopecks, ok = mulDiv(r.Units, in.AskKopecksPerUnit, 1, false)
	if !ok {
		return block("MONEY_OVERFLOW")
	}
	r.CurrentBidMarkKopecks, ok = mulDiv(r.Units, in.BidKopecksPerUnit, 1, false)
	if !ok {
		return block("MONEY_OVERFLOW")
	}
	r.CashFloorKopecks, ok = mulDiv(in.NAVKopecks, in.CashFloorBPS, 10000, true)
	if !ok {
		return block("MONEY_OVERFLOW")
	}
	r.StressCapKopecks, ok = mulDiv(in.NAVKopecks, in.StressLimitBPS, 10000, false)
	if !ok {
		return block("MONEY_OVERFLOW")
	}
	r.BuyFeeKopecks, ok = mulDiv(r.CapitalKopecks, in.CommissionBPS, 10000, true)
	if !ok {
		return block("MONEY_OVERFLOW")
	}
	r.FundGrossProceedsKopecks, ok = mulDiv(r.Units, in.HypotheticalExitBidKopecksPerUnit, 1, false)
	if !ok {
		return block("MONEY_OVERFLOW")
	}
	r.SellFeeKopecks, ok = mulDiv(r.FundGrossProceedsKopecks, in.CommissionBPS, 10000, true)
	if !ok {
		return block("MONEY_OVERFLOW")
	}
	r.CashAlternativeKopecks, ok = sum(r.CapitalKopecks, r.BuyFeeKopecks, in.BuySlippageKopecks)
	if !ok {
		return block("MONEY_OVERFLOW")
	}
	r.PostBuyCashKopecks, ok = sum(in.OpeningCashKopecks, -r.CashAlternativeKopecks)
	if !ok {
		return block("MONEY_OVERFLOW")
	}
	r.BuySlippageKopecks = in.BuySlippageKopecks
	r.SellSlippageKopecks = in.SellSlippageKopecks
	if in.AskDepthUnits < r.Units || in.BidDepthUnits < r.Units || in.HypotheticalExitDepthUnits < r.Units {
		return block("MISSING_DEPTH")
	}
	capacity, ok := mulDiv(in.DailyTurnoverUnits, 1000, 10000, false)
	if !ok || capacity == 0 || (r.Units-1)/capacity+1 > in.ExitDays {
		return block("INSUFFICIENT_LIQUIDITY")
	}
	// Halving turnover before applying participation also rounds odd units conservatively.
	stressedCapacity, ok := mulDiv(in.DailyTurnoverUnits/2, 1000, 10000, false)
	if !ok || stressedCapacity == 0 || (r.Units-1)/stressedCapacity+1 > in.ExitDays {
		return block("STRESSED_LIQUIDITY_INSUFFICIENT")
	}
	if r.PostBuyCashKopecks < r.CashFloorKopecks {
		r.State = "BLOCKED"
		return block("CASH_FLOOR_BREACH")
	}
	interimStressedMark, ok := mulDiv(r.CurrentBidMarkKopecks, 10000-in.FundStressBPS, 10000, false)
	if !ok {
		return block("MONEY_OVERFLOW")
	}
	interimExitFee, ok := mulDiv(interimStressedMark, in.CommissionBPS, 10000, true)
	if !ok {
		return block("MONEY_OVERFLOW")
	}
	if !in.TaxBasisKnown || in.TaxBasisAssumptionRef == "" || in.TaxBasisKopecks != r.CapitalKopecks {
		return block("UNKNOWN_TAX_BASIS")
	}
	interimTax, ok := stressTax(interimStressedMark, in.TaxBasisKopecks)
	if !ok {
		return block("MONEY_OVERFLOW")
	}
	r.InterimStressLossKopecks, ok = sum(in.OtherStressLossKopecks, r.CashAlternativeKopecks, -interimStressedMark, interimExitFee, in.SellSlippageKopecks, interimTax)
	if !ok {
		return block("MONEY_OVERFLOW")
	}
	terminalReference := r.FundGrossProceedsKopecks
	if r.CurrentBidMarkKopecks < terminalReference {
		terminalReference = r.CurrentBidMarkKopecks
	}
	terminalStressedMark, ok := mulDiv(terminalReference, 10000-in.FundStressBPS, 10000, false)
	if !ok {
		return block("MONEY_OVERFLOW")
	}
	terminalTax, ok := stressTax(terminalStressedMark, in.TaxBasisKopecks)
	if !ok {
		return block("MONEY_OVERFLOW")
	}
	r.TerminalStressLossKopecks, ok = sum(in.OtherStressLossKopecks, r.CashAlternativeKopecks, -terminalStressedMark, r.SellFeeKopecks, in.SellSlippageKopecks, terminalTax)
	if !ok {
		return block("MONEY_OVERFLOW")
	}
	if r.InterimStressLossKopecks < 0 {
		r.InterimStressLossKopecks = 0
	}
	if r.TerminalStressLossKopecks < 0 {
		r.TerminalStressLossKopecks = 0
	}
	if r.InterimStressLossKopecks > r.StressCapKopecks || r.TerminalStressLossKopecks > r.StressCapKopecks {
		r.State = "BLOCKED"
		return block("FIVE_PERCENT_STRESS_BREACH")
	}
	profit, ok := sum(r.FundGrossProceedsKopecks, -in.TaxBasisKopecks)
	if !ok {
		return block("MONEY_OVERFLOW")
	}
	if profit < 0 {
		profit = 0
	}
	for _, rate := range []int64{1500, 1700} {
		tax, valid := mulDiv(profit, rate, 10000, true)
		if !valid {
			return block("MONEY_OVERFLOW")
		}
		net, valid := sum(r.FundGrossProceedsKopecks, -r.SellFeeKopecks, -in.SellSlippageKopecks, -tax)
		if !valid {
			return block("MONEY_OVERFLOW")
		}
		delta, valid := sum(net, -r.CashAlternativeKopecks)
		if !valid {
			return block("MONEY_OVERFLOW")
		}
		r.TaxCases = append(r.TaxCases, TaxCase{RateBPS: rate, TaxKopecks: tax, FundNetKopecks: net, IncrementVsCashKopecks: delta})
	}
	r.RankingStable = (r.TaxCases[0].IncrementVsCashKopecks > 0 && r.TaxCases[1].IncrementVsCashKopecks > 0) || (r.TaxCases[0].IncrementVsCashKopecks <= 0 && r.TaxCases[1].IncrementVsCashKopecks <= 0)
	r.State = "ABSTAIN"
	if !r.RankingStable {
		r.ReasonCodes = append(r.ReasonCodes, "TAX_SENSITIVITY_RANKING_REVERSAL")
	}
	r.ReasonCodes = append(r.ReasonCodes, "SYNTHETIC_RESEARCH_ONLY")
	return r
}

func stressTax(mark, basis int64) (int64, bool) {
	profit, ok := sum(mark, -basis)
	if !ok {
		return 0, false
	}
	if profit <= 0 {
		return 0, true
	}
	return mulDiv(profit, 1700, 10000, true)
}
