package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/scenario"
	"github.com/sigaziev/bond-screener/internal/analytics/screener"
	"github.com/sigaziev/bond-screener/internal/policy/proposal"
)

const ProposalPreviewVersion = "m5-proposal-preview-v3"

// ProposalService exposes the current decision gates without turning a screen hit into an order.
type ProposalService struct {
	Portfolio       PortfolioService
	Screen          ScreenerService
	Research        DossierService
	DecisionHorizon string
	Logger          *slog.Logger
}

type ProposalAlternative struct {
	Code       string `json:"code"`
	State      string `json:"state"`
	Rationale  string `json:"rationale"`
	NetKopecks *int64 `json:"net_kopecks,omitempty"`
}

type ProposalPreview struct {
	State                  string                `json:"state"`
	CaptureRunID           string                `json:"capture_run_id"`
	AsOf                   time.Time             `json:"as_of"`
	PortfolioAnalysisAsOf  time.Time             `json:"portfolio_analysis_as_of"`
	Horizon                string                `json:"horizon"`
	Synthetic              bool                  `json:"synthetic"`
	RecommendationsAllowed bool                  `json:"recommendations_allowed"`
	OrdersAllowed          bool                  `json:"orders_allowed"`
	Confidence             string                `json:"confidence"`
	Rationale              string                `json:"rationale"`
	Gaps                   []string              `json:"gaps"`
	DiagnosticCodes        []string              `json:"diagnostic_codes"`
	BindingLimits          []string              `json:"binding_limits"`
	Alternatives           []ProposalAlternative `json:"alternatives"`
	ScenarioState          string                `json:"scenario_state"`
	ScenarioDeltas         []int64               `json:"scenario_deltas"`
	CaptureInputSHA256     string                `json:"capture_input_sha256"`
	PortfolioInputSHA256   string                `json:"portfolio_input_sha256"`
	ScreenInputSHA256      string                `json:"screen_input_sha256,omitempty"`
	EvidenceInputSHA256    []string              `json:"evidence_input_sha256"`
	InputSHA256            string                `json:"input_sha256"`
	ResultSHA256           string                `json:"result_sha256"`
	EngineVersion          string                `json:"engine_version"`
}

func (s ProposalService) Preview(ctx context.Context, runID string) (ProposalPreview, error) {
	portfolio, err := s.Portfolio.Summary(ctx, runID)
	if err != nil {
		return ProposalPreview{}, err
	}
	var screen ScreenerSnapshot
	diagnostics := []string{}
	if s.Screen.Reader != nil {
		screen, err = s.Screen.Screen(ctx, portfolio.CaptureRunID, screener.DefaultFilters())
		if err != nil {
			diagnostics = append(diagnostics, "SCREEN_LOAD_FAILED")
			if s.Logger != nil {
				s.Logger.Warn("proposal_dependency_failed", "component", "screen", "capture_run_id", portfolio.CaptureRunID)
			}
			screen = ScreenerSnapshot{}
		}
	} else {
		diagnostics = append(diagnostics, "SCREEN_NOT_CONFIGURED")
	}
	var index DossierIndex
	if s.Research.Reader != nil && s.Research.Evidence != nil {
		index, err = s.Research.Index(ctx, portfolio.CaptureRunID)
		if err != nil {
			diagnostics = append(diagnostics, "RESEARCH_LOAD_FAILED")
			if s.Logger != nil {
				s.Logger.Warn("proposal_dependency_failed", "component", "research", "capture_run_id", portfolio.CaptureRunID)
			}
			index = DossierIndex{}
		}
	} else {
		diagnostics = append(diagnostics, "RESEARCH_NOT_CONFIGURED")
	}
	return BuildProposalPreview(portfolio, screen, index, s.DecisionHorizon, diagnostics)
}

func BuildProposalPreview(portfolio PortfolioSnapshot, screen ScreenerSnapshot, index DossierIndex, horizon string, diagnostics []string) (ProposalPreview, error) {
	if portfolio.CaptureRunID == "" || portfolio.AnalysisInputSHA256 == "" {
		return ProposalPreview{}, errors.New("portfolio provenance unavailable")
	}
	if _, err := time.Parse("2006-01-02", horizon); err != nil {
		return ProposalPreview{}, errors.New("invalid proposal decision horizon")
	}
	marketLocation, err := time.LoadLocation("Europe/Moscow")
	if err != nil {
		return ProposalPreview{}, errors.New("market timezone unavailable")
	}
	r := ProposalPreview{State: "ABSTAIN", CaptureRunID: portfolio.CaptureRunID, AsOf: portfolio.CaptureAsOf.UTC(), PortfolioAnalysisAsOf: portfolio.AnalysisAsOf.UTC(), Horizon: horizon, Synthetic: portfolio.Synthetic, Confidence: "NONE", Rationale: "No proposed order: decision-time account NAV, market exit, and issuer evidence are not jointly validated.", Gaps: []string{}, DiagnosticCodes: sortedUnique(append([]string{}, diagnostics...)), BindingLimits: []string{}, Alternatives: []ProposalAlternative{}, ScenarioState: "UNAVAILABLE", ScenarioDeltas: []int64{}, CaptureInputSHA256: portfolio.CaptureInputSHA256, PortfolioInputSHA256: portfolio.AnalysisInputSHA256, ScreenInputSHA256: screen.AnalysisInputSHA256, EvidenceInputSHA256: []string{}, EngineVersion: ProposalPreviewVersion}
	if portfolio.Synthetic {
		r.Gaps = append(r.Gaps, "SYNTHETIC_ACCOUNT_CAPTURE")
	}
	if portfolio.AnalysisAsOf.After(portfolio.CaptureAsOf) {
		r.Gaps = append(r.Gaps, "PORTFOLIO_REPORT_LATER_THAN_MARKET_CAPTURE")
	}
	if portfolio.CaptureAsOf.In(marketLocation).Format("2006-01-02") > horizon {
		r.Gaps = append(r.Gaps, "DECISION_HORIZON_ELAPSED")
	}
	if !portfolio.Report.Reconciled || portfolio.Report.Consolidated.CashKopecks == nil {
		r.Gaps = append(r.Gaps, "UNRECONCILED_CONSOLIDATED_ACCOUNT_NAV")
	}
	for _, a := range portfolio.Report.Accounts {
		if !a.PendingComplete || len(a.PendingOrders) > 0 {
			r.Gaps = append(r.Gaps, "PENDING_ORDER_STATE_NOT_CLEAR")
			break
		}
	}
	if screen.CaptureRunID != portfolio.CaptureRunID || screen.AnalysisInputSHA256 == "" {
		r.Gaps = append(r.Gaps, "MARKET_SCREEN_UNAVAILABLE")
	} else {
		if !screen.OwnerProfile.OwnerReady {
			r.Gaps = append(r.Gaps, screen.OwnerProfile.Reasons...)
			if len(screen.OwnerProfile.Reasons) == 0 {
				r.Gaps = append(r.Gaps, "OWNER_PROFILE_UNAVAILABLE")
			}
		}
		if screen.DecisionHorizon != horizon {
			r.Gaps = append(r.Gaps, "SCREEN_HORIZON_MISMATCH")
		}
		if screen.Synthetic || !screen.RecommendationsAllowed {
			r.Gaps = append(r.Gaps, "MARKET_SOURCE_NOT_DECISION_READY")
		}
		if screen.CoverageState != "COMPLETE" {
			r.Gaps = append(r.Gaps, "MARKET_UNIVERSE_COVERAGE_NOT_VERIFIED")
		}
	}
	if index.CaptureRunID != portfolio.CaptureRunID || len(index.Dossiers) == 0 {
		r.Gaps = append(r.Gaps, "ISSUER_EVIDENCE_UNAVAILABLE")
	} else {
		for _, d := range index.Dossiers {
			r.EvidenceInputSHA256 = append(r.EvidenceInputSHA256, d.EvidenceInputSHA256)
			if d.CoverageState != "VERIFIED" || !d.RecommendationsAllowed {
				r.Gaps = append(r.Gaps, "ISSUER_EVIDENCE_NOT_DECISION_READY")
			}
		}
	}
	// These hypotheses are disclosed, not applied to unverified owner data.
	limits := proposal.ConservativeLimits()
	r.BindingLimits = append(r.BindingLimits,
		fmt.Sprintf("%d bps combined interim and terminal modeled NAV loss: UNCHECKED", limits.StressLossBPS),
		fmt.Sprintf("%d bps cash floor: UNCHECKED", limits.MinCashReserveBPS),
		fmt.Sprintf("%d bps corporate issue / %d bps legal issuer / %d bps group / %d bps sector: UNCHECKED", limits.MaxCorporateIssueBPS, limits.MaxLegalIssuerBPS, limits.MaxCorporateGroupBPS, limits.MaxCorporateSectorBPS),
		fmt.Sprintf("portfolio modified duration <= %d basis-point-years: UNCHECKED", limits.MaxWeightedDurationBPSYears),
		fmt.Sprintf("liquidation <= %d business days at <= %d bps turnover with data age <= %d days: UNCHECKED", limits.MaxExitDays, limits.MaxParticipationBPS, limits.MaxLiquidityAgeDays),
		fmt.Sprintf("%d bps fee per operation: UNCHECKED", limits.CommissionBPS),
		"multiple corporate credit groups require common-factor/guarantor review: UNAVAILABLE",
		"flow-adjusted high-water drawdown: UNAVAILABLE",
		"scenario engine "+scenario.EngineVersion+" / policy "+proposal.Version+": NOT RUN ON OWNER DATA",
	)
	r.Gaps = append(r.Gaps, "NO_VERIFIED_CONSOLIDATED_POSITION_VALUATION", "NO_REVIEWED_TAX_AND_EXIT_COST_MODEL", "NO_DATED_DEPOSIT_TERMS_OR_AGGREGATE_TAX_INPUTS", "NO_FLOW_ADJUSTED_NAV_HISTORY")
	r.Alternatives = append(r.Alternatives,
		ProposalAlternative{"NO_TRADE_HOLD", "BASELINE_UNPRICED", "Held-bond cash flows and exit values are not verified; no order is proposed.", nil},
		ProposalAlternative{"CASH", "UNPRICED", "No verified investable cash and reserve after pending orders.", nil},
		ProposalAlternative{"OFZ", "BLOCKED", "Quote, cash, horizon exit and portfolio scenario gates are not jointly verified.", nil},
		ProposalAlternative{"BANK_DEPOSIT", "UNPRICED", "Dated bank terms, aggregate bank exposure, insurance status and annual aggregate tax inputs are missing.", nil},
		ProposalAlternative{"SELL_OR_REPLACE", "BLOCKED", "Both legs, accrued interest, fees, tax uncertainty, slippage and lot-rounded policy require validation.", nil},
	)
	r.Gaps = sortedUnique(r.Gaps)
	sort.Strings(r.EvidenceInputSHA256)
	input, err := json.Marshal(struct {
		EngineVersion, CaptureRunID, CaptureInput, PortfolioInput, ScreenInput, Horizon string
		AsOf, PortfolioAnalysisAsOf                                                     time.Time
		Synthetic                                                                       bool
		Evidence, Limits, Diagnostics                                                   []string
	}{r.EngineVersion, r.CaptureRunID, r.CaptureInputSHA256, r.PortfolioInputSHA256, r.ScreenInputSHA256, r.Horizon, r.AsOf, r.PortfolioAnalysisAsOf, r.Synthetic, r.EvidenceInputSHA256, r.BindingLimits, r.DiagnosticCodes})
	if err != nil {
		return ProposalPreview{}, err
	}
	h := sha256.Sum256(input)
	r.InputSHA256 = hex.EncodeToString(h[:])
	result, err := json.Marshal(r)
	if err != nil {
		return ProposalPreview{}, err
	}
	h = sha256.Sum256(result)
	r.ResultSHA256 = hex.EncodeToString(h[:])
	return r, nil
}

func sortedUnique(items []string) []string {
	sort.Strings(items)
	out := items[:0]
	for _, item := range items {
		if len(out) == 0 || out[len(out)-1] != item {
			out = append(out, item)
		}
	}
	return out
}
