package optimizer

import (
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/scenario"
	"github.com/sigaziev/bond-screener/internal/policy/proposal"
)

// SyntheticFixture is a frozen, explicitly reconciled hypothetical research case.
// Its source labels are fixture identifiers, never market or account evidence.
func SyntheticFixture() Input {
	asOf := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	horizon := time.Date(2027, 12, 31, 0, 0, 0, 0, time.UTC)
	portfolio := scenario.Portfolio{AsOf: asOf, Horizon: horizon, CashKopecks: 30000000, VerifiedNAVKopecks: 30000000, MaxExitDays: 5, MaxLiquidityAgeDays: 7, MaxParticipationBPS: 1000, Positions: []scenario.Position{}, Synthetic: true}
	makeInstrument := func(id, issuer, group, sector string, ofz bool, bid, ask, receipt int64, maxLots int64) Instrument {
		p := scenario.Position{InstrumentRef: id, IssuerRef: issuer, GroupRef: group, Sector: sector, Currency: "RUB", IsOFZ: ofz, Lots: 1, CurrentValueKopecks: bid, FutureReceiptsKopecks: receipt, PrincipalRiskKopecks: bid, DV01KopecksPerBP: 15, DurationBPSYears: 5000, BaseLiquidationDays: 1, BaseParticipationBPS: 1000, LiquidityAsOf: asOf, LiquiditySourceRef: "hypothetical-liquidity-" + id, Maturity: time.Date(2027, 10, 1, 0, 0, 0, 0, time.UTC), SourceRefs: []string{"hypothetical-terms-" + id, "hypothetical-quote-" + id, "hypothetical-depth-" + id, "hypothetical-liquidity-" + id}}
		coupon := receipt - ask
		return Instrument{Position: p, CurrentLots: 0, MaxLots: maxLots, AvailableSellLots: 0, BidCleanKopecks: bid - 1000, AskCleanKopecks: ask - 1000, AccruedKopecks: 1000, BuySlippageKopecks: 20, SellSlippageKopecks: 20, TaxBasisKopecks: ask, FuturePrincipalKopecks: ask, FutureCouponKopecks: coupon, FutureTaxKopecks: (coupon*1500 + 9999) / 10000, FutureExitCostKopecks: 0, QuoteAsOf: asOf, QuoteSourceRef: "hypothetical-quote-" + id, TermsSourceRef: "hypothetical-terms-" + id, TaxSourceRef: "hypothetical-tax-review-" + id, CostSourceRef: "hypothetical-cost-review-" + id, ReferenceSourceRef: "hypothetical-reference-" + id, BuyDepthLots: maxLots, SellDepthLots: maxLots, TurnoverLotsPerDay: 20, DepthAsOf: asOf, DepthSourceRef: "hypothetical-depth-" + id, Eligible: true}
	}
	return Input{CaptureRef: "synthetic-m5b-capture", PortfolioRef: "synthetic-m5b-reconciled-portfolio", CostModelRef: "hypothetical-cost-model", Current: portfolio, Gates: proposal.Gates{AllAccountsComplete: true, Reconciled: true, PendingOrdersKnown: true, NoPendingOrders: true, SnapshotFresh: true, SourceCoverageComplete: true, EvidenceReviewed: true, GroupReviewed: true, InvestorEligible: true, TradingEnabled: true, TermsComplete: true, LiquiditySourced: true, CostModelReviewed: true, MarginDisabled: true, ShortDisabled: true, FlowAdjustedHighWaterAvailable: true, Synthetic: true, EvidenceRefs: []string{"hypothetical-reviewed-evidence"}}, Limits: proposal.ConservativeLimits(), Instruments: []Instrument{makeInstrument("hypothetical-corporate", "hypothetical-issuer", "hypothetical-group", "hypothetical-sector", false, 299000, 300000, 325000, 2), makeInstrument("hypothetical-ofz", "hypothetical-sovereign", "hypothetical-sovereign", "sovereign", true, 299000, 300000, 315000, 2)}, MaxStates: 1000}
}
