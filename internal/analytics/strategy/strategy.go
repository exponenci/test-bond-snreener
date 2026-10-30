// Package strategy compares bounded, invented dated portfolio alternatives.
// It has no owner proposal, approval, or order interface.
package strategy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"slices"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/bond"
	"github.com/sigaziev/bond-screener/internal/analytics/dated"
)

const Version = "m5e-dated-strategy-v1"

type Source[T any] struct {
	Ref           string          `json:"ref"`
	Version       string          `json:"version"`
	Raw           json.RawMessage `json:"raw"`
	SHA256        string          `json:"sha256"`
	PublishedAt   time.Time       `json:"published_at"`
	RetrievedAt   time.Time       `json:"retrieved_at"`
	EffectiveFrom time.Time       `json:"effective_from"`
	Synthetic     bool            `json:"synthetic"`
}

func Pin[T any](ref, version string, value T, published, retrieved, effective time.Time) Source[T] {
	raw, _ := json.Marshal(value)
	return Source[T]{Ref: ref, Version: version, Raw: raw, SHA256: hash(raw), PublishedAt: published, RetrievedAt: retrieved, EffectiveFrom: effective, Synthetic: true}
}

func (s Source[T]) value(asOf time.Time) (T, error) {
	var zero T
	if !s.Synthetic || s.Ref == "" || s.Version == "" || len(s.Raw) == 0 || len(s.Raw) > 64<<10 || s.PublishedAt.IsZero() || s.RetrievedAt.IsZero() || s.EffectiveFrom.IsZero() || s.PublishedAt.After(s.RetrievedAt) || s.RetrievedAt.After(asOf) || s.EffectiveFrom.After(asOf) || s.SHA256 != hash(s.Raw) {
		return zero, errors.New("synthetic source bytes or point-in-time lineage invalid")
	}
	d := json.NewDecoder(bytes.NewReader(s.Raw))
	d.DisallowUnknownFields()
	var v T
	if err := d.Decode(&v); err != nil {
		return zero, err
	}
	var extra any
	if err := d.Decode(&extra); !errors.Is(err, io.EOF) {
		return zero, errors.New("trailing source bytes")
	}
	canonical, err := json.Marshal(v)
	if err != nil || !bytes.Equal(canonical, s.Raw) {
		return zero, errors.New("ambiguous or noncanonical source bytes")
	}
	return v, nil
}

type Quote struct {
	ObservedAt          time.Time `json:"observed_at"`
	SettlementAt        time.Time `json:"settlement_at"`
	AccruedKopecks      int64     `json:"accrued_kopecks"`
	BidCleanKopecks     int64     `json:"bid_clean_kopecks"`
	AskCleanKopecks     int64     `json:"ask_clean_kopecks"`
	BidDirtyKopecks     int64     `json:"bid_dirty_kopecks"`
	AskDirtyKopecks     int64     `json:"ask_dirty_kopecks"`
	BuySlippageKopecks  int64     `json:"buy_slippage_kopecks"`
	SellSlippageKopecks int64     `json:"sell_slippage_kopecks"`
	BidDepthLots        int64     `json:"bid_depth_lots"`
	AskDepthLots        int64     `json:"ask_depth_lots"`
	TurnoverLotsPerDay  int64     `json:"turnover_lots_per_day"`
}

type DepositOffer struct {
	BankRef                       string    `json:"bank_ref"`
	RateBPS                       int64     `json:"rate_bps"`
	StartAt                       time.Time `json:"start_at"`
	OfferValidThrough             time.Time `json:"offer_valid_through"`
	Maturity                      time.Time `json:"maturity"`
	EarlyWithdrawalTermsRef       string    `json:"early_withdrawal_terms_ref"`
	EarlyWithdrawalDays           int64     `json:"early_withdrawal_days"`
	EarlyWithdrawalHaircutBPS     int64     `json:"early_withdrawal_haircut_bps"`
	OwnerBankExposureRef          string    `json:"owner_bank_exposure_ref"`
	InsuranceReviewRef            string    `json:"insurance_review_ref"`
	AggregateTaxRef               string    `json:"aggregate_tax_ref"`
	ExistingBankExposureKopecks   int64     `json:"existing_bank_exposure_kopecks"`
	VerifiedInsuranceLimitKopecks int64     `json:"verified_insurance_limit_kopecks"`
	OtherInterest2027Kopecks      int64     `json:"other_interest_2027_kopecks"`
	ExemptInterest2027Kopecks     int64     `json:"exempt_interest_2027_kopecks"`
	InterestAtMaturity            bool      `json:"interest_at_maturity"`
}

type TaxLot struct {
	ID            string `json:"id"`
	InstrumentRef string `json:"instrument_ref"`
	BasisKopecks  int64  `json:"basis_kopecks"`
}

type Instrument struct {
	IssuerRef string        `json:"issuer_ref"`
	GroupRef  string        `json:"group_ref"`
	Eligible  bool          `json:"eligible"`
	Schedule  dated.Input   `json:"schedule"`
	Quote     Source[Quote] `json:"quote"`
}

type Limits struct {
	CommissionBPS      int64 `json:"commission_bps"`
	IncomeTaxBPS       int64 `json:"income_tax_bps"`
	StressLossBPS      int64 `json:"stress_loss_bps"`
	CashReserveBPS     int64 `json:"cash_reserve_bps"`
	CorporateIssueBPS  int64 `json:"corporate_issue_bps"`
	MaxExitDays        int64 `json:"max_exit_days"`
	ParticipationBPS   int64 `json:"participation_bps"`
	MaxQuoteAgeSeconds int64 `json:"max_quote_age_seconds"`
}

func SyntheticLimits() Limits {
	return Limits{CommissionBPS: 4, IncomeTaxBPS: 1500, StressLossBPS: 500, CashReserveBPS: 1000, CorporateIssueBPS: 200, MaxExitDays: 5, ParticipationBPS: 1000, MaxQuoteAgeSeconds: 300}
}

type Input struct {
	AsOf                  time.Time             `json:"as_of"`
	Horizon               time.Time             `json:"horizon"`
	OpeningCashKopecks    int64                 `json:"opening_cash_kopecks"`
	OpeningSettledKopecks int64                 `json:"opening_settled_kopecks"`
	OpeningNAVKopecks     int64                 `json:"opening_nav_kopecks"`
	HeldLots              []TaxLot              `json:"held_lots"`
	ReduceSaleLotID       string                `json:"reduce_sale_lot_id"`
	Corporate             Instrument            `json:"corporate"`
	OFZ                   Instrument            `json:"ofz"`
	Deposit               *Source[DepositOffer] `json:"deposit,omitempty"`
	Limits                Limits                `json:"limits"`
	Reconciled            bool                  `json:"reconciled"`
	PendingOrdersKnown    bool                  `json:"pending_orders_known"`
	NoPendingOrders       bool                  `json:"no_pending_orders"`
	MarginDisabled        bool                  `json:"margin_disabled"`
	ShortDisabled         bool                  `json:"short_disabled"`
	Synthetic             bool                  `json:"synthetic"`
}

type Trade struct {
	InstrumentRef string    `json:"instrument_ref"`
	Side          string    `json:"side"`
	Lots          int64     `json:"lots"`
	GrossKopecks  int64     `json:"gross_kopecks"`
	FeeKopecks    int64     `json:"fee_kopecks"`
	SlipKopecks   int64     `json:"slippage_kopecks"`
	TaxKopecks    int64     `json:"provisional_tax_kopecks"`
	SettlesAt     time.Time `json:"settles_at"`
	QuoteSHA256   string    `json:"quote_sha256"`
}

type Alternative struct {
	Kind                      string   `json:"kind"`
	Priced                    bool     `json:"priced"`
	ReasonCodes               []string `json:"reason_codes"`
	CorporateLots             int64    `json:"corporate_lots"`
	OFZLots                   int64    `json:"ofz_lots"`
	DepositPrincipalKopecks   int64    `json:"deposit_principal_kopecks"`
	PostTradeCashKopecks      int64    `json:"post_trade_cash_kopecks"`
	PostTradeNAVKopecks       int64    `json:"post_trade_nav_kopecks"`
	TerminalNetKopecks        int64    `json:"terminal_net_kopecks"`
	FutureTaxKopecks          int64    `json:"future_provisional_tax_kopecks"`
	FutureExitCostKopecks     int64    `json:"future_exit_cost_kopecks"`
	InterimStressLossKopecks  int64    `json:"interim_stress_loss_kopecks"`
	TerminalStressLossKopecks int64    `json:"terminal_stress_loss_kopecks"`
	StressCapKopecks          int64    `json:"stress_cap_kopecks"`
	PolicyPass                bool     `json:"policy_pass"`
	Trades                    []Trade  `json:"trades"`
}

type Result struct {
	Version               string        `json:"version"`
	State                 string        `json:"state"`
	Synthetic             bool          `json:"synthetic"`
	RecommendationAllowed bool          `json:"recommendation_allowed"`
	OrdersAllowed         bool          `json:"orders_allowed"`
	AsOf                  time.Time     `json:"as_of"`
	Horizon               time.Time     `json:"horizon"`
	OpeningNAVKopecks     int64         `json:"opening_nav_kopecks"`
	InputSHA256           string        `json:"input_sha256"`
	ResultSHA256          string        `json:"result_sha256"`
	ReasonCodes           []string      `json:"reason_codes"`
	BestNumericKind       string        `json:"best_numeric_kind,omitempty"`
	TiedNumericKinds      []string      `json:"tied_numeric_kinds,omitempty"`
	Alternatives          []Alternative `json:"alternatives"`
}

func hash(raw []byte) string { h := sha256.Sum256(raw); return hex.EncodeToString(h[:]) }

func checked(values ...int64) (int64, error) {
	n := big.NewInt(0)
	for _, x := range values {
		n.Add(n, big.NewInt(x))
	}
	if !n.IsInt64() {
		return 0, errors.New("money overflow")
	}
	return n.Int64(), nil
}

func multiply(a, b int64) (int64, error) {
	n := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	if !n.IsInt64() {
		return 0, errors.New("money overflow")
	}
	return n.Int64(), nil
}

func bpsCeil(a, b int64) (int64, error) {
	if a < 0 || b < 0 {
		return 0, errors.New("negative rate input")
	}
	n := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	n.Add(n, big.NewInt(9999)).Quo(n, big.NewInt(10000))
	if !n.IsInt64() {
		return 0, errors.New("money overflow")
	}
	return n.Int64(), nil
}

func bpsFloor(a, b int64) (int64, error) {
	if a < 0 || b < 0 {
		return 0, errors.New("negative rate input")
	}
	n := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	n.Quo(n, big.NewInt(10000))
	if !n.IsInt64() {
		return 0, errors.New("money overflow")
	}
	return n.Int64(), nil
}

func finish(r Result) Result {
	r.ResultSHA256 = ""
	b, _ := json.Marshal(r)
	r.ResultSHA256 = hash(b)
	return r
}

func quote(in Input, x Instrument, p dated.Projection) (Quote, error) {
	q, err := x.Quote.value(in.AsOf)
	if err != nil {
		return Quote{}, err
	}
	dirtyBid, err := checked(q.BidCleanKopecks, q.AccruedKopecks)
	if err != nil {
		return Quote{}, err
	}
	dirtyAsk, err := checked(q.AskCleanKopecks, q.AccruedKopecks)
	if err != nil {
		return Quote{}, err
	}
	if q.ObservedAt.IsZero() || q.ObservedAt.After(x.Quote.PublishedAt) || q.ObservedAt.After(in.AsOf) || in.AsOf.Sub(q.ObservedAt) > time.Duration(in.Limits.MaxQuoteAgeSeconds)*time.Second ||
		!q.SettlementAt.Equal(in.AsOf) || q.AccruedKopecks < 0 || q.BidCleanKopecks <= 0 || q.AskCleanKopecks < q.BidCleanKopecks ||
		q.BidDirtyKopecks <= 0 || q.AskDirtyKopecks < q.BidDirtyKopecks || dirtyBid != q.BidDirtyKopecks || dirtyAsk != q.AskDirtyKopecks ||
		q.BuySlippageKopecks < 0 || q.SellSlippageKopecks < 0 || q.BidDepthLots < 0 || q.AskDepthLots < 0 || q.TurnoverLotsPerDay <= 0 ||
		!p.SettlementDate.Equal(marketDate(q.SettlementAt)) {
		return Quote{}, errors.New("quote, settlement or liquidity unavailable")
	}
	return q, nil
}

func marketDate(at time.Time) time.Time {
	loc, _ := time.LoadLocation("Europe/Moscow")
	mt := at.In(loc)
	return time.Date(mt.Year(), mt.Month(), mt.Day(), 0, 0, 0, 0, time.UTC)
}

func capLots(q Quote, n int64, buy bool, limit Limits) bool {
	depth := q.BidDepthLots
	if buy {
		depth = q.AskDepthLots
	}
	cap, err := bpsFloor(q.TurnoverLotsPerDay, limit.ParticipationBPS)
	return err == nil && n <= depth && n <= cap
}

func interimCapacity(q Quote, n int64, l Limits) bool {
	if n == 0 {
		return true
	}
	perDay, err := bpsFloor(q.TurnoverLotsPerDay, l.ParticipationBPS/2)
	return err == nil && perDay > 0 && q.BidDepthLots >= n && 1+(n-1)/perDay <= l.MaxExitDays
}

func exitCapacity(x Instrument, p dated.Projection, n int64, l Limits) bool {
	if n == 0 || p.ResidualPrincipalKopecks == 0 {
		return true
	}
	if x.Schedule.Exit == nil {
		return false
	}
	var e dated.ExitAssumption
	if err := json.Unmarshal(x.Schedule.Exit.Raw, &e); err != nil {
		return false
	}
	base, err := bpsFloor(e.TurnoverLotsPerDay, l.ParticipationBPS)
	stress, err2 := bpsFloor(e.TurnoverLotsPerDay, l.ParticipationBPS/2)
	return err == nil && err2 == nil && e.DepthLots >= n && base > 0 && stress > 0 && 1+(n-1)/base <= l.MaxExitDays && 1+(n-1)/stress <= l.MaxExitDays
}

func sale(in Input, x Instrument, q Quote, lots []TaxLot) (Trade, int64, error) {
	n := int64(len(lots))
	if n == 0 {
		return Trade{}, 0, nil
	}
	if !capLots(q, n, false, in.Limits) {
		return Trade{}, 0, errors.New("sell depth or turnover unavailable")
	}
	gross, err := multiply(q.BidDirtyKopecks, n)
	if err != nil {
		return Trade{}, 0, err
	}
	fee, err := bpsCeil(gross, in.Limits.CommissionBPS)
	if err != nil {
		return Trade{}, 0, err
	}
	slip, err := multiply(q.SellSlippageKopecks, n)
	if err != nil {
		return Trade{}, 0, err
	}
	tax := int64(0)
	for _, lot := range lots {
		gain, e := checked(q.BidDirtyKopecks, -lot.BasisKopecks)
		if e != nil {
			return Trade{}, 0, e
		}
		if gain > 0 {
			part, e := bpsCeil(gain, in.Limits.IncomeTaxBPS)
			if e != nil {
				return Trade{}, 0, e
			}
			tax, err = checked(tax, part)
			if err != nil {
				return Trade{}, 0, err
			}
		}
	}
	proceeds, err := checked(gross, -fee, -slip, -tax)
	if err != nil || proceeds < 0 {
		return Trade{}, 0, errors.New("nonpositive sale proceeds")
	}
	return Trade{InstrumentRef: x.Schedule.Terms.SourceRef, Side: "SELL", Lots: n, GrossKopecks: gross, FeeKopecks: fee, SlipKopecks: slip, TaxKopecks: tax, SettlesAt: q.SettlementAt, QuoteSHA256: x.Quote.SHA256}, proceeds, nil
}

func purchase(in Input, x Instrument, q Quote, n int64) (Trade, int64, error) {
	if n <= 0 || !capLots(q, n, true, in.Limits) {
		return Trade{}, 0, errors.New("buy depth or turnover unavailable")
	}
	gross, err := multiply(q.AskDirtyKopecks, n)
	if err != nil {
		return Trade{}, 0, err
	}
	fee, err := bpsCeil(gross, in.Limits.CommissionBPS)
	if err != nil {
		return Trade{}, 0, err
	}
	slip, err := multiply(q.BuySlippageKopecks, n)
	if err != nil {
		return Trade{}, 0, err
	}
	due, err := checked(gross, fee, slip)
	if err != nil || due > in.OpeningSettledKopecks {
		return Trade{}, 0, errors.New("opening settled cash insufficient; sale proceeds cannot fund same-snapshot buy")
	}
	return Trade{InstrumentRef: x.Schedule.Terms.SourceRef, Side: "BUY", Lots: n, GrossKopecks: gross, FeeKopecks: fee, SlipKopecks: slip, SettlesAt: q.SettlementAt, QuoteSHA256: x.Quote.SHA256}, due, nil
}

func future(in Input, p dated.Projection, lots []TaxLot) (int64, int64, int64, error) {
	n := int64(len(lots))
	if n == 0 {
		return 0, 0, 0, nil
	}
	perLot, err := checked(p.ReceiptsKopecks, p.ExitGrossKopecks)
	if err != nil {
		return 0, 0, 0, err
	}
	receipts, err := multiply(perLot, n)
	if err != nil {
		return 0, 0, 0, err
	}
	couponByDate := map[string]int64{}
	for _, flow := range p.Receivable {
		if flow.Component == "COUPON" {
			key := flow.PaymentDate.UTC().Format(time.RFC3339Nano)
			couponByDate[key], err = checked(couponByDate[key], flow.AmountKopecks)
			if err != nil {
				return 0, 0, 0, err
			}
		}
	}
	tax := int64(0)
	for _, coupon := range couponByDate {
		gross, e := multiply(coupon, n)
		if e != nil {
			return 0, 0, 0, e
		}
		part, e := bpsCeil(gross, in.Limits.IncomeTaxBPS)
		if e != nil {
			return 0, 0, 0, e
		}
		tax, err = checked(tax, part)
		if err != nil {
			return 0, 0, 0, err
		}
	}
	for _, lot := range lots {
		gain, e := checked(p.PrincipalCashKopecks, p.ExitGrossKopecks, -lot.BasisKopecks)
		if e != nil {
			return 0, 0, 0, e
		}
		if gain > 0 {
			part, e := bpsCeil(gain, in.Limits.IncomeTaxBPS)
			if e != nil {
				return 0, 0, 0, e
			}
			tax, err = checked(tax, part)
			if err != nil {
				return 0, 0, 0, err
			}
		}
	}
	exitCost := int64(0)
	if p.ExitGrossKopecks > 0 {
		gross, e := multiply(p.ExitGrossKopecks, n)
		if e != nil {
			return 0, 0, 0, e
		}
		fee, e := bpsCeil(gross, in.Limits.CommissionBPS)
		if e != nil {
			return 0, 0, 0, e
		}
		slip, e := multiply(p.ExitSlippageKopecks, n)
		if e != nil {
			return 0, 0, 0, e
		}
		exitCost, err = checked(fee, slip)
		if err != nil {
			return 0, 0, 0, err
		}
	}
	return receipts, tax, exitCost, nil
}

func shortfall(nav, wealth int64) (int64, error) {
	if wealth >= nav {
		return 0, nil
	}
	n := new(big.Int).Sub(big.NewInt(nav), big.NewInt(wealth))
	if !n.IsInt64() {
		return 0, errors.New("money overflow")
	}
	return n.Int64(), nil
}

func resultInputHash(in Input) (string, error) {
	b, err := json.Marshal(struct {
		Version string `json:"version"`
		Input   Input  `json:"input"`
	}{Version, in})
	if err != nil || len(b) == 0 || len(b) > 2<<20 {
		return "", errors.New("strategy input is not bounded canonical JSON")
	}
	return hash(b), nil
}

func canonicalPinned[T any](p dated.Pinned[T]) error {
	var value T
	if len(p.Raw) == 0 || len(p.Raw) > 64<<10 || json.Unmarshal(p.Raw, &value) != nil {
		return errors.New("invalid dated source bytes")
	}
	canonical, err := json.Marshal(value)
	if err != nil || !bytes.Equal(canonical, p.Raw) {
		return errors.New("ambiguous or noncanonical dated source bytes")
	}
	return nil
}

func canonicalSchedule(s dated.Input) error {
	for _, err := range []error{canonicalPinned[bond.Terms](s.Terms), canonicalPinned[dated.Settlement](s.Settlement), canonicalPinned[dated.Basis](s.Basis), canonicalPinned[dated.CurrentLiquidity](s.Liquidity)} {
		if err != nil {
			return err
		}
	}
	if s.Call != nil {
		if err := canonicalPinned[dated.CallNotice](*s.Call); err != nil {
			return err
		}
	}
	if s.Default != nil {
		if err := canonicalPinned[dated.DefaultEvent](*s.Default); err != nil {
			return err
		}
	}
	if s.Recovery != nil {
		if err := canonicalPinned[dated.Recovery](*s.Recovery); err != nil {
			return err
		}
	}
	if s.Exit != nil {
		if err := canonicalPinned[dated.ExitAssumption](*s.Exit); err != nil {
			return err
		}
	}
	return nil
}

func abstain(in Input, inputHash, reason string) Result {
	r := Result{Version: Version, State: "ABSTAIN", Synthetic: true, AsOf: in.AsOf.UTC(), Horizon: in.Horizon.UTC(), OpeningNAVKopecks: in.OpeningNAVKopecks, InputSHA256: inputHash, ReasonCodes: []string{reason}, Alternatives: []Alternative{}}
	return finish(r)
}

// Evaluate uses one immutable synthetic opening NAV for every action and benchmark.
func Evaluate(in Input) (Result, error) {
	if !in.Synthetic || !in.Reconciled || !in.PendingOrdersKnown || !in.NoPendingOrders || !in.MarginDisabled || !in.ShortDisabled || in.Limits != SyntheticLimits() ||
		in.AsOf.IsZero() || in.Horizon.Format("2006-01-02") != "2027-12-31" || !in.Horizon.After(in.AsOf) || in.OpeningNAVKopecks <= 0 ||
		in.OpeningCashKopecks < 0 || in.OpeningSettledKopecks != in.OpeningCashKopecks || len(in.HeldLots) != 2 ||
		!in.Corporate.Eligible || !in.OFZ.Eligible || in.Corporate.IssuerRef == "" || in.Corporate.GroupRef == "" || in.OFZ.IssuerRef == "" {
		return Result{}, errors.New("M5e requires complete reconciled synthetic opening state, no pending orders, and fixed limits")
	}
	if !in.Corporate.Schedule.AsOf.Equal(in.AsOf) || !in.OFZ.Schedule.AsOf.Equal(in.AsOf) || !in.Corporate.Schedule.Horizon.Equal(in.Horizon) || !in.OFZ.Schedule.Horizon.Equal(in.Horizon) {
		return Result{}, errors.New("dated schedules disagree with common as-of/horizon")
	}
	inputHash, err := resultInputHash(in)
	if err != nil {
		return Result{}, err
	}
	if err := canonicalSchedule(in.Corporate.Schedule); err != nil {
		return Result{}, err
	}
	if err := canonicalSchedule(in.OFZ.Schedule); err != nil {
		return Result{}, err
	}
	cp, err := dated.Project(in.Corporate.Schedule)
	if err != nil {
		return Result{}, fmt.Errorf("corporate schedule: %w", err)
	}
	op, err := dated.Project(in.OFZ.Schedule)
	ofzProjectionOK := err == nil && op.State == "PRICED_HYPOTHETICAL"
	if cp.State != "PRICED_HYPOTHETICAL" {
		return abstain(in, inputHash, "DATED_RECEIPTS_OR_EXIT_UNPRICED"), nil
	}
	if cp.InstrumentRef == "" || cp.PiecesPerLot != 1 || ofzProjectionOK && (cp.InstrumentRef == op.InstrumentRef || op.InstrumentRef == "" || op.PiecesPerLot != 1) {
		return Result{}, errors.New("invalid bounded instrument identities or lots")
	}
	cq, err := quote(in, in.Corporate, cp)
	if err != nil {
		return Result{}, fmt.Errorf("corporate quote: %w", err)
	}
	var oq Quote
	ofzQuoteOK := false
	if ofzProjectionOK {
		oq, err = quote(in, in.OFZ, op)
		ofzQuoteOK = err == nil
	}
	lotIDs := map[string]bool{}
	for _, lot := range in.HeldLots {
		if lot.ID == "" || lotIDs[lot.ID] || lot.InstrumentRef != cp.InstrumentRef || lot.BasisKopecks <= 0 {
			return Result{}, errors.New("missing, duplicate, or mismatched historical tax lot")
		}
		lotIDs[lot.ID] = true
	}
	if !lotIDs[in.ReduceSaleLotID] {
		return Result{}, errors.New("partial reduction requires an explicit held sale-lot ID")
	}
	marked, err := multiply(cq.BidDirtyKopecks, 2)
	if err != nil {
		return Result{}, err
	}
	if !capLots(cq, 2, false, in.Limits) || !interimCapacity(cq, 2, in.Limits) {
		return abstain(in, inputHash, "OPENING_HOLDINGS_LIQUIDATION_UNPRICED"), nil
	}
	nav, err := checked(in.OpeningCashKopecks, marked)
	if err != nil || nav != in.OpeningNAVKopecks {
		return Result{}, errors.New("opening NAV fails two-lot bid-mark reconciliation")
	}
	cap, err := bpsFloor(in.OpeningNAVKopecks, in.Limits.StressLossBPS)
	if err != nil {
		return Result{}, err
	}
	r := Result{Version: Version, State: "ABSTAIN", Synthetic: true, AsOf: in.AsOf.UTC(), Horizon: in.Horizon.UTC(), OpeningNAVKopecks: in.OpeningNAVKopecks, InputSHA256: inputHash, Alternatives: []Alternative{}, ReasonCodes: []string{"SYNTHETIC_ONLY_NO_OWNER_EVIDENCE", "NO_ACTIONABLE_RECOMMENDATION"}}
	for _, kind := range []string{"HOLD", "BUY", "REDUCE", "SELL_TO_CASH", "CASH", "OFZ", "DEPOSIT"} {
		a := Alternative{Kind: kind, ReasonCodes: []string{}, StressCapKopecks: cap, Trades: []Trade{}}
		corpLots := slices.Clone(in.HeldLots)
		ofzLots := []TaxLot{}
		cash := in.OpeningCashKopecks
		depositPrincipal := int64(0)
		var sold []TaxLot
		switch kind {
		case "BUY":
			dueTrade, due, e := purchase(in, in.Corporate, cq, 1)
			if e != nil {
				a.ReasonCodes = append(a.ReasonCodes, "BUY_UNPRICED_OR_UNFUNDED")
			} else {
				cash, err = checked(cash, -due)
				if err != nil {
					return Result{}, err
				}
				dueTrade.InstrumentRef = cp.InstrumentRef
				a.Trades = append(a.Trades, dueTrade)
				basis, e := checked(cq.AskDirtyKopecks, cq.BuySlippageKopecks)
				if e != nil {
					return Result{}, e
				}
				corpLots = append(corpLots, TaxLot{ID: "synthetic-new-buy", InstrumentRef: cp.InstrumentRef, BasisKopecks: basis})
			}
		case "REDUCE", "SELL_TO_CASH", "CASH", "OFZ", "DEPOSIT":
			if kind == "REDUCE" {
				for _, lot := range in.HeldLots {
					if lot.ID == in.ReduceSaleLotID {
						sold = []TaxLot{lot}
					} else {
						corpLots = []TaxLot{lot}
					}
				}
			} else {
				sold = slices.Clone(in.HeldLots)
			}
			trade, proceeds, e := sale(in, in.Corporate, cq, sold)
			if e != nil {
				a.ReasonCodes = append(a.ReasonCodes, "SALE_UNPRICED")
			} else {
				cash, err = checked(cash, proceeds)
				if err != nil {
					return Result{}, err
				}
				trade.InstrumentRef = cp.InstrumentRef
				a.Trades = append(a.Trades, trade)
				if kind != "REDUCE" {
					corpLots = []TaxLot{}
				}
			}
		}
		if kind == "OFZ" && len(a.ReasonCodes) == 0 {
			if !ofzProjectionOK || !ofzQuoteOK {
				a.ReasonCodes = append(a.ReasonCodes, "MATCHED_OFZ_UNPRICED")
			}
		}
		if kind == "OFZ" && len(a.ReasonCodes) == 0 {
			ofzCapital, e := multiply(oq.BidDirtyKopecks, 2)
			if e != nil {
				return Result{}, e
			}
			if op.ResidualPrincipalKopecks != 0 || op.ExitGrossKopecks != 0 || cp.DurationBPSYears-op.DurationBPSYears > 2500 || op.DurationBPSYears-cp.DurationBPSYears > 2500 || ofzCapital != marked {
				a.ReasonCodes = append(a.ReasonCodes, "MATCHED_OFZ_UNAVAILABLE")
			} else {
				trade, due, e := purchase(in, in.OFZ, oq, 2)
				if e != nil {
					a.ReasonCodes = append(a.ReasonCodes, "MATCHED_OFZ_UNFUNDED")
				} else {
					cash, err = checked(cash, -due)
					if err != nil {
						return Result{}, err
					}
					trade.InstrumentRef = op.InstrumentRef
					a.Trades = append(a.Trades, trade)
					basis, e := checked(oq.AskDirtyKopecks, oq.BuySlippageKopecks)
					if e != nil {
						return Result{}, e
					}
					ofzLots = []TaxLot{{ID: "synthetic-ofz-1", InstrumentRef: op.InstrumentRef, BasisKopecks: basis}, {ID: "synthetic-ofz-2", InstrumentRef: op.InstrumentRef, BasisKopecks: basis}}
				}
			}
		}
		if kind == "DEPOSIT" {
			if in.Deposit == nil {
				a.ReasonCodes = append(a.ReasonCodes, "DEPOSIT_UNPRICED")
			} else {
				d, e := in.Deposit.value(in.AsOf)
				if e != nil || d.BankRef == "" || d.RateBPS < 0 || d.RateBPS > 10000 || !d.StartAt.Equal(in.AsOf) || d.OfferValidThrough.Before(in.AsOf) || !d.Maturity.Equal(in.Horizon) || d.EarlyWithdrawalTermsRef == "" || d.EarlyWithdrawalDays < 0 || d.EarlyWithdrawalDays > in.Limits.MaxExitDays || d.EarlyWithdrawalHaircutBPS < 0 || d.EarlyWithdrawalHaircutBPS > 10000 || d.OwnerBankExposureRef == "" || d.InsuranceReviewRef == "" || d.AggregateTaxRef == "" || d.ExistingBankExposureKopecks < 0 || d.VerifiedInsuranceLimitKopecks <= 0 || d.OtherInterest2027Kopecks < 0 || d.ExemptInterest2027Kopecks < 0 || !d.InterestAtMaturity {
					a.ReasonCodes = append(a.ReasonCodes, "DEPOSIT_UNPRICED")
				} else {
					reserve, e := bpsCeil(in.OpeningNAVKopecks, in.Limits.CashReserveBPS)
					if e != nil {
						return Result{}, e
					}
					depositPrincipal, e = checked(cash, -reserve)
					if e != nil || depositPrincipal <= 0 {
						a.ReasonCodes = append(a.ReasonCodes, "DEPOSIT_UNFUNDED")
					} else {
						cash = reserve
					}
				}
			}
		}
		if len(a.ReasonCodes) != 0 {
			r.Alternatives = append(r.Alternatives, a)
			continue
		}
		a.CorporateLots, a.OFZLots = int64(len(corpLots)), int64(len(ofzLots))
		a.DepositPrincipalKopecks = depositPrincipal
		a.PostTradeCashKopecks = cash
		corpMark, e := multiply(cq.BidDirtyKopecks, a.CorporateLots)
		if e != nil {
			return Result{}, e
		}
		ofzMark, e := multiply(oq.BidDirtyKopecks, a.OFZLots)
		if e != nil {
			return Result{}, e
		}
		a.PostTradeNAVKopecks, e = checked(cash, corpMark, ofzMark, depositPrincipal)
		if e != nil || cash < 0 {
			return Result{}, errors.New("post-trade cash/NAV overflow or borrowing")
		}
		corpReceipts, corpTax, corpExit, e := future(in, cp, corpLots)
		if e != nil {
			return Result{}, e
		}
		ofzReceipts, ofzTax, ofzExit, e := future(in, op, ofzLots)
		if e != nil {
			return Result{}, e
		}
		a.FutureTaxKopecks, e = checked(corpTax, ofzTax)
		if e != nil {
			return Result{}, e
		}
		a.FutureExitCostKopecks, e = checked(corpExit, ofzExit)
		if e != nil {
			return Result{}, e
		}
		a.TerminalNetKopecks, e = checked(cash, corpReceipts, ofzReceipts, -a.FutureTaxKopecks, -a.FutureExitCostKopecks)
		if e != nil {
			return Result{}, e
		}
		interimWealth := cash
		terminalStress := cash
		if len(ofzLots) > 0 {
			allDV01, e := multiply(op.DV01KopecksPerBP, int64(len(ofzLots)))
			if e != nil {
				return Result{}, e
			}
			rateLoss, e := multiply(allDV01, 200)
			if e != nil {
				return Result{}, e
			}
			liq, e := bpsCeil(ofzMark, 200)
			if e != nil {
				return Result{}, e
			}
			stressedMark, e := checked(ofzMark, -rateLoss, -liq)
			if e != nil {
				return Result{}, e
			}
			interimWealth, e = checked(interimWealth, max(int64(0), stressedMark))
			if e != nil {
				return Result{}, e
			}
			terminalStress, e = checked(terminalStress, ofzReceipts, -ofzTax, -ofzExit)
			if e != nil {
				return Result{}, e
			}
		}
		// The fixture's largest corporate group defaults with zero recovery.
		if kind == "DEPOSIT" {
			d, _ := in.Deposit.value(in.AsOf)
			days := int64(d.Maturity.Sub(d.StartAt) / (24 * time.Hour))
			if days <= 0 {
				a.ReasonCodes = append(a.ReasonCodes, "DEPOSIT_UNPRICED")
			} else {
				n := new(big.Int).Mul(big.NewInt(depositPrincipal), big.NewInt(d.RateBPS))
				n.Mul(n, big.NewInt(days)).Quo(n, big.NewInt(3650000))
				if !n.IsInt64() {
					return Result{}, errors.New("deposit interest overflow")
				}
				interest := n.Int64()
				gross, e := checked(depositPrincipal, interest, d.ExistingBankExposureKopecks)
				if e != nil {
					return Result{}, e
				}
				if gross > d.VerifiedInsuranceLimitKopecks {
					a.ReasonCodes = append(a.ReasonCodes, "BANK_EXPOSURE_EXCEEDS_VERIFIED_INSURANCE_LIMIT")
				} else {
					with, e := checked(d.OtherInterest2027Kopecks, interest, -d.ExemptInterest2027Kopecks)
					if e != nil {
						return Result{}, e
					}
					without, e := checked(d.OtherInterest2027Kopecks, -d.ExemptInterest2027Kopecks)
					if e != nil {
						return Result{}, e
					}
					increment := max(int64(0), with) - max(int64(0), without)
					depTax, e := bpsCeil(increment, in.Limits.IncomeTaxBPS)
					if e != nil {
						return Result{}, e
					}
					a.FutureTaxKopecks = depTax
					a.FutureExitCostKopecks = 0
					a.TerminalNetKopecks, e = checked(cash, depositPrincipal, interest, -depTax)
					if e != nil {
						return Result{}, e
					}
					earlyLoss, e := bpsCeil(depositPrincipal, d.EarlyWithdrawalHaircutBPS)
					if e != nil {
						return Result{}, e
					}
					interimWealth, e = checked(cash, depositPrincipal, -earlyLoss)
					if e != nil {
						return Result{}, e
					}
					terminalStress = a.TerminalNetKopecks
				}
			}
		}
		if len(a.ReasonCodes) != 0 {
			r.Alternatives = append(r.Alternatives, a)
			continue
		}
		a.InterimStressLossKopecks, e = shortfall(in.OpeningNAVKopecks, interimWealth)
		if e != nil {
			return Result{}, e
		}
		a.TerminalStressLossKopecks, e = shortfall(in.OpeningNAVKopecks, terminalStress)
		if e != nil {
			return Result{}, e
		}
		a.Priced = true
		issueCap, e := bpsFloor(in.OpeningNAVKopecks, in.Limits.CorporateIssueBPS)
		if e != nil {
			return Result{}, e
		}
		if a.CorporateLots > 0 && corpMark > issueCap {
			a.ReasonCodes = append(a.ReasonCodes, "CORPORATE_ISSUE_LIMIT")
		}
		reserve, e := bpsCeil(in.OpeningNAVKopecks, in.Limits.CashReserveBPS)
		if e != nil {
			return Result{}, e
		}
		if cash < reserve {
			a.ReasonCodes = append(a.ReasonCodes, "CASH_RESERVE_BREACH")
		}
		if a.InterimStressLossKopecks > cap {
			a.ReasonCodes = append(a.ReasonCodes, "INTERIM_STRESS_BREACH")
		}
		if a.TerminalStressLossKopecks > cap {
			a.ReasonCodes = append(a.ReasonCodes, "TERMINAL_STRESS_BREACH")
		}
		if a.CorporateLots > 0 && (!exitCapacity(in.Corporate, cp, a.CorporateLots, in.Limits) || !interimCapacity(cq, a.CorporateLots, in.Limits)) ||
			a.OFZLots > 0 && (!exitCapacity(in.OFZ, op, a.OFZLots, in.Limits) || !interimCapacity(oq, a.OFZLots, in.Limits)) {
			a.ReasonCodes = append(a.ReasonCodes, "STRESSED_EXIT_CAPACITY_UNPRICED")
		}
		a.PolicyPass = len(a.ReasonCodes) == 0
		r.Alternatives = append(r.Alternatives, a)
	}
	complete := true
	best := int64(-1)
	for _, a := range r.Alternatives {
		if !a.Priced {
			complete = false
			r.ReasonCodes = append(r.ReasonCodes, "COMPARATOR_UNPRICED_"+a.Kind)
			continue
		}
		if a.PolicyPass && a.TerminalNetKopecks > best {
			best = a.TerminalNetKopecks
		}
	}
	if complete && best >= 0 {
		for _, a := range r.Alternatives {
			if a.PolicyPass && a.TerminalNetKopecks == best {
				r.TiedNumericKinds = append(r.TiedNumericKinds, a.Kind)
			}
		}
		if len(r.TiedNumericKinds) > 0 {
			r.BestNumericKind = r.TiedNumericKinds[0]
		}
	}
	for _, a := range r.Alternatives {
		if a.Kind == "SELL_TO_CASH" {
			for _, b := range r.Alternatives {
				if b.Kind == "CASH" && a.Priced && b.Priced && a.TerminalNetKopecks == b.TerminalNetKopecks {
					r.ReasonCodes = append(r.ReasonCodes, "SELL_CASH_BENCHMARK_TIE")
				}
			}
		}
	}
	slices.Sort(r.ReasonCodes)
	r.ReasonCodes = slices.Compact(r.ReasonCodes)
	return finish(r), nil
}
