// Package dated projects source-pinned hypothetical bond receipts to a market-date horizon.
package dated

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"sort"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/bond"
)

const Version = "m5d-dated-projection-v2"

type Pinned[T any] struct {
	SourceRef     string          `json:"source_ref"`
	Version       string          `json:"version"`
	Raw           json.RawMessage `json:"raw"`
	SHA256        string          `json:"sha256"`
	PublishedAt   time.Time       `json:"published_at"`
	RetrievedAt   time.Time       `json:"retrieved_at"`
	EffectiveFrom time.Time       `json:"effective_from"`
	Synthetic     bool            `json:"synthetic"`
}

func Pin[T any](source, version string, value T, published, retrieved, effective time.Time) Pinned[T] {
	raw, _ := json.Marshal(value)
	h := sha256.Sum256(raw)
	return Pinned[T]{SourceRef: source, Version: version, Raw: raw, SHA256: hex.EncodeToString(h[:]), PublishedAt: published, RetrievedAt: retrieved, EffectiveFrom: effective, Synthetic: true}
}

func (p Pinned[T]) value(asOf time.Time, event bool) (T, error) {
	var zero T
	if !p.Synthetic || p.SourceRef == "" || p.Version == "" || len(p.Raw) == 0 || p.PublishedAt.IsZero() || p.RetrievedAt.IsZero() || p.EffectiveFrom.IsZero() || p.PublishedAt.After(asOf) || p.RetrievedAt.After(asOf) || p.PublishedAt.After(p.RetrievedAt) || !event && p.EffectiveFrom.After(asOf) {
		return zero, errors.New("source publication, retrieval, effective time or synthetic provenance unavailable at decision")
	}
	h := sha256.Sum256(p.Raw)
	if p.SHA256 != hex.EncodeToString(h[:]) {
		return zero, errors.New("source payload checksum mismatch")
	}
	dec := json.NewDecoder(bytes.NewReader(p.Raw))
	dec.DisallowUnknownFields()
	var v T
	if err := dec.Decode(&v); err != nil {
		return zero, fmt.Errorf("source payload: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return zero, errors.New("trailing source payload")
	}
	return v, nil
}

type Settlement struct {
	LagBusinessDays int   `json:"lag_business_days"`
	PiecesPerLot    int64 `json:"pieces_per_lot"`
}

type Basis struct {
	DirtyAcquisitionKopecks int64 `json:"dirty_acquisition_kopecks"`
}

type CurrentLiquidity struct {
	ObservedAt          time.Time `json:"observed_at"`
	BaseLiquidationDays int64     `json:"base_liquidation_days"`
	ParticipationBPS    int64     `json:"participation_bps"`
}

type CallNotice struct {
	OfferID       string    `json:"offer_id"`
	EffectiveDate time.Time `json:"effective_date"`
	CouponRule    string    `json:"coupon_rule"` // ADDITIONAL_REPLACES_CONTRACTUAL when a coupon shares the call date.
}

type DefaultEvent struct {
	EffectiveDate time.Time `json:"effective_date"`
}

type Recovery struct {
	PaymentDate   time.Time `json:"payment_date"`
	AmountKopecks int64     `json:"amount_kopecks"`
}

type ExitAssumption struct {
	HorizonDate               time.Time `json:"horizon_date"`
	DirtyBidKopecks           int64     `json:"dirty_bid_kopecks"`
	StressedDirtyBidKopecks   int64     `json:"stressed_dirty_bid_kopecks"`
	SlippageKopecks           int64     `json:"slippage_kopecks"`
	DepthLots                 int64     `json:"depth_lots"`
	TurnoverLotsPerDay        int64     `json:"turnover_lots_per_day"`
	BaseLiquidationDays       int64     `json:"base_liquidation_days"`
	StressedLiquidationDays   int64     `json:"stressed_liquidation_days"`
	HypotheticalFutureBidOnly bool      `json:"hypothetical_future_bid_only"`
}

type Input struct {
	AsOf       time.Time                `json:"as_of"`
	Horizon    time.Time                `json:"horizon"` // Europe/Moscow market date, encoded at midnight UTC.
	Terms      Pinned[bond.Terms]       `json:"terms"`
	Settlement Pinned[Settlement]       `json:"settlement"`
	Basis      Pinned[Basis]            `json:"basis"`
	Liquidity  Pinned[CurrentLiquidity] `json:"liquidity"`
	Call       *Pinned[CallNotice]      `json:"call,omitempty"`
	Default    *Pinned[DefaultEvent]    `json:"default,omitempty"`
	Recovery   *Pinned[Recovery]        `json:"recovery,omitempty"`
	Exit       *Pinned[ExitAssumption]  `json:"exit,omitempty"`
}

type ReceivableFlow struct {
	ID            string     `json:"id"`
	Component     string     `json:"component"`
	AccrualStart  *time.Time `json:"accrual_start,omitempty"`
	AccrualEnd    *time.Time `json:"accrual_end,omitempty"`
	ContractDate  time.Time  `json:"contract_date"`
	PaymentDate   time.Time  `json:"payment_date"`
	AmountKopecks int64      `json:"amount_kopecks"`
}

func receivableFlow(f bond.CashFlow) ReceivableFlow {
	r := ReceivableFlow{ID: f.ID, Component: f.Component, ContractDate: f.ContractDate, PaymentDate: f.PaymentDate, AmountKopecks: f.AmountKopecks}
	if !f.AccrualStart.IsZero() {
		start := f.AccrualStart
		r.AccrualStart = &start
	}
	if !f.AccrualEnd.IsZero() {
		end := f.AccrualEnd
		r.AccrualEnd = &end
	}
	return r
}

type Projection struct {
	Version                  string           `json:"version"`
	State                    string           `json:"state"`
	Reason                   string           `json:"reason,omitempty"`
	Synthetic                bool             `json:"synthetic"`
	DecisionReady            bool             `json:"decision_ready"`
	AsOf                     time.Time        `json:"as_of"`
	TradeDate                time.Time        `json:"trade_date"`
	SettlementDate           time.Time        `json:"settlement_date"`
	Horizon                  time.Time        `json:"horizon"`
	InstrumentRef            string           `json:"instrument_ref"`
	MaturityDate             time.Time        `json:"maturity_date"`
	PiecesPerLot             int64            `json:"pieces_per_lot"`
	BasisKopecks             int64            `json:"basis_kopecks"`
	TermsSourceRef           string           `json:"terms_source_ref"`
	TermsSHA256              string           `json:"terms_sha256"`
	CalendarVersion          string           `json:"calendar_version"`
	Receivable               []ReceivableFlow `json:"receivable"`
	ExcludedCouponIDs        []string         `json:"excluded_coupon_ids"`
	PriorPrincipalKopecks    int64            `json:"prior_principal_kopecks"`
	PrincipalRiskKopecks     int64            `json:"principal_risk_kopecks"`
	PrincipalPaidKopecks     int64            `json:"principal_paid_kopecks"`
	ResidualPrincipalKopecks int64            `json:"residual_principal_kopecks"`
	PrincipalCashKopecks     int64            `json:"principal_cash_kopecks"`
	CouponKopecks            int64            `json:"coupon_kopecks"`
	ReceiptsKopecks          int64            `json:"receipts_kopecks"`
	ExitGrossKopecks         int64            `json:"exit_gross_kopecks"`
	ExitStressKopecks        int64            `json:"exit_stress_kopecks"`
	ExitSourceRef            string           `json:"exit_source_ref,omitempty"`
	ExitBaseDays             int64            `json:"exit_base_days,omitempty"`
	ExitStressedDays         int64            `json:"exit_stressed_days,omitempty"`
	LiquiditySourceRef       string           `json:"liquidity_source_ref"`
	LiquidityAsOf            time.Time        `json:"liquidity_as_of"`
	BaseLiquidationDays      int64            `json:"base_liquidation_days"`
	BaseParticipationBPS     int64            `json:"base_participation_bps"`
	RiskMethod               string           `json:"risk_method"`
	DurationBPSYears         int64            `json:"duration_bps_years"`
	DV01KopecksPerBP         int64            `json:"dv01_kopecks_per_bp"`
	ExitDurationBPSYears     int64            `json:"exit_duration_bps_years"`
	ExitDV01KopecksPerBP     int64            `json:"exit_dv01_kopecks_per_bp"`
	ExitFeeKopecks           int64            `json:"exit_fee_kopecks"`
	ExitSlippageKopecks      int64            `json:"exit_slippage_kopecks"`
	ProvisionalTaxKopecks    int64            `json:"provisional_tax_kopecks"`
	HorizonNetKopecks        int64            `json:"horizon_net_kopecks"`
	InputSHA256              string           `json:"input_sha256"`
	ResultSHA256             string           `json:"result_sha256"`
}

// Verified is constructed only after source and schedule validation. Its fields stay private.
type Verified struct {
	projection Projection
	seal       string
}

func Verify(in Input) (Verified, error) {
	p, err := Project(in)
	if err != nil {
		return Verified{}, err
	}
	if p.State != "PRICED_HYPOTHETICAL" {
		return Verified{}, fmt.Errorf("dated projection %s: %s", p.State, p.Reason)
	}
	return Verified{projection: p, seal: p.ResultSHA256}, nil
}

func (v Verified) Projection() (Projection, error) {
	if v.seal == "" || v.seal != v.projection.ResultSHA256 || finish(v.projection).ResultSHA256 != v.seal {
		return Projection{}, errors.New("unverified dated projection")
	}
	p := v.projection
	p.Receivable = append([]ReceivableFlow{}, p.Receivable...)
	for i := range p.Receivable {
		if p.Receivable[i].AccrualStart != nil {
			start := *p.Receivable[i].AccrualStart
			p.Receivable[i].AccrualStart = &start
		}
		if p.Receivable[i].AccrualEnd != nil {
			end := *p.Receivable[i].AccrualEnd
			p.Receivable[i].AccrualEnd = &end
		}
	}
	p.ExcludedCouponIDs = append([]string{}, p.ExcludedCouponIDs...)
	return p, nil
}

func marketDate(at time.Time) (time.Time, error) {
	loc, err := time.LoadLocation("Europe/Moscow")
	if err != nil {
		return time.Time{}, err
	}
	x := at.In(loc)
	return time.Date(x.Year(), x.Month(), x.Day(), 0, 0, 0, 0, time.UTC), nil
}

func date(t time.Time) bool {
	return !t.IsZero() && t.Equal(time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC))
}

func add(a, b int64) (int64, error) {
	x := new(big.Int).Add(big.NewInt(a), big.NewInt(b))
	if !x.IsInt64() {
		return 0, errors.New("money overflow")
	}
	return x.Int64(), nil
}

func ceilBPS(a, b int64) (int64, error) {
	if a < 0 || b < 0 {
		return 0, errors.New("negative money or rate")
	}
	x := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	x.Add(x, big.NewInt(9999)).Quo(x, big.NewInt(10000))
	if !x.IsInt64() {
		return 0, errors.New("money overflow")
	}
	return x.Int64(), nil
}

// At nonnegative yield, discounting favors earlier payments; the zero-yield
// cash-weighted time therefore bounds modified duration from above.
func rateRisk(flows []bond.CashFlow, settlement time.Time, dirty int64) (int64, int64, error) {
	if dirty <= 0 {
		return 0, 0, errors.New("non-positive dirty risk price")
	}
	total := big.NewInt(0)
	weightedDays := big.NewInt(0)
	for _, f := range flows {
		if !f.PaymentDate.After(settlement) {
			continue
		}
		if f.PaymentDate.After(settlement.AddDate(30, 0, 0)) {
			return 0, 0, errors.New("dated risk horizon exceeds supported 30 years")
		}
		if f.AmountKopecks < 0 {
			return 0, 0, errors.New("negative dated risk cash flow")
		}
		days := int64(f.PaymentDate.Sub(settlement) / (24 * time.Hour))
		total.Add(total, big.NewInt(f.AmountKopecks))
		weightedDays.Add(weightedDays, new(big.Int).Mul(big.NewInt(f.AmountKopecks), big.NewInt(days)))
	}
	if total.Sign() <= 0 || !total.IsInt64() || total.Cmp(big.NewInt(dirty)) < 0 {
		return 0, 0, errors.New("nonnegative-yield integer risk bound unavailable")
	}
	denom := new(big.Int).Mul(total, big.NewInt(365))
	duration := weightedDays.Mul(weightedDays, big.NewInt(10000))
	duration.Add(duration, new(big.Int).Sub(denom, big.NewInt(1))).Quo(duration, denom)
	if !duration.IsInt64() {
		return 0, 0, errors.New("dated duration overflow")
	}
	dv01 := new(big.Int).Mul(big.NewInt(dirty), duration)
	dv01.Add(dv01, big.NewInt(99999999)).Quo(dv01, big.NewInt(100000000))
	if !dv01.IsInt64() {
		return 0, 0, errors.New("dated DV01 overflow")
	}
	return duration.Int64(), dv01.Int64(), nil
}

func finish(p Projection) Projection {
	p.ResultSHA256 = ""
	raw, _ := json.Marshal(p)
	h := sha256.Sum256(raw)
	p.ResultSHA256 = hex.EncodeToString(h[:])
	return p
}

// Project never treats a scheduled future payment as proof that it was paid.
func Project(in Input) (Projection, error) {
	if in.AsOf.IsZero() || !date(in.Horizon) || in.Horizon.Format("2006-01-02") != "2027-12-31" {
		return Projection{}, errors.New("bounded end-2027 decision date required")
	}
	trade, err := marketDate(in.AsOf)
	if err != nil || !in.Horizon.After(trade) {
		return Projection{}, errors.New("horizon elapsed")
	}
	terms, err := in.Terms.value(in.AsOf, false)
	if err != nil {
		return Projection{}, err
	}
	if err := bond.RequireAnalyticsDayCount(terms.DayCount); err != nil {
		return Projection{}, err
	}
	convention, err := in.Settlement.value(in.AsOf, false)
	if err != nil {
		return Projection{}, err
	}
	basis, err := in.Basis.value(in.AsOf, false)
	if err != nil {
		return Projection{}, err
	}
	liquidity, err := in.Liquidity.value(in.AsOf, false)
	if err != nil {
		return Projection{}, err
	}
	if liquidity.ObservedAt.IsZero() || liquidity.ObservedAt.After(in.AsOf) || in.AsOf.Sub(liquidity.ObservedAt) > 7*24*time.Hour || liquidity.BaseLiquidationDays <= 0 || liquidity.BaseLiquidationDays > 5 || liquidity.ParticipationBPS != 1000 {
		return Projection{}, errors.New("current synthetic liquidity unavailable or stale")
	}
	if convention.LagBusinessDays < 0 || convention.LagBusinessDays > 10 || convention.PiecesPerLot != 1 || basis.DirtyAcquisitionKopecks <= 0 || terms.ExCouponBusinessDays < 0 {
		return Projection{}, errors.New("invalid settlement, basis or ex-coupon convention")
	}
	open, err := terms.Calendar.IsBusinessDay(trade)
	if err != nil || !open {
		return Projection{}, errors.New("trade market date lacks sourced open calendar status")
	}
	settlement, err := terms.Calendar.SettlementDate(trade, convention.LagBusinessDays)
	if err != nil {
		return Projection{}, err
	}
	if !settlement.After(terms.IssueDate) || !settlement.Before(terms.MaturityDate) || settlement.After(in.Horizon) {
		return Projection{}, errors.New("settlement outside supported horizon or bond life")
	}
	contractual, buyer, excluded, err := bond.BuyerFlows(terms, settlement)
	if err != nil {
		return Projection{}, err
	}
	rawInput, _ := json.Marshal(struct {
		Version string
		Input   Input
	}{Version, in})
	ih := sha256.Sum256(rawInput)
	p := Projection{Version: Version, State: "PRICED_HYPOTHETICAL", Synthetic: true, AsOf: in.AsOf.UTC(), TradeDate: trade, SettlementDate: settlement, Horizon: in.Horizon, InstrumentRef: terms.InstrumentRef, MaturityDate: terms.MaturityDate, PiecesPerLot: convention.PiecesPerLot, BasisKopecks: basis.DirtyAcquisitionKopecks, TermsSourceRef: in.Terms.SourceRef, TermsSHA256: in.Terms.SHA256, CalendarVersion: terms.Calendar.Version, LiquiditySourceRef: in.Liquidity.SourceRef, LiquidityAsOf: liquidity.ObservedAt, BaseLiquidationDays: liquidity.BaseLiquidationDays, BaseParticipationBPS: liquidity.ParticipationBPS, RiskMethod: "nonnegative-yield ACT/365 zero-discount upper bound; rounded up", Receivable: []ReceivableFlow{}, ExcludedCouponIDs: excluded, InputSHA256: hex.EncodeToString(ih[:])}
	for _, f := range contractual {
		if f.Component != "PRINCIPAL" || f.ContractDate.After(settlement) {
			continue
		}
		if f.ContractDate.Equal(settlement) {
			return Projection{}, errors.New("same-day principal entitlement cutoff unknown")
		}
		if f.PaymentDate.After(settlement) {
			return Projection{}, errors.New("unsettled pre-trade principal entitlement unknown")
		}
		p.PriorPrincipalKopecks, err = add(p.PriorPrincipalKopecks, f.AmountKopecks)
		if err != nil {
			return Projection{}, err
		}
	}
	p.PrincipalRiskKopecks = terms.FaceKopecks - p.PriorPrincipalKopecks
	if in.Call != nil && in.Default != nil {
		return Projection{}, errors.New("call and default path conflict")
	}
	if in.Recovery != nil && in.Default == nil {
		return Projection{}, errors.New("recovery without recognized default")
	}
	var call *bond.Offer
	if in.Call != nil {
		notice, e := in.Call.value(in.AsOf, true)
		if e != nil {
			return Projection{}, e
		}
		if !date(notice.EffectiveDate) || !notice.EffectiveDate.Equal(in.Call.EffectiveFrom) || !notice.EffectiveDate.After(settlement) {
			return Projection{}, errors.New("call notice chronology invalid")
		}
		for i := range terms.Offers {
			if terms.Offers[i].ID == notice.OfferID && terms.Offers[i].Kind == "CALL" && terms.Offers[i].Date.Equal(notice.EffectiveDate) {
				call = &terms.Offers[i]
			}
		}
		if call == nil {
			return Projection{}, errors.New("call notice does not match terms")
		}
		for _, f := range contractual {
			if f.Component == "COUPON" && f.ContractDate.Equal(call.Date) && notice.CouponRule != "ADDITIONAL_REPLACES_CONTRACTUAL" {
				return Projection{}, errors.New("same-date call coupon settlement rule missing")
			}
		}
	}
	for _, o := range terms.Offers {
		if o.Date.After(settlement) && (call == nil || o.ID != call.ID) && (call == nil || o.Date.Before(call.Date)) {
			p.State, p.Reason = "UNPRICED", "UNRESOLVED_OFFER"
			return finish(p), nil
		}
	}
	if in.Default != nil {
		event, e := in.Default.value(in.AsOf, true)
		if e != nil {
			return Projection{}, e
		}
		if !date(event.EffectiveDate) || !event.EffectiveDate.Equal(in.Default.EffectiveFrom) || event.EffectiveDate.After(trade) {
			return Projection{}, errors.New("default occurrence not known at decision")
		}
		p.State, p.Reason = "ABSTAIN", "RECOGNIZED_DEFAULT"
		filtered := buyer[:0]
		for _, f := range buyer {
			if f.PaymentDate.Before(event.EffectiveDate) {
				filtered = append(filtered, f)
			}
		}
		buyer = filtered
		if in.Recovery != nil {
			recovery, e := in.Recovery.value(in.AsOf, true)
			if e != nil {
				return Projection{}, e
			}
			if !date(recovery.PaymentDate) || !recovery.PaymentDate.Equal(in.Recovery.EffectiveFrom) || recovery.PaymentDate.Before(event.EffectiveDate) || recovery.AmountKopecks < 0 || recovery.AmountKopecks > terms.FaceKopecks-p.PriorPrincipalKopecks {
				return Projection{}, errors.New("recovery chronology or amount invalid")
			}
			if !recovery.PaymentDate.After(in.Horizon) {
				buyer = append(buyer, bond.CashFlow{ID: "recovery", Component: "RECOVERY", ContractDate: recovery.PaymentDate, PaymentDate: recovery.PaymentDate, AmountKopecks: recovery.AmountKopecks})
			}
		}
	}
	if call != nil {
		filtered := buyer[:0]
		for _, f := range buyer {
			if f.ContractDate.Before(call.Date) {
				filtered = append(filtered, f)
			}
		}
		buyer = filtered
		var before int64 = p.PriorPrincipalKopecks
		for _, f := range buyer {
			if f.Component == "PRINCIPAL" {
				before, err = add(before, f.AmountKopecks)
				if err != nil {
					return Projection{}, err
				}
			}
		}
		if call.RedeemedPrincipalKopecks <= 0 || call.RedeemedPrincipalKopecks != terms.FaceKopecks-before {
			return Projection{}, errors.New("call must extinguish full outstanding principal")
		}
		paid, e := terms.Calendar.AdjustForProjection(call.Date, terms.BusinessDayConvention)
		if e != nil {
			return Projection{}, e
		}
		buyer = append(buyer, bond.CashFlow{ID: call.ID + "-capital", Component: "OFFER_REDEMPTION", ContractDate: call.Date, PaymentDate: paid, AmountKopecks: call.RedemptionKopecks})
		if call.AdditionalCouponKopecks > 0 {
			buyer = append(buyer, bond.CashFlow{ID: call.ID + "-coupon", Component: "COUPON", ContractDate: call.Date, PaymentDate: paid, AmountKopecks: call.AdditionalCouponKopecks})
		}
	}
	sort.SliceStable(buyer, func(i, j int) bool {
		if !buyer[i].PaymentDate.Equal(buyer[j].PaymentDate) {
			return buyer[i].PaymentDate.Before(buyer[j].PaymentDate)
		}
		if !buyer[i].ContractDate.Equal(buyer[j].ContractDate) {
			return buyer[i].ContractDate.Before(buyer[j].ContractDate)
		}
		return buyer[i].ID < buyer[j].ID
	})
	principalExtinguished := p.PriorPrincipalKopecks
	for _, f := range buyer {
		if f.AmountKopecks < 0 {
			return Projection{}, errors.New("negative dated cash flow")
		}
		if f.Component == "PRINCIPAL" {
			principalExtinguished, err = add(principalExtinguished, f.AmountKopecks)
			if err != nil {
				return Projection{}, err
			}
		}
		if !f.PaymentDate.After(in.Horizon) {
			p.Receivable = append(p.Receivable, receivableFlow(f))
			switch f.Component {
			case "PRINCIPAL":
				p.PrincipalPaidKopecks, err = add(p.PrincipalPaidKopecks, f.AmountKopecks)
			case "OFFER_REDEMPTION", "RECOVERY":
				p.PrincipalCashKopecks, err = add(p.PrincipalCashKopecks, f.AmountKopecks)
			case "COUPON":
				p.CouponKopecks, err = add(p.CouponKopecks, f.AmountKopecks)
			default:
				return Projection{}, errors.New("unsupported dated flow component")
			}
			if err != nil {
				return Projection{}, err
			}
		}
	}
	if call != nil {
		principalExtinguished, err = add(principalExtinguished, call.RedeemedPrincipalKopecks)
		if err != nil {
			return Projection{}, err
		}
	}
	if principalExtinguished != terms.FaceKopecks && in.Default == nil {
		return Projection{}, errors.New("principal schedule not conserved")
	}
	if in.Default != nil {
		p.ResidualPrincipalKopecks = terms.FaceKopecks - p.PriorPrincipalKopecks - p.PrincipalPaidKopecks
		p.PrincipalCashKopecks, err = add(p.PrincipalCashKopecks, p.PrincipalPaidKopecks)
		if err != nil {
			return Projection{}, err
		}
		p.ReceiptsKopecks, err = add(p.PrincipalCashKopecks, p.CouponKopecks)
		if err != nil {
			return Projection{}, err
		}
		return finish(p), nil
	}
	principalAtHorizon, err := add(p.PriorPrincipalKopecks, p.PrincipalPaidKopecks)
	if err != nil {
		return Projection{}, err
	}
	if call != nil && !call.Date.After(in.Horizon) {
		for _, f := range p.Receivable {
			if f.ID == call.ID+"-capital" {
				principalAtHorizon, err = add(principalAtHorizon, call.RedeemedPrincipalKopecks)
				if err != nil {
					return Projection{}, err
				}
			}
		}
	}
	p.ResidualPrincipalKopecks = terms.FaceKopecks - principalAtHorizon
	if p.ResidualPrincipalKopecks < 0 {
		return Projection{}, errors.New("negative residual principal")
	}
	if p.ResidualPrincipalKopecks > 0 {
		if !terms.MaturityDate.After(in.Horizon) || call != nil && !call.Date.After(in.Horizon) {
			p.State, p.Reason = "UNPRICED", "DELAYED_REDEMPTION_RECEIVABLE_UNPRICED"
			return finish(p), nil
		}
		if in.Exit == nil {
			p.State, p.Reason = "UNPRICED", "HORIZON_EXIT_EVIDENCE_MISSING"
			return finish(p), nil
		}
		exit, e := in.Exit.value(in.AsOf, false)
		if e != nil {
			return Projection{}, e
		}
		if !exit.HypotheticalFutureBidOnly || !exit.HorizonDate.Equal(in.Horizon) || exit.DirtyBidKopecks <= 0 || exit.StressedDirtyBidKopecks <= 0 || exit.StressedDirtyBidKopecks > exit.DirtyBidKopecks || exit.SlippageKopecks < 0 || exit.DepthLots < 1 || exit.DepthLots > 1000000 || exit.TurnoverLotsPerDay < 10 || exit.TurnoverLotsPerDay > 1000000 || exit.BaseLiquidationDays <= 0 || exit.BaseLiquidationDays > 5 || exit.StressedLiquidationDays <= 0 || exit.StressedLiquidationDays > 5 {
			return Projection{}, errors.New("unsupported hypothetical horizon exit or stressed liquidity")
		}
		baseCapacity := (10000 + exit.TurnoverLotsPerDay*1000 - 1) / (exit.TurnoverLotsPerDay * 1000)
		stressCapacity := (10000 + exit.TurnoverLotsPerDay*500 - 1) / (exit.TurnoverLotsPerDay * 500)
		if exit.BaseLiquidationDays < baseCapacity || exit.StressedLiquidationDays < stressCapacity || exit.StressedLiquidationDays < 2*exit.BaseLiquidationDays {
			return Projection{}, errors.New("hypothetical exit days contradict half-turnover capacity")
		}
		p.ExitGrossKopecks, p.ExitStressKopecks, p.ExitSlippageKopecks = exit.DirtyBidKopecks, exit.StressedDirtyBidKopecks, exit.SlippageKopecks
		p.ExitSourceRef, p.ExitBaseDays, p.ExitStressedDays = in.Exit.SourceRef, exit.BaseLiquidationDays, exit.StressedLiquidationDays
		if p.BaseLiquidationDays < exit.BaseLiquidationDays {
			p.BaseLiquidationDays = exit.BaseLiquidationDays
		}
		p.ExitFeeKopecks, err = ceilBPS(exit.DirtyBidKopecks, 4)
		if err != nil {
			return Projection{}, err
		}
	} else if in.Exit != nil {
		return Projection{}, errors.New("horizon exit would double count fully redeemed principal")
	}
	p.PrincipalCashKopecks, err = add(p.PrincipalCashKopecks, p.PrincipalPaidKopecks)
	if err != nil {
		return Projection{}, err
	}
	p.ReceiptsKopecks, err = add(p.PrincipalCashKopecks, p.CouponKopecks)
	if err != nil {
		return Projection{}, err
	}
	capital, err := add(p.PrincipalCashKopecks, p.ExitGrossKopecks)
	if err != nil {
		return Projection{}, err
	}
	capital, err = add(capital, -basis.DirtyAcquisitionKopecks)
	if err != nil {
		return Projection{}, err
	}
	if capital < 0 {
		capital = 0
	}
	taxable, err := add(p.CouponKopecks, capital)
	if err != nil {
		return Projection{}, err
	}
	p.ProvisionalTaxKopecks, err = ceilBPS(taxable, 1500)
	if err != nil {
		return Projection{}, err
	}
	value, err := add(p.ReceiptsKopecks, p.ExitGrossKopecks)
	if err != nil {
		return Projection{}, err
	}
	for _, cost := range []int64{p.ExitFeeKopecks, p.ExitSlippageKopecks, p.ProvisionalTaxKopecks} {
		value, err = add(value, -cost)
		if err != nil {
			return Projection{}, err
		}
	}
	if value < 0 {
		return Projection{}, errors.New("negative net horizon value")
	}
	p.HorizonNetKopecks = value
	p.DurationBPSYears, p.DV01KopecksPerBP, err = rateRisk(buyer, settlement, basis.DirtyAcquisitionKopecks)
	if err != nil {
		return Projection{}, err
	}
	if p.ExitGrossKopecks > 0 {
		p.ExitDurationBPSYears, p.ExitDV01KopecksPerBP, err = rateRisk(buyer, in.Horizon, p.ExitGrossKopecks)
		if err != nil {
			return Projection{}, err
		}
	}
	return finish(p), nil
}
