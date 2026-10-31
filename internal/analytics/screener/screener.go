// Package screener evaluates a captured bond inventory without producing orders.
package screener

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/bond"
	"github.com/sigaziev/bond-screener/internal/policy/ownerprofile"
)

const EngineVersion = "m3d-screener-v1"

type Reason string

const (
	MissingInventory                Reason = "INVENTORY_MISSING"
	IdentifierConflict              Reason = "IDENTIFIER_CONFLICT"
	MappingConflict                 Reason = "ISSUER_GROUP_MAPPING_CONFLICT"
	CoverageConflict                Reason = "INVENTORY_COVERAGE_CONFLICT"
	CoverageUnverified              Reason = "INVENTORY_COVERAGE_UNVERIFIED"
	Inaccessible                    Reason = "ACCOUNT_ACCESS_UNAVAILABLE"
	QualifiedUnknown                Reason = "QUALIFICATION_UNVERIFIED"
	QualifiedForbidden              Reason = "QUALIFIED_ONLY_NON_QUALIFIED_OWNER"
	RequiredTestUnknown             Reason = "REQUIRED_TEST_UNVERIFIED"
	TradingUnavailable              Reason = "TRADING_UNAVAILABLE"
	BuyUnavailable                  Reason = "BUY_UNAVAILABLE"
	SellUnavailable                 Reason = "SELL_UNAVAILABLE"
	UnsupportedAnalytics            Reason = "ANALYTICS_UNSUPPORTED"
	Thirty360Unverified             Reason = bond.Thirty360UnverifiedCode
	CurrencyFiltered                Reason = "CURRENCY_FILTER"
	CouponFiltered                  Reason = "COUPON_FILTER"
	MaturityFiltered                Reason = "MATURITY_FILTER"
	RatingFiltered                  Reason = "RATING_FILTER"
	RatingUnknown                   Reason = "RATING_UNKNOWN"
	DurationFiltered                Reason = "DURATION_FILTER"
	LotFiltered                     Reason = "LOT_FILTER"
	ConcentrationUnknown            Reason = "CONCENTRATION_UNVERIFIED"
	QuoteMissing                    Reason = "EXECUTABLE_QUOTE_MISSING"
	QuoteStale                      Reason = "EXECUTABLE_QUOTE_STALE"
	QuoteFuture                     Reason = "EXECUTABLE_QUOTE_AFTER_CAPTURE"
	QuoteInvalid                    Reason = "EXECUTABLE_QUOTE_INVALID"
	PriceSourceMismatch             Reason = "ANALYSIS_BOOK_ASK_MISMATCH"
	QuoteCurrencyMismatch           Reason = "ORDER_BOOK_CURRENCY_MISMATCH"
	OrderBookInconsistent           Reason = "ORDER_BOOK_INCONSISTENT"
	ProvenanceMissing               Reason = "PROVENANCE_MISSING"
	AskDepthInsufficient            Reason = "ASK_DEPTH_INSUFFICIENT"
	BidDepthInsufficient            Reason = "BID_DEPTH_INSUFFICIENT"
	LiquidityMissing                Reason = "LIQUIDITY_MISSING"
	LiquidityStale                  Reason = "LIQUIDITY_STALE"
	TurnoverFiltered                Reason = "TURNOVER_FILTER"
	ZeroTradeFiltered               Reason = "ZERO_TRADE_FILTER"
	LiquidationCapacityInsufficient Reason = "LIQUIDATION_CAPACITY_INSUFFICIENT"
	CurveUnavailable                Reason = "CURVE_UNAVAILABLE"
	CurveStale                      Reason = "CURVE_STALE"
	CurveOutOfRange                 Reason = "CURVE_OUT_OF_RANGE"
	TaxModelIncomplete              Reason = "TAX_MODEL_INCOMPLETE"
	HorizonExitUnpriced             Reason = "HORIZON_EXIT_UNPRICED"
	ExitPathUncertain               Reason = "EXIT_PATH_UNCERTAIN"
	Matured                         Reason = "MATURED"
)

type Quote struct {
	PriceKopecks int64     `json:"price_kopecks"`
	DepthLots    int64     `json:"depth_lots"`
	Convention   string    `json:"convention"`
	PriceUnit    string    `json:"price_unit"`
	ObservedAt   time.Time `json:"observed_at"`
	SourceFactID string    `json:"source_fact_id"`
}

type Liquidity struct {
	WindowDays    int       `json:"window_days"`
	TradedDays    int       `json:"traded_days"`
	ZeroTradeDays int       `json:"zero_trade_days"`
	TurnoverLots  int64     `json:"turnover_lots"`
	Through       time.Time `json:"through"`
	SourceFactID  string    `json:"source_fact_id"`
}

type CurvePoint struct {
	CurveRef     string    `json:"curve_ref"`
	Version      string    `json:"version"`
	TenorDays    int64     `json:"tenor_days"`
	YieldBPS     int64     `json:"yield_bps"`
	PublishedAt  time.Time `json:"published_at"`
	ObservedAt   time.Time `json:"observed_at"`
	SourceFactID string    `json:"source_fact_id"`
}

type Filters struct {
	Currency            string   `json:"currency,omitempty"`
	CouponType          string   `json:"coupon_type,omitempty"`
	Ratings             []string `json:"ratings,omitempty"`
	MaxMaturityDays     int      `json:"max_maturity_days,omitempty"`
	MaxDurationYears    float64  `json:"max_duration_years,omitempty"`
	MaxLotKopecks       int64    `json:"max_lot_kopecks,omitempty"`
	MinTurnoverLots     int64    `json:"min_turnover_lots,omitempty"`
	MaxZeroTradeDays    int      `json:"max_zero_trade_days,omitempty"`
	MaxGroupWeightBPS   int64    `json:"max_group_weight_bps,omitempty"`
	MaxQuoteAgeSeconds  int64    `json:"max_quote_age_seconds,omitempty"`
	MaxCurveAgeDays     int      `json:"max_curve_age_days,omitempty"`
	MaxLiquidityAgeDays int      `json:"max_liquidity_age_days,omitempty"`
	MaxParticipationBPS int64    `json:"max_participation_bps,omitempty"`
	MaxLiquidationDays  int64    `json:"max_liquidation_days,omitempty"`
}

func DefaultFilters() Filters {
	return Filters{Currency: "RUB", CouponType: "FIXED", MaxQuoteAgeSeconds: 3600, MaxCurveAgeDays: 7, MaxLiquidityAgeDays: 7, MaxZeroTradeDays: 19, MaxParticipationBPS: 1000, MaxLiquidationDays: 5}
}

type Candidate struct {
	InstrumentRef string     `json:"instrument_ref"`
	ISIN          string     `json:"isin,omitempty"`
	Currency      string     `json:"currency,omitempty"`
	CouponType    string     `json:"coupon_type,omitempty"`
	Rating        string     `json:"rating,omitempty"`
	GroupRef      string     `json:"group_ref,omitempty"`
	Maturity      time.Time  `json:"maturity,omitempty"`
	Accessible    bool       `json:"accessible"`
	QualifiedOnly bool       `json:"qualified_only"`
	RequiredTests []string   `json:"required_tests,omitempty"`
	Trading       bool       `json:"trading"`
	BuyAvailable  *bool      `json:"buy_available,omitempty"`
	SellAvailable *bool      `json:"sell_available,omitempty"`
	LotSize       int64      `json:"lot_size,omitempty"`
	Ask           *Quote     `json:"ask,omitempty"`
	Bid           *Quote     `json:"bid,omitempty"`
	Liquidity     *Liquidity `json:"liquidity,omitempty"`
	// Direct caller-built analyses are research inputs; owner screening uses the capture-backed convention gate.
	Analysis        *bond.Analysis `json:"analysis,omitempty"`
	AnalyticsReason string         `json:"analytics_reason,omitempty"`
	BaseReasons     []Reason       `json:"base_reasons,omitempty"`
}

type CurveDiagnostic struct {
	State          string  `json:"state"`
	Method         string  `json:"method"`
	LowerTenorDays int64   `json:"lower_tenor_days,omitempty"`
	UpperTenorDays int64   `json:"upper_tenor_days,omitempty"`
	BenchmarkBPS   float64 `json:"benchmark_bps,omitempty"`
	GapBPS         float64 `json:"duration_matched_yield_gap_bps,omitempty"`
	ResidualState  string  `json:"fit_residual_state"`
}

type Cost struct {
	Basis               string `json:"basis"`
	BuyNotionalKopecks  int64  `json:"buy_notional_kopecks"`
	SellNotionalKopecks int64  `json:"sell_notional_kopecks"`
	BuyFeeKopecks       int64  `json:"buy_fee_kopecks"`
	SellFeeKopecks      int64  `json:"sell_fee_kopecks"`
	BidAskKopecks       int64  `json:"bid_ask_kopecks"`
	RoundTripKopecks    int64  `json:"round_trip_kopecks"`
	CouponTaxKopecks    int64  `json:"illustrative_coupon_tax_kopecks"`
	TaxAssumption       string `json:"tax_assumption"`
	ExitAssumption      string `json:"exit_assumption"`
	SlippageState       string `json:"slippage_state"`
}

type Row struct {
	Candidate
	Reasons                  []Reason        `json:"reasons"`
	Warnings                 []Reason        `json:"warnings,omitempty"`
	TaxModelIncomplete       bool            `json:"tax_model_incomplete"`
	Eligible                 bool            `json:"eligible"`
	Rank                     int             `json:"rank,omitempty"`
	ScoreBPS                 *float64        `json:"illustrative_hold_yield_bps,omitempty"`
	DV01Kopecks              *int64          `json:"dv01_kopecks,omitempty"`
	DV01Basis                string          `json:"dv01_basis,omitempty"`
	EstimatedLiquidationDays *int64          `json:"estimated_liquidation_days,omitempty"`
	MaturityBucket           string          `json:"maturity_bucket,omitempty"`
	DurationBucket           string          `json:"duration_bucket,omitempty"`
	Curve                    CurveDiagnostic `json:"curve"`
	Cost                     *Cost           `json:"cost,omitempty"`
}

type Input struct {
	AsOf                time.Time
	Horizon             time.Time
	CommissionBPS       int64
	IncomeTaxBPS        int64
	Filters             Filters
	Candidates          []Candidate
	Curve               []CurvePoint
	PortfolioReconciled bool
	InvestorClass       string
}

func add(row *Row, reason Reason) {
	if !slices.Contains(row.Reasons, reason) {
		row.Reasons = append(row.Reasons, reason)
	}
}

func bucket(years float64) string {
	switch {
	case years <= 1:
		return "<=1Y"
	case years <= 3:
		return "1-3Y"
	case years <= 5:
		return "3-5Y"
	default:
		return ">5Y"
	}
}

func fee(amount, bps int64) (int64, bool) {
	if amount < 0 || bps < 0 || bps > 10000 {
		return 0, false
	}
	return (amount/10000)*bps + ((amount%10000)*bps+9999)/10000, true
}

func checkedProduct(a, b int64) (int64, bool) {
	if a <= 0 || b <= 0 || a > math.MaxInt64/b {
		return 0, false
	}
	return a * b, true
}

func checkedNonnegativeProduct(a, b int64) (int64, bool) {
	if a < 0 || b <= 0 || a > math.MaxInt64/b {
		return 0, false
	}
	return a * b, true
}

func checkedSignedAdd(a, b int64) (int64, bool) {
	if b > 0 && a > math.MaxInt64-b || b < 0 && a < math.MinInt64-b {
		return 0, false
	}
	return a + b, true
}

// interpolate returns a bounded duration-matched zero-curve yield; it does not extrapolate.
func interpolate(points []CurvePoint, years float64, asOf time.Time, maxAgeDays int) CurveDiagnostic {
	d := CurveDiagnostic{State: "UNAVAILABLE", Method: "linear tenor interpolation of CBR OFZ zero curve; coupon-bond yield gap, not Z-spread", ResidualState: "UNAVAILABLE_NO_FIT_RESIDUAL"}
	if len(points) < 2 || !isFinite(years) || years <= 0 {
		return d
	}
	ordered := slices.Clone(points)
	slices.SortFunc(ordered, func(a, b CurvePoint) int { return cmp.Compare(a.TenorDays, b.TenorDays) })
	first := ordered[0]
	for i, p := range ordered {
		if p.TenorDays <= 0 || p.PublishedAt.IsZero() || p.ObservedAt.IsZero() || p.PublishedAt.After(asOf) || p.ObservedAt.After(asOf) || p.SourceFactID == "" || p.CurveRef == "" || p.Version == "" || p.CurveRef != first.CurveRef || p.Version != first.Version || !p.ObservedAt.Equal(first.ObservedAt) || !p.PublishedAt.Equal(first.PublishedAt) || i > 0 && ordered[i-1].TenorDays == p.TenorDays {
			return d
		}
		if maxAgeDays > 0 && asOf.Sub(p.ObservedAt) > time.Duration(maxAgeDays)*24*time.Hour {
			d.State = "STALE"
			return d
		}
	}
	target := years * 365
	if target < float64(ordered[0].TenorDays) || target > float64(ordered[len(ordered)-1].TenorDays) {
		d.State = "OUT_OF_RANGE"
		return d
	}
	for i := 1; i < len(ordered); i++ {
		lo, hi := ordered[i-1], ordered[i]
		if target > float64(hi.TenorDays) {
			continue
		}
		weight := (target - float64(lo.TenorDays)) / float64(hi.TenorDays-lo.TenorDays)
		d.State = "OK"
		d.LowerTenorDays, d.UpperTenorDays = lo.TenorDays, hi.TenorDays
		d.BenchmarkBPS = float64(lo.YieldBPS) + weight*float64(hi.YieldBPS-lo.YieldBPS)
		return d
	}
	return d
}

func isFinite(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) }

func Evaluate(in Input) ([]Row, error) {
	if in.AsOf.IsZero() || in.Horizon.IsZero() || in.CommissionBPS < 0 || in.CommissionBPS > 10000 || in.IncomeTaxBPS < 0 || in.IncomeTaxBPS > 10000 || in.Filters.MaxDurationYears < 0 || !isFinite(in.Filters.MaxDurationYears) || in.Filters.MaxQuoteAgeSeconds <= 0 || in.Filters.MaxCurveAgeDays <= 0 || in.Filters.MaxLiquidityAgeDays <= 0 || in.Filters.MaxParticipationBPS <= 0 || in.Filters.MaxParticipationBPS > 10000 || in.Filters.MaxLiquidationDays <= 0 || in.Filters.MaxLiquidationDays > 3650 {
		return nil, errors.New("invalid screener input")
	}
	rows := make([]Row, 0, len(in.Candidates))
	for _, candidate := range in.Candidates {
		row := Row{Candidate: candidate, Reasons: slices.Clone(candidate.BaseReasons)}
		if !candidate.Accessible {
			add(&row, Inaccessible)
		}
		if candidate.QualifiedOnly {
			if in.InvestorClass == ownerprofile.NonQualified {
				add(&row, QualifiedForbidden)
			} else {
				add(&row, QualifiedUnknown)
			}
		}
		if len(candidate.RequiredTests) > 0 {
			add(&row, RequiredTestUnknown)
		}
		if !candidate.Trading {
			add(&row, TradingUnavailable)
		}
		if candidate.BuyAvailable == nil || !*candidate.BuyAvailable {
			add(&row, BuyUnavailable)
		}
		if candidate.SellAvailable == nil || !*candidate.SellAvailable {
			add(&row, SellUnavailable)
		}
		if candidate.Analysis == nil || candidate.Analysis.YTM.State != "OK" || candidate.Analysis.YTW.State != "OK" || candidate.Analysis.ModifiedDurationYears.State != "OK" {
			add(&row, UnsupportedAnalytics)
		}
		if in.Filters.Currency != "" && candidate.Currency != in.Filters.Currency {
			add(&row, CurrencyFiltered)
		}
		if in.Filters.CouponType != "" && candidate.CouponType != in.Filters.CouponType {
			add(&row, CouponFiltered)
		}
		if len(in.Filters.Ratings) > 0 {
			if candidate.Rating == "" {
				add(&row, RatingUnknown)
			} else if !slices.Contains(in.Filters.Ratings, candidate.Rating) {
				add(&row, RatingFiltered)
			}
		}
		if candidate.Maturity.IsZero() {
			add(&row, UnsupportedAnalytics)
		} else {
			maturityDays := int(candidate.Maturity.Sub(in.AsOf).Hours() / 24)
			if maturityDays < 0 {
				add(&row, Matured)
			}
			row.MaturityBucket = bucket(float64(maturityDays) / 365)
			if in.Filters.MaxMaturityDays > 0 && maturityDays > in.Filters.MaxMaturityDays {
				add(&row, MaturityFiltered)
			}
			if candidate.Maturity.After(in.Horizon) {
				add(&row, HorizonExitUnpriced)
			}
		}
		if candidate.Analysis != nil && len(candidate.Analysis.OfferYields) > 0 {
			add(&row, ExitPathUncertain)
		}
		if candidate.Analysis != nil {
			for _, flow := range candidate.Analysis.BuyerCashFlows {
				if flow.PaymentDate.After(in.Horizon) {
					add(&row, HorizonExitUnpriced)
				}
			}
		}
		if candidate.Analysis != nil && candidate.Analysis.ModifiedDurationYears.State == "OK" {
			duration := candidate.Analysis.ModifiedDurationYears.Value
			row.DurationBucket = bucket(duration)
			if !isFinite(duration) || duration <= 0 {
				add(&row, UnsupportedAnalytics)
			} else if in.Filters.MaxDurationYears > 0 && duration > in.Filters.MaxDurationYears {
				add(&row, DurationFiltered)
			}
			if notional, ok := checkedProduct(candidate.Analysis.DirtyKopecks, candidate.LotSize); isFinite(duration) && duration > 0 && ok && duration <= float64(math.MaxInt64)/float64(notional) {
				v := int64(math.Round(float64(notional) * duration / 10000))
				row.DV01Kopecks = &v
				row.DV01Basis = "per one lot, rounded to nearest kopeck for a +1 bp yield move"
			}
			row.Curve = interpolate(in.Curve, duration, in.AsOf, in.Filters.MaxCurveAgeDays)
			if row.Curve.State == "OK" {
				row.Curve.GapBPS = candidate.Analysis.YTM.Value*10000 - row.Curve.BenchmarkBPS
			}
		} else {
			row.Curve = CurveDiagnostic{State: "UNAVAILABLE"}
		}
		switch row.Curve.State {
		case "OK":
		case "STALE":
			add(&row, CurveStale)
		case "OUT_OF_RANGE":
			add(&row, CurveOutOfRange)
		default:
			add(&row, CurveUnavailable)
		}
		if candidate.Ask == nil || candidate.Bid == nil {
			add(&row, QuoteMissing)
		} else {
			if candidate.Ask.ObservedAt.After(in.AsOf) || candidate.Bid.ObservedAt.After(in.AsOf) {
				add(&row, QuoteFuture)
			}
			if in.Filters.MaxQuoteAgeSeconds > 0 && (in.AsOf.Sub(candidate.Ask.ObservedAt) > time.Duration(in.Filters.MaxQuoteAgeSeconds)*time.Second || in.AsOf.Sub(candidate.Bid.ObservedAt) > time.Duration(in.Filters.MaxQuoteAgeSeconds)*time.Second) {
				add(&row, QuoteStale)
			}
			if candidate.Ask.PriceKopecks <= 0 || candidate.Bid.PriceKopecks <= 0 || candidate.Bid.PriceKopecks > candidate.Ask.PriceKopecks || candidate.LotSize <= 0 || candidate.Ask.PriceUnit != "KOPECKS_PER_BOND" || candidate.Bid.PriceUnit != "KOPECKS_PER_BOND" {
				add(&row, QuoteInvalid)
			}
			if candidate.Ask.SourceFactID == "" || candidate.Bid.SourceFactID == "" {
				add(&row, ProvenanceMissing)
			}
			if candidate.Analysis != nil && (candidate.Analysis.Quote.PriceKopecks != candidate.Ask.PriceKopecks || candidate.Analysis.Quote.Convention != candidate.Ask.Convention || !candidate.Analysis.Quote.AsOf.Equal(candidate.Ask.ObservedAt)) {
				add(&row, PriceSourceMismatch)
			}
			if candidate.Ask.DepthLots < 1 {
				add(&row, AskDepthInsufficient)
			}
			if candidate.Bid.DepthLots < 1 {
				add(&row, BidDepthInsufficient)
			}
			if candidate.Analysis != nil && candidate.Ask.PriceKopecks > 0 && candidate.Bid.PriceKopecks > 0 && candidate.Bid.PriceKopecks <= candidate.Ask.PriceKopecks && candidate.Ask.Convention == candidate.Bid.Convention {
				buyDirty := candidate.Analysis.DirtyKopecks
				bidDirty := candidate.Bid.PriceKopecks
				if candidate.Bid.Convention == "CLEAN" {
					var valid bool
					bidDirty, valid = checkedSignedAdd(bidDirty, candidate.Analysis.AccruedKopecks)
					if !valid {
						add(&row, QuoteInvalid)
					}
				}
				buyNotional, ok1 := checkedProduct(buyDirty, candidate.LotSize)
				sellNotional, ok2 := checkedProduct(bidDirty, candidate.LotSize)
				buyFee, ok3 := fee(buyNotional, in.CommissionBPS)
				sellFee, ok4 := fee(sellNotional, in.CommissionBPS)
				if !ok1 || !ok2 || !ok3 || !ok4 || buyNotional < sellNotional || buyNotional > math.MaxInt64-buyFee || buyNotional-sellNotional > math.MaxInt64-buyFee-sellFee {
					add(&row, QuoteInvalid)
				} else {
					spread := buyNotional - sellNotional
					row.Cost = &Cost{Basis: "one executable lot, dirty consideration including accrued interest", BuyNotionalKopecks: buyNotional, SellNotionalKopecks: sellNotional, BuyFeeKopecks: buyFee, SellFeeKopecks: sellFee, BidAskKopecks: spread, RoundTripKopecks: buyFee + sellFee + spread, TaxAssumption: fmt.Sprintf("provisional coupon-only %.2f%% owner planning assumption; capital-gain and withholding treatment unverified", float64(in.IncomeTaxBPS)/100), ExitAssumption: "hypothetical immediate bid-side exit; future bid is unknown", SlippageState: "UNMODELED"}
					if in.Filters.MaxLotKopecks > 0 && buyNotional+buyFee > in.Filters.MaxLotKopecks {
						add(&row, LotFiltered)
					}
				}
			} else if candidate.Analysis != nil && candidate.Ask != nil && candidate.Bid != nil {
				add(&row, QuoteInvalid)
			}
		}
		if candidate.Liquidity == nil {
			add(&row, LiquidityMissing)
		} else {
			l := candidate.Liquidity
			if l.SourceFactID == "" {
				add(&row, ProvenanceMissing)
			}
			if l.Through.After(in.AsOf) || in.Filters.MaxLiquidityAgeDays > 0 && in.AsOf.Sub(l.Through) > time.Duration(in.Filters.MaxLiquidityAgeDays+1)*24*time.Hour {
				add(&row, LiquidityStale)
			}
			if l.WindowDays <= 0 || l.WindowDays > 3650 || l.TradedDays <= 0 || l.ZeroTradeDays < 0 || l.TradedDays+l.ZeroTradeDays != l.WindowDays || l.TurnoverLots <= 0 {
				add(&row, LiquidityMissing)
			} else {
				var days int64
				if l.TurnoverLots > math.MaxInt64/in.Filters.MaxParticipationBPS {
					days = 1
				} else {
					denominator := l.TurnoverLots * in.Filters.MaxParticipationBPS
					numerator := int64(l.WindowDays) * 10000
					days = numerator / denominator
					if numerator%denominator != 0 {
						days++
					}
				}
				row.EstimatedLiquidationDays = &days
				if days > in.Filters.MaxLiquidationDays {
					add(&row, LiquidationCapacityInsufficient)
				}
			}
			if in.Filters.MinTurnoverLots > 0 && l.TurnoverLots < in.Filters.MinTurnoverLots {
				add(&row, TurnoverFiltered)
			}
			if l.ZeroTradeDays > in.Filters.MaxZeroTradeDays {
				add(&row, ZeroTradeFiltered)
			}
		}
		if in.Filters.MaxGroupWeightBPS > 0 && !in.PortfolioReconciled {
			add(&row, ConcentrationUnknown)
		}
		if row.Cost != nil && candidate.Analysis != nil {
			var tax int64
			for _, flow := range candidate.Analysis.BuyerCashFlows {
				if flow.Component != "COUPON" || flow.PaymentDate.After(in.Horizon) {
					continue
				}
				flowLot, lotOK := checkedNonnegativeProduct(flow.AmountKopecks, candidate.LotSize)
				charge, ok := fee(flowLot, in.IncomeTaxBPS)
				if !lotOK || !ok || tax > math.MaxInt64-charge {
					add(&row, TaxModelIncomplete)
					break
				}
				tax += charge
			}
			row.Cost.CouponTaxKopecks = tax
		}
		// A precise after-tax score would require owner-specific tax basis and exit treatment.
		row.Warnings = append(row.Warnings, TaxModelIncomplete)
		row.TaxModelIncomplete = true
		slices.Sort(row.Reasons)
		row.Eligible = len(row.Reasons) == 0
		if row.Eligible && row.Cost != nil && candidate.Analysis != nil {
			initial, ok := checkedProduct(candidate.Analysis.DirtyKopecks, candidate.LotSize)
			if !ok || initial > math.MaxInt64-row.Cost.BuyFeeKopecks {
				add(&row, QuoteInvalid)
			} else {
				flows := make([]bond.CashFlow, 0, len(candidate.Analysis.BuyerCashFlows))
				for _, flow := range candidate.Analysis.BuyerCashFlows {
					amount, valid := checkedNonnegativeProduct(flow.AmountKopecks, candidate.LotSize)
					if !valid {
						add(&row, UnsupportedAnalytics)
						break
					}
					if flow.Component == "COUPON" {
						charge, valid := fee(amount, in.IncomeTaxBPS)
						if !valid || charge > amount {
							add(&row, TaxModelIncomplete)
							break
						}
						amount -= charge
					}
					flow.AmountKopecks = amount
					flows = append(flows, flow)
				}
				if len(row.Reasons) == 0 {
					y := bond.Yield(flows, candidate.Analysis.SettlementDate, initial+row.Cost.BuyFeeKopecks)
					if y.State == "OK" && isFinite(y.Value) {
						value := y.Value * 10000
						row.ScoreBPS = &value
					} else {
						add(&row, UnsupportedAnalytics)
					}
				}
			}
		}
		slices.Sort(row.Reasons)
		row.Eligible = len(row.Reasons) == 0
		rows = append(rows, row)
	}
	slices.SortFunc(rows, func(a, b Row) int {
		if a.Eligible != b.Eligible {
			if a.Eligible {
				return -1
			}
			return 1
		}
		if a.ScoreBPS != nil && b.ScoreBPS != nil && *a.ScoreBPS != *b.ScoreBPS {
			if *a.ScoreBPS > *b.ScoreBPS {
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
	for i := range rows {
		if rows[i].Eligible {
			rows[i].Rank = i + 1
		}
	}
	return rows, nil
}
