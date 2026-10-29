package optimizer

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/sigaziev/bond-screener/internal/analytics/dated"
	"github.com/sigaziev/bond-screener/internal/analytics/scenario"
)

const DatedVersion = "m5d-dated-synthetic-optimizer-v1"

// DatedInput is a separate research contract; v1 caps each instrument at one lot
// because future operation-level fee and tax rounding cannot be scaled per lot.
type DatedInput struct {
	Base      Input         `json:"base"`
	Schedules []dated.Input `json:"schedules"`
}

type DatedResult struct {
	Version               string             `json:"version"`
	State                 string             `json:"state"`
	ReasonCodes           []string           `json:"reason_codes"`
	Synthetic             bool               `json:"synthetic"`
	RecommendationAllowed bool               `json:"recommendation_allowed"`
	InputSHA256           string             `json:"input_sha256"`
	ResultSHA256          string             `json:"result_sha256"`
	Projections           []dated.Projection `json:"projections"`
	Comparison            *Result            `json:"comparison,omitempty"`
}

func datedHash(v any) string {
	raw, _ := json.Marshal(v)
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}

func finishDated(r DatedResult) DatedResult {
	r.ResultSHA256 = ""
	r.ResultSHA256 = datedHash(r)
	return r
}

// EvaluateDated reprojects retained source bytes before any aggregate reaches the optimizer.
func EvaluateDated(din DatedInput) (DatedResult, error) {
	if !din.Base.Current.Synthetic || !din.Base.Gates.Synthetic || len(din.Schedules) == 0 || len(din.Schedules) != len(din.Base.Instruments) {
		return DatedResult{}, errors.New("complete synthetic dated input required")
	}
	r := DatedResult{Version: DatedVersion, State: "ABSTAIN", Synthetic: true, ReasonCodes: []string{}, Projections: []dated.Projection{}, InputSHA256: datedHash(struct {
		Version string
		Input   DatedInput
	}{DatedVersion, din})}
	proofs := map[string]dated.Verified{}
	for i, schedule := range din.Schedules {
		x := din.Base.Instruments[i]
		if x.MaxLots != 1 || x.CurrentLots < 0 || x.CurrentLots > 1 || x.Position.Lots != 1 || !schedule.AsOf.Equal(din.Base.Current.AsOf) || !schedule.Horizon.Equal(din.Base.Current.Horizon) {
			return DatedResult{}, errors.New("dated v1 requires one-piece, one-lot fixed synthetic input")
		}
		p, err := dated.Project(schedule)
		if err != nil {
			return DatedResult{}, fmt.Errorf("%s: %w", x.Position.InstrumentRef, err)
		}
		r.Projections = append(r.Projections, p)
		if p.InstrumentRef != x.Position.InstrumentRef {
			return DatedResult{}, errors.New("dated instrument identity mismatch")
		}
		if p.State != "PRICED_HYPOTHETICAL" {
			r.ReasonCodes = append(r.ReasonCodes, x.Position.InstrumentRef+":"+p.Reason)
			continue
		}
		proof, err := dated.Verify(schedule)
		if err != nil {
			return DatedResult{}, err
		}
		proofs[p.InstrumentRef] = proof
		if !datedInstrumentMatches(x, p) {
			return DatedResult{}, errors.New("caller aggregate or source label differs from dated projection")
		}
	}
	if len(r.ReasonCodes) > 0 {
		return finishDated(r), nil
	}
	in := din.Base
	in.datedProofs = proofs
	in.datedHash = r.InputSHA256
	comparison, err := evaluate(in)
	if err != nil {
		return DatedResult{}, err
	}
	r.Comparison = &comparison
	if comparison.State == "SYNTHETIC_RESEARCH_PREVIEW" {
		r.State = "SYNTHETIC_DATED_RESEARCH_ONLY"
	} else {
		r.ReasonCodes = append(r.ReasonCodes, comparison.ReasonCodes...)
	}
	return finishDated(r), nil
}

func datedInstrumentMatches(x Instrument, p dated.Projection) bool {
	if x.TermsSourceRef != p.TermsSourceRef || !x.Position.Maturity.Equal(p.MaturityDate) || x.TaxBasisKopecks != p.BasisKopecks || x.FuturePrincipalKopecks != p.PrincipalCashKopecks || x.FutureCouponKopecks != p.CouponKopecks || x.FutureTaxKopecks != p.ProvisionalTaxKopecks || x.Position.FutureReceiptsKopecks != p.ReceiptsKopecks || x.Position.PrincipalRiskKopecks != p.PrincipalRiskKopecks || x.Position.ResidualPrincipalKopecks != p.ResidualPrincipalKopecks || x.Position.HorizonExitKopecks != p.ExitGrossKopecks || x.Position.ExitStressKopecks != p.ExitStressKopecks || x.Position.ExitSourceRef != p.ExitSourceRef || x.Position.LiquiditySourceRef != p.LiquiditySourceRef || !x.Position.LiquidityAsOf.Equal(p.LiquidityAsOf) || x.Position.BaseLiquidationDays != p.BaseLiquidationDays || x.Position.BaseParticipationBPS != p.BaseParticipationBPS || x.Position.DurationBPSYears != p.DurationBPSYears || x.Position.DV01KopecksPerBP != p.DV01KopecksPerBP || x.Position.ExitDV01KopecksPerBP != p.ExitDV01KopecksPerBP || x.Position.DatedProjectionSHA256 != p.ResultSHA256 || len(x.Position.DatedReceipts) != len(p.Receivable) {
		return false
	}
	exitCosts, ok := sum(p.ExitFeeKopecks, p.ExitSlippageKopecks)
	if !ok || x.FutureExitCostKopecks != exitCosts {
		return false
	}
	for i, flow := range p.Receivable {
		d := x.Position.DatedReceipts[i]
		if d.ID != flow.ID || d.Component != flow.Component || !d.PaymentDate.Equal(flow.PaymentDate) || d.AmountKopecks != flow.AmountKopecks {
			return false
		}
	}
	return true
}

func applyProjection(x *Instrument, p dated.Projection) {
	x.FuturePrincipalKopecks = p.PrincipalCashKopecks
	x.FutureCouponKopecks = p.CouponKopecks
	x.FutureTaxKopecks = p.ProvisionalTaxKopecks
	x.FutureExitCostKopecks = p.ExitFeeKopecks + p.ExitSlippageKopecks
	x.TaxBasisKopecks = p.BasisKopecks
	x.TermsSourceRef = p.TermsSourceRef
	x.Position.FutureReceiptsKopecks = p.ReceiptsKopecks
	x.Position.PrincipalRiskKopecks = p.PrincipalRiskKopecks
	x.Position.ResidualPrincipalKopecks = p.ResidualPrincipalKopecks
	x.Position.HorizonExitKopecks = p.ExitGrossKopecks
	x.Position.ExitStressKopecks = p.ExitStressKopecks
	x.Position.ExitSourceRef = p.ExitSourceRef
	x.Position.LiquiditySourceRef = p.LiquiditySourceRef
	x.Position.LiquidityAsOf = p.LiquidityAsOf
	x.Position.BaseLiquidationDays = p.BaseLiquidationDays
	x.Position.BaseParticipationBPS = p.BaseParticipationBPS
	x.Position.DurationBPSYears = p.DurationBPSYears
	x.Position.DV01KopecksPerBP = p.DV01KopecksPerBP
	x.Position.ExitDV01KopecksPerBP = p.ExitDV01KopecksPerBP
	x.Position.DatedProjectionSHA256 = p.ResultSHA256
	x.Position.Maturity = p.MaturityDate
	x.Position.DatedReceipts = make([]scenario.DatedReceipt, 0, len(p.Receivable))
	for _, f := range p.Receivable {
		x.Position.DatedReceipts = append(x.Position.DatedReceipts, scenario.DatedReceipt{ID: f.ID, Component: f.Component, PaymentDate: f.PaymentDate, AmountKopecks: f.AmountKopecks})
	}
	if p.ExitGrossKopecks > 0 {
		x.Position.SourceRefs = append(x.Position.SourceRefs, p.ExitSourceRef)
	}
}
