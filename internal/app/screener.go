package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/bond"
	"github.com/sigaziev/bond-screener/internal/analytics/screener"
	"github.com/sigaziev/bond-screener/internal/config"
	"github.com/sigaziev/bond-screener/internal/policy/ownerprofile"
	"github.com/sigaziev/bond-screener/internal/store"
)

type ScreenerService struct {
	Reader PortfolioReader
	Config config.Config
}

type ScreenerSnapshot struct {
	CaptureRunID           string              `json:"capture_run_id"`
	CaptureAsOf            time.Time           `json:"capture_as_of"`
	CaptureInputSHA256     string              `json:"capture_input_sha256"`
	CaptureConfigSHA256    string              `json:"capture_config_sha256"`
	FactSetSHA256          string              `json:"fact_set_sha256"`
	AnalysisInputSHA256    string              `json:"analysis_input_sha256"`
	ViewInputSHA256        string              `json:"view_input_sha256,omitempty"`
	EngineVersion          string              `json:"engine_version"`
	DecisionHorizon        string              `json:"decision_horizon"`
	CommissionBPS          int64               `json:"commission_bps"`
	EstimatedCouponTaxBPS  int64               `json:"estimated_coupon_tax_bps"`
	AssumptionState        string              `json:"assumption_state"`
	HistoricalAsOfOnly     bool                `json:"historical_as_of_only"`
	Synthetic              bool                `json:"synthetic"`
	CoverageState          string              `json:"coverage_state"`
	CoverageLimitations    []string            `json:"coverage_limitations"`
	InventoryCount         int                 `json:"inventory_count"`
	EligibleCount          int                 `json:"eligible_count"`
	RecommendationsAllowed bool                `json:"recommendations_allowed"`
	OwnerProfile           ownerprofile.Result `json:"owner_profile"`
	PortfolioRateRiskState string              `json:"portfolio_rate_risk_state"`
	Filters                screener.Filters    `json:"filters"`
	Rows                   []screener.Row      `json:"rows"`
}

type bookFact struct {
	Instrument string `json:"instrument_ref"`
	Currency   string `json:"currency"`
	LotSize    int64  `json:"lot_size"`
	BidPrice   string `json:"bid_price_kopecks"`
	BidDepth   string `json:"bid_depth_lots"`
	AskPrice   string `json:"ask_price_kopecks"`
	AskDepth   string `json:"ask_depth_lots"`
	Convention string `json:"quote_convention"`
	PriceUnit  string `json:"price_unit"`
	Consistent *bool  `json:"is_consistent"`
}

func parseBookSide(price, depth string, f store.Fact, convention, unit string) (*screener.Quote, error) {
	if price == "" || depth == "" {
		return nil, nil
	}
	p, err := strconv.ParseInt(price, 10, 64)
	if err != nil {
		return nil, err
	}
	d, err := strconv.ParseInt(depth, 10, 64)
	if err != nil {
		return nil, err
	}
	return &screener.Quote{PriceKopecks: p, DepthLots: d, Convention: convention, PriceUnit: unit, ObservedAt: f.ObservedAt, SourceFactID: f.ID}, nil
}

func (s ScreenerService) Screen(ctx context.Context, runID string, filters screener.Filters) (ScreenerSnapshot, error) {
	if s.Reader == nil {
		return ScreenerSnapshot{}, errors.New("screener reader unavailable")
	}
	portfolio := PortfolioService{Reader: s.Reader}
	capture, facts, _, hash, err := portfolio.load(ctx, runID)
	if err != nil {
		return ScreenerSnapshot{}, err
	}
	horizon, err := time.Parse("2006-01-02", s.Config.DecisionHorizon)
	if err != nil {
		return ScreenerSnapshot{}, err
	}
	snapshot := ScreenerSnapshot{CaptureRunID: capture.Cycle.RunID, CaptureAsOf: capture.Cycle.AsOf, CaptureInputSHA256: capture.InputSHA256, CaptureConfigSHA256: capture.ConfigSHA256, FactSetSHA256: hash, EngineVersion: screener.EngineVersion, DecisionHorizon: s.Config.DecisionHorizon, CommissionBPS: s.Config.CommissionBPS, EstimatedCouponTaxBPS: s.Config.EstimatedIncomeTaxBPS, AssumptionState: "CURRENT_CONFIG_RESCREEN_NOT_HISTORICAL_POLICY_REPLAY", HistoricalAsOfOnly: true, Synthetic: capture.Cycle.Mode == "mock", CoverageState: "UNKNOWN", CoverageLimitations: []string{"no complete live universe coverage has been verified"}, PortfolioRateRiskState: "UNAVAILABLE_UNRECONCILED", Filters: filters, Rows: []screener.Row{}, RecommendationsAllowed: false}
	profileAccounts := []ownerprofile.Account{}
	for _, f := range facts {
		if f.Kind != store.Account {
			continue
		}
		var raw struct {
			Type                  string `json:"type"`
			SameTaxPersonVerified bool   `json:"same_tax_person_verified"`
			HistoryComplete       bool   `json:"history_complete"`
			OpeningBasisVerified  bool   `json:"opening_basis_verified"`
		}
		if err := json.Unmarshal(f.Data, &raw); err != nil {
			return ScreenerSnapshot{}, errors.New("invalid owner account evidence")
		}
		profileAccounts = append(profileAccounts, ownerprofile.Account{Ref: f.EntityKey, Type: raw.Type, SameTaxPersonVerified: raw.SameTaxPersonVerified, HistoryComplete: raw.HistoryComplete, OpeningBasisVerified: raw.OpeningBasisVerified})
	}
	snapshot.OwnerProfile = ownerprofile.Assess(ownerprofile.Input{InvestorClass: ownerprofile.NonQualified, AccountType: ownerprofile.Ordinary, OneTaxPerson: true, Accounts: profileAccounts, Synthetic: snapshot.Synthetic})
	inputBytes, err := json.Marshal(struct {
		RunID, CaptureInputHash, FactHash, Engine, Horizon string
		AsOf                                               time.Time
		CommissionBPS, TaxBPS                              int64
		Filters                                            screener.Filters
		OwnerProfile                                       ownerprofile.Result
	}{capture.Cycle.RunID, capture.InputSHA256, hash, screener.EngineVersion, s.Config.DecisionHorizon, capture.Cycle.AsOf, s.Config.CommissionBPS, s.Config.EstimatedIncomeTaxBPS, filters, snapshot.OwnerProfile})
	if err != nil {
		return ScreenerSnapshot{}, err
	}
	inputHash := sha256.Sum256(inputBytes)
	snapshot.AnalysisInputSHA256 = hex.EncodeToString(inputHash[:])
	accounts := map[string]bool{}
	for _, f := range facts {
		if f.Kind == store.Account {
			accounts[f.EntityKey] = true
		}
	}
	byInstrument := map[string][]store.Fact{}
	calendar := []store.Fact{}
	isin := map[string]string{}
	isinOwner := map[string]string{}
	isinConflict := map[string]bool{}
	issuer := map[string]string{}
	issuerConflict := map[string]bool{}
	group := map[string]string{}
	groupConflict := map[string]bool{}
	metadata := map[string]struct {
		Currency, CouponType string
		Maturity             time.Time
	}{}
	books := map[string]store.Fact{}
	liquidity := map[string]store.Fact{}
	inventory := map[string]store.Fact{}
	var curve []screener.CurvePoint
	coverageCount := -1
	var coverageData []byte
	for _, f := range facts {
		switch f.Kind {
		case store.Calendar:
			calendar = append(calendar, f)
		case store.Identifier:
			if f.IdentifierType == "ISIN" {
				if old := isin[f.MappedInstrumentKey]; old != "" && old != f.IdentifierValue {
					isinConflict[f.MappedInstrumentKey] = true
				}
				if old := isinOwner[f.IdentifierValue]; old != "" && old != f.MappedInstrumentKey {
					isinConflict[old] = true
					isinConflict[f.MappedInstrumentKey] = true
				}
				isin[f.MappedInstrumentKey] = f.IdentifierValue
				isinOwner[f.IdentifierValue] = f.MappedInstrumentKey
				byInstrument[f.MappedInstrumentKey] = append(byInstrument[f.MappedInstrumentKey], f)
			}
		case store.Instrument:
			var raw struct {
				Instrument string `json:"instrument_ref"`
				Issuer     string `json:"issuer_ref"`
			}
			if json.Unmarshal(f.Data, &raw) == nil && raw.Instrument != "" {
				if old, ok := issuer[raw.Instrument]; ok && old != raw.Issuer {
					issuerConflict[raw.Instrument] = true
				}
				issuer[raw.Instrument] = raw.Issuer
			}
		case store.IssuerGroupMembership:
			var raw struct {
				Issuer string `json:"issuer_ref"`
				Group  string `json:"group_ref"`
			}
			if json.Unmarshal(f.Data, &raw) == nil && raw.Issuer != "" {
				if old, ok := group[raw.Issuer]; ok && old != raw.Group {
					groupConflict[raw.Issuer] = true
				}
				group[raw.Issuer] = raw.Group
			}
		case store.BondTerms:
			var raw struct {
				Instrument string `json:"instrument_ref"`
				Currency   string `json:"currency"`
				CouponType string `json:"coupon_type"`
				Maturity   string `json:"maturity_date"`
			}
			if json.Unmarshal(f.Data, &raw) == nil && raw.Instrument != "" {
				m, _ := time.Parse("2006-01-02", raw.Maturity)
				metadata[raw.Instrument] = struct {
					Currency, CouponType string
					Maturity             time.Time
				}{raw.Currency, raw.CouponType, m}
				byInstrument[raw.Instrument] = append(byInstrument[raw.Instrument], f)
			}
		case store.BondEvent, store.Price:
			var raw struct {
				Instrument string `json:"instrument_ref"`
			}
			if json.Unmarshal(f.Data, &raw) == nil && raw.Instrument != "" {
				byInstrument[raw.Instrument] = append(byInstrument[raw.Instrument], f)
			}
		case store.BondUniverse:
			var raw struct {
				Instrument string `json:"instrument_ref"`
			}
			if json.Unmarshal(f.Data, &raw) != nil || raw.Instrument == "" {
				return ScreenerSnapshot{}, errors.New("invalid bond universe fact")
			}
			if prior, ok := inventory[raw.Instrument]; ok && !bytes.Equal(prior.Data, f.Data) {
				return ScreenerSnapshot{}, errors.New("conflicting universe facts")
			}
			inventory[raw.Instrument] = f
		case store.OrderBook:
			var raw bookFact
			if json.Unmarshal(f.Data, &raw) != nil || raw.Instrument == "" {
				return ScreenerSnapshot{}, errors.New("invalid order book fact")
			}
			if prior, ok := books[raw.Instrument]; ok {
				if prior.ObservedAt.Equal(f.ObservedAt) && !bytes.Equal(prior.Data, f.Data) {
					return ScreenerSnapshot{}, errors.New("conflicting simultaneous order books")
				}
				if prior.ObservedAt.After(f.ObservedAt) {
					continue
				}
			}
			books[raw.Instrument] = f
		case store.Liquidity:
			var raw struct {
				Instrument string `json:"instrument_ref"`
			}
			if json.Unmarshal(f.Data, &raw) != nil || raw.Instrument == "" {
				return ScreenerSnapshot{}, errors.New("invalid liquidity fact")
			}
			if prior, ok := liquidity[raw.Instrument]; ok && prior.ObservedAt.Equal(f.ObservedAt) && !bytes.Equal(prior.Data, f.Data) {
				return ScreenerSnapshot{}, errors.New("conflicting simultaneous liquidity facts")
			}
			if prior, ok := liquidity[raw.Instrument]; !ok || !prior.ObservedAt.After(f.ObservedAt) {
				liquidity[raw.Instrument] = f
			}
		case store.BenchmarkCurve:
			var raw struct {
				CurveRef  string `json:"curve_ref"`
				TenorDays int64  `json:"tenor_days"`
				YieldBPS  int64  `json:"yield_bps"`
			}
			if json.Unmarshal(f.Data, &raw) != nil {
				return ScreenerSnapshot{}, errors.New("invalid curve fact")
			}
			curve = append(curve, screener.CurvePoint{CurveRef: raw.CurveRef, Version: f.Version, TenorDays: raw.TenorDays, YieldBPS: raw.YieldBPS, PublishedAt: f.PublishedAt, ObservedAt: f.ObservedAt, SourceFactID: f.ID})
		case store.SourceCoverage:
			var raw struct {
				Scope       string   `json:"scope"`
				State       string   `json:"coverage_state"`
				Count       int      `json:"accessible_count"`
				Limitations []string `json:"source_limitations"`
			}
			if json.Unmarshal(f.Data, &raw) != nil {
				return ScreenerSnapshot{}, errors.New("invalid source coverage fact")
			}
			if raw.Scope == "MOEX_BONDS" {
				if coverageData != nil && !bytes.Equal(coverageData, f.Data) {
					return ScreenerSnapshot{}, errors.New("conflicting universe coverage facts")
				}
				coverageData = append([]byte(nil), f.Data...)
				snapshot.CoverageState = raw.State
				snapshot.CoverageLimitations = raw.Limitations
				if raw.Count < 0 {
					return ScreenerSnapshot{}, errors.New("invalid inventory count")
				}
				coverageCount = raw.Count
			}
		}
	}
	if len(inventory) == 0 {
		if coverageCount > 0 {
			snapshot.CoverageState = "CONFLICT"
			snapshot.CoverageLimitations = append(snapshot.CoverageLimitations, "coverage count differs from pinned inventory")
		}
		return snapshot, nil
	}
	coverageMismatch := coverageCount >= 0 && coverageCount != len(inventory)
	if coverageMismatch {
		snapshot.CoverageState = "CONFLICT"
		snapshot.CoverageLimitations = append(snapshot.CoverageLimitations, "coverage count differs from pinned inventory")
	}
	refs := make([]string, 0, len(inventory))
	for ref := range inventory {
		refs = append(refs, ref)
	}
	slices.Sort(refs)
	candidates := make([]screener.Candidate, 0, len(refs))
	for _, ref := range refs {
		f := inventory[ref]
		var raw struct {
			Instrument    string   `json:"instrument_ref"`
			Accessible    []string `json:"accessible_account_refs"`
			Qualification string   `json:"required_qualification"`
			TradingStatus string   `json:"trading_status"`
			Venue         string   `json:"venue"`
			BuyAvailable  *bool    `json:"buy_available"`
			SellAvailable *bool    `json:"sell_available"`
			RequiredTests []string `json:"required_tests"`
		}
		if err := json.Unmarshal(f.Data, &raw); err != nil {
			return ScreenerSnapshot{}, err
		}
		m := metadata[ref]
		c := screener.Candidate{InstrumentRef: ref, ISIN: isin[ref], Currency: m.Currency, CouponType: m.CouponType, Maturity: m.Maturity, GroupRef: group[issuer[ref]], QualifiedOnly: raw.Qualification == "QUALIFIED", RequiredTests: raw.RequiredTests, Trading: raw.TradingStatus == "TRADING" && raw.Venue == "MOEX", BuyAvailable: raw.BuyAvailable, SellAvailable: raw.SellAvailable}
		if isinConflict[ref] {
			c.BaseReasons = append(c.BaseReasons, screener.IdentifierConflict)
		}
		if issuerConflict[ref] || groupConflict[issuer[ref]] {
			c.BaseReasons = append(c.BaseReasons, screener.MappingConflict)
			c.GroupRef = ""
		}
		if coverageMismatch {
			c.BaseReasons = append(c.BaseReasons, screener.CoverageConflict)
		}
		if coverageCount < 0 {
			c.BaseReasons = append(c.BaseReasons, screener.CoverageUnverified)
		}
		for _, a := range raw.Accessible {
			if accounts[a] {
				c.Accessible = true
				break
			}
		}
		if raw.Qualification != "NONE" && raw.Qualification != "QUALIFIED" {
			c.BaseReasons = append(c.BaseReasons, screener.QualifiedUnknown)
		}
		if c.ISIN == "" {
			c.BaseReasons = append(c.BaseReasons, screener.UnsupportedAnalytics)
		} else {
			bondFacts := append(slices.Clone(byInstrument[ref]), calendar...)
			result, e := analyzeBondInCapture(capture, bondFacts, hash, c.ISIN)
			if e != nil {
				return ScreenerSnapshot{}, e
			}
			if result.State == "OK" {
				c.Analysis = result.Analysis
			} else {
				c.AnalyticsReason = result.Reason
				if result.ReasonCode == bond.Thirty360UnverifiedCode {
					c.BaseReasons = append(c.BaseReasons, screener.Thirty360Unverified)
				}
			}
		}
		if book, ok := books[ref]; ok {
			var b bookFact
			if err := json.Unmarshal(book.Data, &b); err != nil {
				return ScreenerSnapshot{}, err
			}
			c.LotSize = b.LotSize
			if b.Currency != c.Currency {
				c.BaseReasons = append(c.BaseReasons, screener.QuoteCurrencyMismatch)
			}
			if b.Consistent == nil || !*b.Consistent {
				c.BaseReasons = append(c.BaseReasons, screener.OrderBookInconsistent)
			}
			c.Ask, err = parseBookSide(b.AskPrice, b.AskDepth, book, b.Convention, b.PriceUnit)
			if err != nil {
				return ScreenerSnapshot{}, fmt.Errorf("invalid ask order book: %w", err)
			}
			c.Bid, err = parseBookSide(b.BidPrice, b.BidDepth, book, b.Convention, b.PriceUnit)
			if err != nil {
				return ScreenerSnapshot{}, fmt.Errorf("invalid bid order book: %w", err)
			}
		}
		if lf, ok := liquidity[ref]; ok {
			var l struct {
				WindowDays    int    `json:"window_days"`
				TradedDays    int    `json:"traded_days"`
				ZeroTradeDays int    `json:"zero_trade_days"`
				Turnover      string `json:"turnover_lots"`
				Through       string `json:"observed_through"`
			}
			if err := json.Unmarshal(lf.Data, &l); err != nil {
				return ScreenerSnapshot{}, err
			}
			turnover, e1 := strconv.ParseInt(l.Turnover, 10, 64)
			through, e2 := time.Parse("2006-01-02", l.Through)
			if e1 != nil || e2 != nil {
				c.BaseReasons = append(c.BaseReasons, screener.LiquidityMissing)
			} else {
				c.Liquidity = &screener.Liquidity{WindowDays: l.WindowDays, TradedDays: l.TradedDays, ZeroTradeDays: l.ZeroTradeDays, TurnoverLots: turnover, Through: through, SourceFactID: lf.ID}
			}
		}
		candidates = append(candidates, c)
	}
	rows, err := screener.Evaluate(screener.Input{AsOf: capture.Cycle.AsOf, Horizon: horizon, CommissionBPS: s.Config.CommissionBPS, IncomeTaxBPS: s.Config.EstimatedIncomeTaxBPS, Filters: filters, Candidates: candidates, Curve: curve, PortfolioReconciled: false, InvestorClass: snapshot.OwnerProfile.InvestorClass})
	if err != nil {
		return ScreenerSnapshot{}, err
	}
	snapshot.InventoryCount = len(rows)
	snapshot.Rows = rows
	for _, r := range rows {
		if r.Eligible {
			snapshot.EligibleCount++
		}
	}
	return snapshot, nil
}
