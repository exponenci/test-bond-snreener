package strategy

import (
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/dated"
	"github.com/sigaziev/bond-screener/internal/analytics/optimizer"
)

// SyntheticFixture is invented research data, not an owner-account snapshot.
func SyntheticFixture() (Input, error) {
	d, err := optimizer.DatedSyntheticFixture()
	if err != nil {
		return Input{}, err
	}
	asOf := d.Base.Current.AsOf
	horizon := d.Base.Current.Horizon
	known := asOf.Add(-time.Hour)
	quotedAt := asOf.Add(-time.Minute)
	issue := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	corp := d.Schedules[0]
	corp.Exit = pointer(dated.Pin("hypothetical-m5e-2027-corporate-exit", "m5e-v1", dated.ExitAssumption{
		HorizonDate: horizon, DirtyBidKopecks: 30001, StressedDirtyBidKopecks: 29000,
		SlippageKopecks: 20, DepthLots: 3, TurnoverLotsPerDay: 50,
		BaseLiquidationDays: 2, StressedLiquidationDays: 4, HypotheticalFutureBidOnly: true,
	}, known, known, issue))
	ofz := d.Schedules[1]
	makeQuote := func() Quote {
		return Quote{ObservedAt: quotedAt, SettlementAt: asOf, AccruedKopecks: d.Base.Instruments[0].AccruedKopecks,
			BidCleanKopecks: d.Base.Instruments[0].BidCleanKopecks, AskCleanKopecks: d.Base.Instruments[0].AskCleanKopecks,
			BidDirtyKopecks: 299000, AskDirtyKopecks: 300000,
			BuySlippageKopecks: 20, SellSlippageKopecks: 20, BidDepthLots: 3, AskDepthLots: 3, TurnoverLotsPerDay: 50}
	}
	corporateQuote := makeQuote()
	ofzQuote := makeQuote()
	ofzQuote.AccruedKopecks = d.Base.Instruments[1].AccruedKopecks
	ofzQuote.BidCleanKopecks = d.Base.Instruments[1].BidCleanKopecks
	ofzQuote.AskCleanKopecks = d.Base.Instruments[1].AskCleanKopecks
	deposit := Pin("hypothetical-m5e-bank-offer", "m5e-v1", DepositOffer{
		BankRef: "hypothetical-bank", RateBPS: 1, StartAt: asOf, OfferValidThrough: asOf.Add(24 * time.Hour), Maturity: horizon,
		EarlyWithdrawalTermsRef: "hypothetical-early-withdrawal", EarlyWithdrawalDays: 2, EarlyWithdrawalHaircutBPS: 0, OwnerBankExposureRef: "hypothetical-bank-exposure",
		InsuranceReviewRef: "hypothetical-insurance-review", AggregateTaxRef: "hypothetical-2027-aggregate-tax",
		VerifiedInsuranceLimitKopecks: 140000000, InterestAtMaturity: true,
	}, known, known, issue)
	return Input{AsOf: asOf, Horizon: horizon, OpeningCashKopecks: 59402000, OpeningSettledKopecks: 59402000,
		OpeningNAVKopecks: 60000000,
		HeldLots:          []TaxLot{{ID: "hypothetical-held-low-basis", InstrumentRef: "hypothetical-corporate", BasisKopecks: 295000}, {ID: "hypothetical-held-high-basis", InstrumentRef: "hypothetical-corporate", BasisKopecks: 305000}},
		ReduceSaleLotID:   "hypothetical-held-low-basis",
		Corporate: Instrument{IssuerRef: "hypothetical-issuer", GroupRef: "hypothetical-group", Eligible: true, Schedule: corp,
			Quote: Pin("hypothetical-m5e-corporate-quote", "m5e-v1", corporateQuote, quotedAt, quotedAt, issue)},
		OFZ: Instrument{IssuerRef: "hypothetical-sovereign", GroupRef: "hypothetical-sovereign", Eligible: true, Schedule: ofz,
			Quote: Pin("hypothetical-m5e-ofz-quote", "m5e-v1", ofzQuote, quotedAt, quotedAt, issue)},
		Deposit: &deposit, Limits: SyntheticLimits(), Reconciled: true, PendingOrdersKnown: true, NoPendingOrders: true,
		MarginDisabled: true, ShortDisabled: true, Synthetic: true}, nil
}

func pointer[T any](x T) *T { return &x }
