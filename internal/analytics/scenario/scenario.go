// Package scenario models deterministic stress outcomes, not loss guarantees.
package scenario

import (
	"errors"
	"math/big"
	"sort"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/dated"
)

const EngineVersion = "m5-scenario-v1"

var ErrStressedLiquidationCapacity = errors.New("STRESSED_LIQUIDATION_CAPACITY_UNPRICED")

type Position struct {
	InstrumentRef            string         `json:"instrument_ref"`
	IssuerRef                string         `json:"issuer_ref"`
	GroupRef                 string         `json:"group_ref"`
	Sector                   string         `json:"sector"`
	Currency                 string         `json:"currency"`
	FXSourceRef              string         `json:"fx_source_ref,omitempty"`
	IsOFZ                    bool           `json:"is_ofz"`
	WeakCredit               bool           `json:"weak_credit"`
	Lots                     int64          `json:"lots"`
	CurrentValueKopecks      int64          `json:"current_value_kopecks"`
	FutureReceiptsKopecks    int64          `json:"future_receipts_kopecks"`
	HorizonExitKopecks       int64          `json:"horizon_exit_kopecks"`
	ExitSourceRef            string         `json:"exit_source_ref,omitempty"`
	PrincipalRiskKopecks     int64          `json:"principal_risk_kopecks"`
	DV01KopecksPerBP         int64          `json:"dv01_kopecks_per_bp"`
	ExitDV01KopecksPerBP     int64          `json:"exit_dv01_kopecks_per_bp"`
	DurationBPSYears         int64          `json:"duration_bps_years"`
	BaseLiquidationDays      int64          `json:"base_liquidation_days"`
	BaseParticipationBPS     int64          `json:"base_participation_bps"`
	LiquidityAsOf            time.Time      `json:"liquidity_as_of"`
	LiquiditySourceRef       string         `json:"liquidity_source_ref"`
	Maturity                 time.Time      `json:"maturity"`
	SourceRefs               []string       `json:"source_refs"`
	DatedReceipts            []DatedReceipt `json:"dated_receipts,omitempty"`
	DatedProjectionSHA256    string         `json:"dated_projection_sha256,omitempty"`
	ResidualPrincipalKopecks int64          `json:"residual_principal_kopecks,omitempty"`
	ExitStressKopecks        int64          `json:"exit_stress_kopecks,omitempty"`
}

type DatedReceipt struct {
	ID            string    `json:"id"`
	PaymentDate   time.Time `json:"payment_date"`
	Component     string    `json:"component"`
	AmountKopecks int64     `json:"amount_kopecks"`
}

type Portfolio struct {
	AsOf                time.Time  `json:"as_of"`
	Horizon             time.Time  `json:"horizon"`
	CashKopecks         int64      `json:"cash_kopecks"`
	VerifiedNAVKopecks  int64      `json:"verified_nav_kopecks"`
	MaxExitDays         int64      `json:"max_exit_days"`
	MaxLiquidityAgeDays int64      `json:"max_liquidity_age_days"`
	MaxParticipationBPS int64      `json:"max_participation_bps"`
	Positions           []Position `json:"positions"`
	Synthetic           bool       `json:"synthetic"`
}

type Shock struct {
	Code                 string `json:"code"`
	RateShortBPS         int64  `json:"rate_short_bps"`
	RateLongBPS          int64  `json:"rate_long_bps"`
	CorporateSpreadBPS   int64  `json:"corporate_spread_bps"`
	WeakSpreadBPS        int64  `json:"weak_spread_bps"`
	FXDownBPS            int64  `json:"fx_down_bps"`
	LiquidityHaircutBPS  int64  `json:"liquidity_haircut_bps"`
	DefaultGroupRef      string `json:"default_group_ref,omitempty"`
	RecoveryBPS          int64  `json:"recovery_bps"`
	RecoveryAfterHorizon bool   `json:"recovery_after_horizon"`
	LiquidityTurnoverBPS int64  `json:"liquidity_turnover_bps"`
}

type Outcome struct {
	Shock                             Shock  `json:"shock"`
	InterimWealthKopecks              int64  `json:"interim_wealth_kopecks"`
	TerminalWealthKopecks             int64  `json:"terminal_wealth_kopecks"`
	InterimLossKopecks                int64  `json:"interim_loss_kopecks"`
	TerminalLossKopecks               int64  `json:"terminal_loss_kopecks"`
	TerminalDownsideVersusBaseKopecks int64  `json:"terminal_downside_versus_base_kopecks"`
	Assumption                        string `json:"assumption"`
}

type Result struct {
	EngineVersion            string    `json:"engine_version"`
	AsOf                     time.Time `json:"as_of"`
	Horizon                  time.Time `json:"horizon"`
	Synthetic                bool      `json:"synthetic"`
	NAVKopecks               int64     `json:"nav_kopecks"`
	BaseTerminalGrossKopecks int64     `json:"base_terminal_gross_kopecks"`
	ValueConvention          string    `json:"value_convention"`
	LargestCorporateGroup    string    `json:"largest_corporate_group"`
	Outcomes                 []Outcome `json:"outcomes"`
	Sensitivity              []Outcome `json:"sensitivity"`
	Caveat                   string    `json:"caveat"`
}

func DefaultShocks(defaultGroup string) []Shock {
	shocks := []Shock{
		{Code: "RATE_PARALLEL_UP_200", RateShortBPS: 200, RateLongBPS: 200},
		{Code: "CURVE_FRONT_UP_300_BACK_UP_100", RateShortBPS: 300, RateLongBPS: 100},
		{Code: "CORPORATE_SPREAD_UP_300", CorporateSpreadBPS: 300, WeakSpreadBPS: 500},
		{Code: "FX_RUB_APPRECIATION_20PCT", FXDownBPS: 2000},
		{Code: "LIQUIDITY_HALF_TURNOVER_2PCT", LiquidityHaircutBPS: 200, LiquidityTurnoverBPS: 5000},
		{Code: "COMBINED_STRESS", RateShortBPS: 200, RateLongBPS: 200, CorporateSpreadBPS: 300, WeakSpreadBPS: 500, FXDownBPS: 2000, LiquidityHaircutBPS: 200, LiquidityTurnoverBPS: 5000, DefaultGroupRef: defaultGroup},
	}
	if defaultGroup != "" {
		shocks = append(shocks, Shock{Code: "LARGEST_GROUP_DEFAULT_ZERO_RECOVERY", DefaultGroupRef: defaultGroup})
	}
	return shocks
}

func Evaluate(p Portfolio) (Result, error) {
	return evaluate(p, nil)
}

// EvaluateDated requires source-validated projections, not caller-supplied aggregate labels.
func EvaluateDated(p Portfolio, proofs map[string]dated.Verified) (Result, error) {
	if proofs == nil || !p.Synthetic {
		return Result{}, errors.New("synthetic dated proofs required")
	}
	return evaluate(p, proofs)
}

func evaluate(p Portfolio, proofs map[string]dated.Verified) (Result, error) {
	datedMode := proofs != nil
	if p.AsOf.IsZero() || p.Horizon.IsZero() || !p.Horizon.After(p.AsOf) || p.VerifiedNAVKopecks <= 0 || p.CashKopecks < 0 || p.MaxExitDays <= 0 || p.MaxLiquidityAgeDays <= 0 || p.MaxLiquidityAgeDays > 365 || p.MaxParticipationBPS <= 0 || p.MaxParticipationBPS > 10000 {
		return Result{}, errors.New("invalid portfolio dates, NAV, or cash")
	}
	current := big.NewInt(p.CashKopecks)
	base := big.NewInt(p.CashKopecks)
	groupValue := map[string]*big.Int{}
	seen := map[string]bool{}
	for _, position := range p.Positions {
		if err := validatePosition(position, p, proofs); err != nil {
			return Result{}, err
		}
		if seen[position.InstrumentRef] {
			return Result{}, errors.New("duplicate scenario instrument")
		}
		seen[position.InstrumentRef] = true
		current.Add(current, big.NewInt(position.CurrentValueKopecks))
		base.Add(base, new(big.Int).Add(big.NewInt(position.FutureReceiptsKopecks), big.NewInt(position.HorizonExitKopecks)))
		if !position.IsOFZ {
			if groupValue[position.GroupRef] == nil {
				groupValue[position.GroupRef] = new(big.Int)
			}
			groupValue[position.GroupRef].Add(groupValue[position.GroupRef], big.NewInt(position.CurrentValueKopecks))
		}
	}
	if !current.IsInt64() || current.Int64() != p.VerifiedNAVKopecks || !base.IsInt64() {
		return Result{}, errors.New("scenario portfolio does not reconcile to verified NAV or overflows")
	}
	groups := make([]string, 0, len(groupValue))
	for group := range groupValue {
		groups = append(groups, group)
	}
	sort.Strings(groups)
	largest := ""
	for _, group := range groups {
		if largest == "" || groupValue[group].Cmp(groupValue[largest]) > 0 {
			largest = group
		}
	}
	r := Result{EngineVersion: EngineVersion, AsOf: p.AsOf.UTC(), Horizon: p.Horizon.UTC(), Synthetic: p.Synthetic, NAVKopecks: p.VerifiedNAVKopecks, BaseTerminalGrossKopecks: base.Int64(), ValueConvention: "gross contractual receipts and sourced horizon exit mark; excludes fees, taxes, accrued-interest adjustment, slippage, and reinvestment", LargestCorporateGroup: largest, Outcomes: []Outcome{}, Sensitivity: []Outcome{}, Caveat: "Modeled deterministic stress, not a realized-loss guarantee; rates, spreads, liquidity, default and FX can be worse than these assumptions."}
	if datedMode {
		r.EngineVersion = "m5d-dated-scenario-v1"
		r.ValueConvention = "source-pinned dated buyer receipts through Moscow horizon plus hypothetical residual exit; excludes provisional taxes, fees and slippage until optimizer netting"
	}
	for _, shock := range DefaultShocks(largest) {
		outcome, err := applyMode(p, shock, datedMode)
		if err != nil {
			return Result{}, err
		}
		outcome.TerminalDownsideVersusBaseKopecks = downside(base.Int64(), outcome.TerminalWealthKopecks)
		r.Outcomes = append(r.Outcomes, outcome)
	}
	for _, tc := range []struct {
		code                    string
		rate, recovery, haircut int64
		delayed                 bool
	}{{"COMBINED_RECOVERY_20PCT_BY_HORIZON", 200, 2000, 200, false}, {"COMBINED_RECOVERY_20PCT_DELAYED", 200, 2000, 200, true}, {"COMBINED_RATE_UP_300", 300, 0, 200, false}, {"COMBINED_LIQUIDITY_5PCT", 200, 0, 500, false}} {
		shock := Shock{Code: "COMBINED_STRESS", RateShortBPS: 200, RateLongBPS: 200, CorporateSpreadBPS: 300, WeakSpreadBPS: 500, FXDownBPS: 2000, LiquidityHaircutBPS: 200, LiquidityTurnoverBPS: 5000, DefaultGroupRef: largest}
		shock.Code = tc.code
		shock.RateShortBPS = tc.rate
		shock.RateLongBPS = tc.rate
		shock.RecoveryBPS = tc.recovery
		shock.RecoveryAfterHorizon = tc.delayed
		shock.LiquidityHaircutBPS = tc.haircut
		outcome, err := applyMode(p, shock, datedMode)
		if err != nil {
			return Result{}, err
		}
		outcome.TerminalDownsideVersusBaseKopecks = downside(base.Int64(), outcome.TerminalWealthKopecks)
		r.Sensitivity = append(r.Sensitivity, outcome)
	}
	return r, nil
}

func downside(base, stressed int64) int64 {
	if stressed >= base {
		return 0
	}
	return base - stressed
}

func scaledEquals(unit, lots, observed int64) bool {
	x := new(big.Int).Mul(big.NewInt(unit), big.NewInt(lots))
	return x.IsInt64() && x.Int64() == observed
}

func validatePosition(x Position, p Portfolio, proofs map[string]dated.Verified) error {
	if x.InstrumentRef == "" || x.GroupRef == "" || x.Currency == "" || x.Lots <= 0 || x.CurrentValueKopecks <= 0 || x.FutureReceiptsKopecks < 0 || x.HorizonExitKopecks < 0 || x.PrincipalRiskKopecks < 0 || x.DV01KopecksPerBP < 0 || x.ExitDV01KopecksPerBP < 0 || x.DurationBPSYears < 0 || x.BaseLiquidationDays <= 0 || x.BaseParticipationBPS <= 0 || x.BaseParticipationBPS > p.MaxParticipationBPS || x.LiquiditySourceRef == "" || x.LiquidityAsOf.IsZero() || x.LiquidityAsOf.After(p.AsOf) || p.AsOf.Sub(x.LiquidityAsOf) > time.Duration(p.MaxLiquidityAgeDays)*24*time.Hour || x.Maturity.IsZero() || len(x.SourceRefs) == 0 {
		return errors.New("incomplete scenario position")
	}
	if x.Currency != "RUB" && x.FXSourceRef == "" {
		return errors.New("non-RUB position lacks conversion provenance")
	}
	if proofs != nil {
		proof, ok := proofs[x.InstrumentRef]
		if !ok {
			return errors.New("dated position has no verified source proof")
		}
		projection, err := proof.Projection()
		if err != nil || projection.InstrumentRef != x.InstrumentRef || projection.ResultSHA256 != x.DatedProjectionSHA256 || projection.State != "PRICED_HYPOTHETICAL" || !projection.AsOf.Equal(p.AsOf) || !projection.Horizon.Equal(p.Horizon) || !projection.MaturityDate.Equal(x.Maturity) || projection.ExitSourceRef != x.ExitSourceRef {
			return errors.New("dated position proof mismatch")
		}
		if x.Lots <= 0 || !scaledEquals(projection.ReceiptsKopecks, x.Lots, x.FutureReceiptsKopecks) || !scaledEquals(projection.PrincipalRiskKopecks, x.Lots, x.PrincipalRiskKopecks) || !scaledEquals(projection.ResidualPrincipalKopecks, x.Lots, x.ResidualPrincipalKopecks) || !scaledEquals(projection.ExitGrossKopecks, x.Lots, x.HorizonExitKopecks) || !scaledEquals(projection.ExitStressKopecks, x.Lots, x.ExitStressKopecks) || !scaledEquals(projection.BaseLiquidationDays, x.Lots, x.BaseLiquidationDays) || !scaledEquals(projection.DV01KopecksPerBP, x.Lots, x.DV01KopecksPerBP) || !scaledEquals(projection.ExitDV01KopecksPerBP, x.Lots, x.ExitDV01KopecksPerBP) || x.DurationBPSYears != projection.DurationBPSYears || x.BaseParticipationBPS != projection.BaseParticipationBPS || x.LiquiditySourceRef != projection.LiquiditySourceRef || !x.LiquidityAsOf.Equal(projection.LiquidityAsOf) || len(x.DatedReceipts) != len(projection.Receivable) {
			return errors.New("dated position economics differ from proof")
		}
		for i, f := range projection.Receivable {
			actual := x.DatedReceipts[i]
			if actual.ID != f.ID || actual.Component != f.Component || !actual.PaymentDate.Equal(f.PaymentDate) || !scaledEquals(f.AmountKopecks, x.Lots, actual.AmountKopecks) {
				return errors.New("dated component differs from proof")
			}
		}
		if x.Currency != "RUB" || x.DatedReceipts == nil || x.DatedProjectionSHA256 == "" || x.ResidualPrincipalKopecks < 0 || x.ExitStressKopecks < 0 {
			return errors.New("validated dated RUB projection required")
		}
		total := big.NewInt(0)
		seen := map[string]bool{}
		moscow, err := time.LoadLocation("Europe/Moscow")
		if err != nil {
			return err
		}
		marketAsOf := p.AsOf.In(moscow)
		trade := time.Date(marketAsOf.Year(), marketAsOf.Month(), marketAsOf.Day(), 0, 0, 0, 0, time.UTC)
		for _, f := range x.DatedReceipts {
			if f.ID == "" || seen[f.ID] || f.AmountKopecks < 0 || !f.PaymentDate.After(trade) || f.PaymentDate.After(p.Horizon) || (f.Component != "COUPON" && f.Component != "PRINCIPAL" && f.Component != "OFFER_REDEMPTION") {
				return errors.New("invalid dated receipt")
			}
			seen[f.ID] = true
			total.Add(total, big.NewInt(f.AmountKopecks))
		}
		if !total.IsInt64() || total.Int64() != x.FutureReceiptsKopecks {
			return errors.New("dated receipts do not reconcile to scenario aggregate")
		}
		if x.ResidualPrincipalKopecks > 0 && (x.HorizonExitKopecks <= 0 || x.ExitStressKopecks <= 0 || x.ExitStressKopecks > x.HorizonExitKopecks || x.ExitSourceRef == "") {
			return errors.New("residual principal horizon exit unpriced")
		}
		if x.ResidualPrincipalKopecks == 0 && (x.HorizonExitKopecks != 0 || x.ExitStressKopecks != 0) {
			return errors.New("fully redeemed bond has fictitious horizon exit")
		}
	} else {
		if x.Maturity.After(p.Horizon) && (x.HorizonExitKopecks <= 0 || x.ExitSourceRef == "") {
			return errors.New("post-horizon exit unpriced")
		}
		if x.Maturity.After(p.Horizon) && x.FutureReceiptsKopecks != 0 {
			return errors.New("post-horizon receipts require dated pre-horizon cash flows")
		}
		if !x.Maturity.After(p.Horizon) && x.HorizonExitKopecks != 0 {
			return errors.New("matured instrument has fictitious horizon exit")
		}
	}
	return nil
}

func apply(p Portfolio, shock Shock) (Outcome, error) { return applyMode(p, shock, false) }

func applyMode(p Portfolio, shock Shock, dated bool) (Outcome, error) {
	if shock.Code == "" || shock.RecoveryBPS < 0 || shock.RecoveryBPS > 10000 || shock.FXDownBPS < 0 || shock.FXDownBPS > 10000 || shock.LiquidityHaircutBPS < 0 || shock.LiquidityHaircutBPS > 10000 || shock.LiquidityTurnoverBPS < 0 || shock.LiquidityTurnoverBPS > 10000 {
		return Outcome{}, errors.New("invalid stress assumptions")
	}
	interim := big.NewInt(p.CashKopecks)
	terminal := big.NewInt(p.CashKopecks)
	for _, x := range p.Positions {
		isDefault := shock.DefaultGroupRef != "" && !x.IsOFZ && x.GroupRef == shock.DefaultGroupRef
		if isDefault {
			recovered := ceilBPS(x.PrincipalRiskKopecks, shock.RecoveryBPS)
			// Recovery is not assumed to be available at the instant of default.
			if !shock.RecoveryAfterHorizon {
				terminal.Add(terminal, recovered)
			}
			continue // Default replaces rate/spread loss; no double count.
		}
		if shock.LiquidityTurnoverBPS > 0 {
			// The interim mark also needs a feasible liquidation window.
			days := new(big.Int).Mul(big.NewInt(x.BaseLiquidationDays), big.NewInt(10000))
			days.Add(days, big.NewInt(shock.LiquidityTurnoverBPS-1))
			days.Quo(days, big.NewInt(shock.LiquidityTurnoverBPS))
			if !days.IsInt64() || days.Int64() > p.MaxExitDays {
				return Outcome{}, ErrStressedLiquidationCapacity
			}
		}
		rate := shock.RateLongBPS
		if x.DurationBPSYears <= 10000 {
			rate = shock.RateShortBPS
		}
		spread := int64(0)
		if !x.IsOFZ {
			spread = shock.CorporateSpreadBPS
			if x.WeakCredit {
				spread = shock.WeakSpreadBPS
			}
		}
		priceLoss := new(big.Int).Mul(big.NewInt(x.DV01KopecksPerBP), big.NewInt(rate+spread))
		priceLoss.Add(priceLoss, ceilBPS(x.CurrentValueKopecks, shock.LiquidityHaircutBPS))
		if x.Currency != "RUB" {
			priceLoss.Add(priceLoss, ceilBPS(x.CurrentValueKopecks, shock.FXDownBPS))
		}
		marked := new(big.Int).Sub(big.NewInt(x.CurrentValueKopecks), priceLoss)
		if marked.Sign() < 0 {
			marked.SetInt64(0)
		}
		interim.Add(interim, marked)
		exit := big.NewInt(x.HorizonExitKopecks)
		if x.HorizonExitKopecks > 0 {
			exitLoss := new(big.Int).Mul(big.NewInt(x.ExitDV01KopecksPerBP), big.NewInt(rate+spread))
			exitLoss.Add(exitLoss, ceilBPS(x.HorizonExitKopecks, shock.LiquidityHaircutBPS))
			exit.Sub(exit, exitLoss)
			if dated && exit.Cmp(big.NewInt(x.ExitStressKopecks)) > 0 {
				exit.SetInt64(x.ExitStressKopecks)
			}
		}
		future := new(big.Int).Add(big.NewInt(x.FutureReceiptsKopecks), exit)
		if x.Currency != "RUB" {
			whole := new(big.Int).Add(big.NewInt(x.FutureReceiptsKopecks), big.NewInt(x.HorizonExitKopecks))
			fxLoss := new(big.Int).Mul(whole, big.NewInt(shock.FXDownBPS))
			fxLoss.Add(fxLoss, big.NewInt(9999)).Quo(fxLoss, big.NewInt(10000))
			future.Sub(future, fxLoss)
		}
		if future.Sign() < 0 {
			future.SetInt64(0)
		}
		terminal.Add(terminal, future)
	}
	if !interim.IsInt64() || !terminal.IsInt64() {
		return Outcome{}, errors.New("scenario wealth overflow")
	}
	interimLoss := new(big.Int).Sub(big.NewInt(p.VerifiedNAVKopecks), interim)
	terminalLoss := new(big.Int).Sub(big.NewInt(p.VerifiedNAVKopecks), terminal)
	if interimLoss.Sign() < 0 {
		interimLoss.SetInt64(0)
	}
	if terminalLoss.Sign() < 0 {
		terminalLoss.SetInt64(0)
	}
	if !interimLoss.IsInt64() || !terminalLoss.IsInt64() {
		return Outcome{}, errors.New("scenario loss overflow")
	}
	return Outcome{Shock: shock, InterimWealthKopecks: interim.Int64(), TerminalWealthKopecks: terminal.Int64(), InterimLossKopecks: interimLoss.Int64(), TerminalLossKopecks: terminalLoss.Int64(), Assumption: "instant interim shock; no coupon before shock, no reinvestment; recovery only by horizon if stated and not delayed; terminal exits require sourced capacity"}, nil
}

func ceilBPS(amount, bps int64) *big.Int {
	n := new(big.Int).Mul(big.NewInt(amount), big.NewInt(bps))
	n.Add(n, big.NewInt(9999))
	return n.Quo(n, big.NewInt(10000))
}
