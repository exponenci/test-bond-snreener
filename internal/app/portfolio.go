package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/bond"
	"github.com/sigaziev/bond-screener/internal/ledger"
	"github.com/sigaziev/bond-screener/internal/store"
)

const PortfolioEngineVersion = "m2-portfolio-v1"

const BondAnalysisEngineVersion = "m3c-bond-analysis-v1"

type PortfolioReader interface {
	LatestStatus(context.Context) (store.CycleStatus, error)
	Capture(context.Context, string) (store.CaptureRecord, error)
	Replay(context.Context, string) ([]store.Fact, error)
	Progress(context.Context, string) ([]store.SourceProgress, error)
}

type PortfolioService struct{ Reader PortfolioReader }

type PortfolioSnapshot struct {
	CaptureRunID           string        `json:"capture_run_id"`
	CaptureAsOf            time.Time     `json:"capture_as_of"`
	AnalysisAsOf           time.Time     `json:"analysis_as_of"`
	CaptureInputSHA256     string        `json:"capture_input_sha256"`
	FactSetSHA256          string        `json:"fact_set_sha256"`
	AnalysisInputSHA256    string        `json:"analysis_input_sha256"`
	StatementSHA256        string        `json:"statement_sha256,omitempty"`
	OpeningSHA256          string        `json:"opening_sha256,omitempty"`
	ReportRetrievedAt      *time.Time    `json:"report_retrieved_at,omitempty"`
	ImportPreview          bool          `json:"import_preview"`
	HistoricalReplay       bool          `json:"historical_replay"`
	FreshnessWarning       string        `json:"freshness_warning,omitempty"`
	EngineVersion          string        `json:"engine_version"`
	Synthetic              bool          `json:"synthetic"`
	RecommendationsAllowed bool          `json:"recommendations_allowed"`
	Report                 ledger.Report `json:"report"`
}

type BondResult struct {
	CaptureRunID    string         `json:"capture_run_id"`
	FactSetSHA256   string         `json:"fact_set_sha256"`
	EngineVersion   string         `json:"engine_version"`
	DerivationState string         `json:"derivation_state"`
	ISIN            string         `json:"isin"`
	TradeDate       time.Time      `json:"trade_date,omitempty"`
	State           string         `json:"state"`
	ReasonCode      string         `json:"reason_code,omitempty"`
	Reason          string         `json:"reason,omitempty"`
	Analysis        *bond.Analysis `json:"analysis,omitempty"`
}

func (s PortfolioService) load(ctx context.Context, runID string) (store.CaptureRecord, []store.Fact, []store.SourceProgress, string, error) {
	if s.Reader == nil {
		return store.CaptureRecord{}, nil, nil, "", errors.New("portfolio reader unavailable")
	}
	if runID == "" {
		status, err := s.Reader.LatestStatus(ctx)
		if err != nil {
			return store.CaptureRecord{}, nil, nil, "", err
		}
		if status.LastComplete == nil {
			return store.CaptureRecord{}, nil, nil, "", errors.New("no completed capture")
		}
		runID = status.LastComplete.RunID
	}
	capture, err := s.Reader.Capture(ctx, runID)
	if err != nil {
		return store.CaptureRecord{}, nil, nil, "", err
	}
	facts, err := s.Reader.Replay(ctx, runID)
	if err != nil {
		return store.CaptureRecord{}, nil, nil, "", err
	}
	progress, err := s.Reader.Progress(ctx, runID)
	if err != nil {
		return store.CaptureRecord{}, nil, nil, "", err
	}
	ids := make([]string, 0, len(facts))
	visible := facts[:0]
	for _, f := range facts {
		if f.PublishedAt.After(capture.Cycle.AsOf) || f.ObservedAt.After(capture.Cycle.AsOf) || f.RetrievedAt.After(capture.Cycle.AsOf) || f.EffectiveFrom.After(capture.Cycle.AsOf) || f.EffectiveTo != nil && !f.EffectiveTo.After(capture.Cycle.AsOf) {
			continue
		}
		visible = append(visible, f)
		ids = append(ids, f.ID)
	}
	sort.Strings(ids)
	h := sha256.New()
	for _, id := range ids {
		_, _ = h.Write([]byte(id))
		_, _ = h.Write([]byte{0})
	}
	return capture, visible, progress, hex.EncodeToString(h.Sum(nil)), nil
}

func parseKopecks(s string) (int64, error) {
	if s == "" {
		return 0, errors.New("missing amount")
	}
	return strconv.ParseInt(s, 10, 64)
}
func parseDate(s string) (time.Time, error) { return time.Parse("2006-01-02", s) }

func (s PortfolioService) Summary(ctx context.Context, runID string) (PortfolioSnapshot, error) {
	return s.summary(ctx, runID, nil, nil, time.Time{})
}

// SummaryWithReports previews synthetic statement imports without storing sensitive files.
func (s PortfolioService) SummaryWithReports(ctx context.Context, runID string, statementCSV, openingCSV []byte, retrievedAt time.Time) (PortfolioSnapshot, error) {
	if len(statementCSV) == 0 || len(openingCSV) == 0 || retrievedAt.IsZero() {
		return PortfolioSnapshot{}, errors.New("both statement and opening CSV are required")
	}
	return s.summary(ctx, runID, statementCSV, openingCSV, retrievedAt)
}

func (s PortfolioService) summary(ctx context.Context, runID string, statementCSV, openingCSV []byte, retrievedAt time.Time) (PortfolioSnapshot, error) {
	capture, facts, progress, hash, err := s.load(ctx, runID)
	if err != nil {
		return PortfolioSnapshot{}, err
	}
	if len(statementCSV) > 0 && capture.Cycle.Mode != "mock" {
		return PortfolioSnapshot{}, errors.New("report preview is limited to synthetic captures")
	}
	accounts := map[string]*ledger.AccountInput{}
	for _, f := range facts {
		if f.Kind != store.Account {
			continue
		}
		var data struct {
			AccountRef string `json:"account_ref"`
		}
		if err := json.Unmarshal(f.Data, &data); err != nil || data.AccountRef == "" || data.AccountRef != f.EntityKey {
			return PortfolioSnapshot{}, errors.New("invalid account fact")
		}
		accounts[data.AccountRef] = &ledger.AccountInput{Ref: data.AccountRef, SnapshotSource: f.ID}
	}
	for _, p := range progress {
		a := accounts[p.AccountRef]
		if a == nil || !p.Complete {
			continue
		}
		switch p.Source {
		case "positions":
			if a.BrokerPositions == nil {
				a.BrokerPositions = []ledger.BrokerPosition{}
			}
		case "pending_orders":
			if a.PendingOrders == nil {
				a.PendingOrders = []ledger.PendingOrder{}
			}
		}
	}
	var operations []ledger.Operation
	cashObserved := map[string]time.Time{}
	for _, f := range facts {
		a := accounts[f.AccountRef]
		if a == nil {
			continue
		}
		switch f.Kind {
		case store.Cash:
			var data struct {
				Currency string `json:"currency"`
				Amount   string `json:"amount_kopecks"`
			}
			if err := json.Unmarshal(f.Data, &data); err != nil || data.Currency != "RUB" {
				return PortfolioSnapshot{}, errors.New("invalid cash fact")
			}
			n, err := parseKopecks(data.Amount)
			if err != nil {
				return PortfolioSnapshot{}, err
			}
			if prior, ok := cashObserved[f.AccountRef]; ok {
				if f.ObservedAt.Before(prior) {
					continue
				}
				if f.ObservedAt.Equal(prior) && a.BrokerCash != nil && *a.BrokerCash != n {
					return PortfolioSnapshot{}, errors.New("conflicting simultaneous cash snapshots")
				}
			}
			cashObserved[f.AccountRef] = f.ObservedAt
			a.BrokerCash = &n
		case store.Position:
			var data struct {
				Instrument string `json:"instrument_ref"`
				Units      string `json:"quantity_lots"`
				Blocked    string `json:"blocked_lots"`
			}
			if err := json.Unmarshal(f.Data, &data); err != nil || data.Instrument == "" {
				return PortfolioSnapshot{}, errors.New("invalid position fact")
			}
			units, err := parseKopecks(data.Units)
			if err != nil {
				return PortfolioSnapshot{}, err
			}
			blocked, err := parseKopecks(data.Blocked)
			if err != nil {
				return PortfolioSnapshot{}, err
			}
			a.BrokerPositions = append(a.BrokerPositions, ledger.BrokerPosition{InstrumentRef: data.Instrument, Units: units, BlockedUnits: blocked})
		case store.PendingOrder:
			var data struct {
				OrderRef   string `json:"order_ref"`
				Instrument string `json:"instrument_ref"`
				Side       string `json:"side"`
				Remaining  string `json:"remaining_lots"`
			}
			if err := json.Unmarshal(f.Data, &data); err != nil {
				return PortfolioSnapshot{}, err
			}
			remaining, err := parseKopecks(data.Remaining)
			if err != nil {
				return PortfolioSnapshot{}, err
			}
			a.PendingOrders = append(a.PendingOrders, ledger.PendingOrder{OrderRef: data.OrderRef, InstrumentRef: data.Instrument, Side: ledger.Kind(data.Side), Remaining: remaining})
		case store.Operation:
			var data struct {
				EventRef    string `json:"event_ref"`
				Kind        string `json:"kind"`
				Instrument  string `json:"instrument_ref"`
				Lots        string `json:"lots"`
				Cash        string `json:"cash_kopecks"`
				Currency    string `json:"currency"`
				TransferRef string `json:"transfer_ref"`
				Principal   string `json:"principal_per_unit_kopecks"`
				Supersedes  string `json:"supersedes"`
			}
			if err := json.Unmarshal(f.Data, &data); err != nil {
				return PortfolioSnapshot{}, err
			}
			cash, err := parseKopecks(data.Cash)
			if err != nil {
				return PortfolioSnapshot{}, err
			}
			var units, principal int64
			if data.Lots != "" {
				units, err = parseKopecks(data.Lots)
				if err != nil {
					return PortfolioSnapshot{}, err
				}
			}
			if data.Principal != "" {
				principal, err = parseKopecks(data.Principal)
				if err != nil {
					return PortfolioSnapshot{}, err
				}
			}
			version, err := strconv.Atoi(f.Version)
			if err != nil {
				return PortfolioSnapshot{}, err
			}
			operations = append(operations, ledger.Operation{AccountRef: f.AccountRef, EventRef: data.EventRef, Version: version, Supersedes: data.Supersedes, Kind: ledger.Kind(data.Kind), InstrumentRef: data.Instrument, Units: units, CashKopecks: cash, PrincipalPerUnitKopecks: principal, Currency: data.Currency, EffectiveAt: f.EffectiveFrom, PublishedAt: f.PublishedAt, RetrievedAt: f.RetrievedAt, Source: f.Provider, RawSHA256: f.ID, TransferRef: data.TransferRef})
		}
	}
	refs := make([]string, 0, len(accounts))
	for ref := range accounts {
		refs = append(refs, ref)
	}
	sort.Strings(refs)
	statementHash, openingHash := "", ""
	if len(statementCSV) > 0 {
		imported, sha, err := ledger.ImportReportCSV(bytes.NewReader(statementCSV), retrievedAt)
		if err != nil {
			return PortfolioSnapshot{}, err
		}
		operations = append(operations, imported...)
		statementHash = sha
		openings, sha, err := ledger.ImportOpeningCSV(bytes.NewReader(openingCSV), retrievedAt)
		if err != nil {
			return PortfolioSnapshot{}, err
		}
		openingHash = sha
		for _, opening := range openings {
			a := accounts[opening.AccountRef]
			if a == nil {
				return PortfolioSnapshot{}, errors.New("opening report refers to unknown account")
			}
			copy := opening.Opening
			a.Opening = &copy
		}
	}
	analysisAsOf := capture.Cycle.AsOf
	if !retrievedAt.IsZero() && retrievedAt.After(analysisAsOf) {
		analysisAsOf = retrievedAt
	}
	in := ledger.Input{AsOf: analysisAsOf, Operations: operations}
	for _, ref := range refs {
		in.Accounts = append(in.Accounts, *accounts[ref])
	}
	report, err := ledger.Build(in)
	if err != nil {
		return PortfolioSnapshot{}, err
	}
	inputHash := sha256.Sum256([]byte(hash + "\x00" + statementHash + "\x00" + openingHash + "\x00" + analysisAsOf.UTC().Format(time.RFC3339Nano) + "\x00" + PortfolioEngineVersion))
	warning := ""
	historical := len(statementCSV) == 0 || !retrievedAt.After(capture.Cycle.AsOf)
	if !historical {
		warning = "owner report was retrieved after the capture; this is an analysis at report retrieval time using older broker and market snapshots, not a historical replay"
	}
	var reportRetrievedAt *time.Time
	if len(statementCSV) > 0 {
		at := retrievedAt.UTC()
		reportRetrievedAt = &at
	}
	return PortfolioSnapshot{CaptureRunID: capture.Cycle.RunID, CaptureAsOf: capture.Cycle.AsOf, AnalysisAsOf: analysisAsOf, CaptureInputSHA256: capture.InputSHA256, FactSetSHA256: hash, AnalysisInputSHA256: hex.EncodeToString(inputHash[:]), StatementSHA256: statementHash, OpeningSHA256: openingHash, ReportRetrievedAt: reportRetrievedAt, ImportPreview: len(statementCSV) > 0, HistoricalReplay: historical, FreshnessWarning: warning, EngineVersion: PortfolioEngineVersion, Synthetic: capture.Cycle.Mode == "mock", RecommendationsAllowed: false, Report: report}, nil
}

func (s PortfolioService) AnalyzeBond(ctx context.Context, runID, isin string) (BondResult, error) {
	if isin == "" {
		return BondResult{}, errors.New("ISIN required")
	}
	capture, facts, _, hash, err := s.load(ctx, runID)
	if err != nil {
		return BondResult{}, err
	}
	return analyzeBondInCapture(capture, facts, hash, isin)
}

func analyzeBondInCapture(capture store.CaptureRecord, facts []store.Fact, hash, isin string) (BondResult, error) {
	result := BondResult{CaptureRunID: capture.Cycle.RunID, FactSetSHA256: hash, EngineVersion: BondAnalysisEngineVersion, DerivationState: "CURRENT_ENGINE_CAPTURE_RECALCULATION_NOT_ARCHIVED", ISIN: isin, State: "UNSUPPORTED"}
	var instrument string
	for _, f := range facts {
		if f.Kind == store.Identifier && strings.EqualFold(f.IdentifierType, "ISIN") && f.IdentifierValue == isin {
			if instrument != "" && instrument != f.MappedInstrumentKey {
				result.Reason = "ambiguous ISIN mapping"
				return result, nil
			}
			instrument = f.MappedInstrumentKey
		}
	}
	if instrument == "" {
		result.Reason = "ISIN absent from pinned capture"
		return result, nil
	}
	var terms *bond.Terms
	var quote *bond.Quote
	var settlementLag *int
	var termsPayload []byte
	for _, f := range facts {
		switch f.Kind {
		case store.BondTerms:
			var data struct {
				Instrument         string   `json:"instrument_ref"`
				Face               string   `json:"face_kopecks"`
				Currency           string   `json:"currency"`
				CouponType         string   `json:"coupon_type"`
				Rate               string   `json:"coupon_rate_bps"`
				Issue              string   `json:"issue_date"`
				Maturity           string   `json:"maturity_date"`
				CouponDates        []string `json:"coupon_dates"`
				DayCount           string   `json:"day_count"`
				BusinessConvention string   `json:"business_day_convention"`
				ExCouponDays       *int     `json:"ex_coupon_business_days"`
				SettlementLag      *int     `json:"settlement_lag_business_days"`
			}
			if err := json.Unmarshal(f.Data, &data); err != nil || data.Instrument != instrument {
				continue
			}
			if terms != nil {
				if !bytes.Equal(termsPayload, f.Data) {
					result.Reason = "conflicting bond terms in pinned capture"
					return result, nil
				}
				continue
			}
			if data.CouponType != "FIXED" {
				result.Reason = "unsupported coupon type"
				return result, nil
			}
			face, e1 := parseKopecks(data.Face)
			rate, e2 := parseKopecks(data.Rate)
			issue, e3 := parseDate(data.Issue)
			maturity, e4 := parseDate(data.Maturity)
			if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
				result.Reason = "fixed-rate terms incomplete"
				return result, nil
			}
			if data.ExCouponDays == nil {
				result.Reason = "sourced ex-coupon convention unavailable"
				return result, nil
			}
			t := bond.Terms{InstrumentRef: instrument, Currency: data.Currency, FaceKopecks: face, CouponRateBPS: rate, IssueDate: issue, MaturityDate: maturity, DayCount: bond.DayCount(data.DayCount), BusinessDayConvention: bond.BusinessDayConvention(data.BusinessConvention), ExCouponBusinessDays: *data.ExCouponDays, Version: f.Version}
			for _, raw := range data.CouponDates {
				d, err := parseDate(raw)
				if err != nil {
					result.Reason = "invalid coupon date"
					return result, nil
				}
				t.CouponDates = append(t.CouponDates, d)
			}
			terms = &t
			settlementLag = data.SettlementLag
			termsPayload = append([]byte(nil), f.Data...)
		case store.Price:
			var data struct {
				Instrument string `json:"instrument_ref"`
				Side       string `json:"side"`
				Price      string `json:"price_kopecks"`
				CleanDirty string `json:"clean_dirty"`
			}
			if err := json.Unmarshal(f.Data, &data); err != nil || data.Instrument != instrument || data.Side != "ASK" {
				continue
			}
			price, err := parseKopecks(data.Price)
			if err != nil {
				continue
			}
			if quote != nil {
				if f.ObservedAt.Before(quote.AsOf) {
					continue
				}
				if f.ObservedAt.Equal(quote.AsOf) {
					if quote.PriceKopecks != price || quote.Convention != data.CleanDirty {
						result.Reason = "conflicting simultaneous ask quotes"
						return result, nil
					}
					continue
				}
			}
			q := bond.Quote{Side: data.Side, Convention: data.CleanDirty, PriceKopecks: price, AsOf: f.ObservedAt, Source: f.ID}
			quote = &q
		}
	}
	if terms == nil {
		result.Reason = "terms or quote unavailable"
		return result, nil
	}
	if terms.DayCount == bond.Thirty360 {
		result.ReasonCode = bond.Thirty360UnverifiedCode
		result.Reason = bond.ErrUnverifiedThirty360.Error()
		return result, nil
	}
	if quote == nil {
		result.Reason = "terms or quote unavailable"
		return result, nil
	}
	if quote.Convention != "CLEAN" && quote.Convention != "DIRTY" {
		result.Reason = "unknown clean/dirty quote convention"
		return result, nil
	}
	if quote.AsOf.After(capture.Cycle.AsOf) || capture.Cycle.AsOf.Sub(quote.AsOf) > 24*time.Hour {
		result.Reason = "ask quote is stale or later than capture"
		return result, nil
	}
	eventPayloads := map[string][]byte{}
	calendarDays := map[string]bool{}
	calendarVersions := map[string]bool{}
	observedCoupons := map[string]int64{}
	for _, f := range facts {
		switch f.Kind {
		case store.BondEvent:
			var data struct {
				Instrument        string `json:"instrument_ref"`
				ID                string `json:"event_ref"`
				Component         string `json:"component"`
				Date              string `json:"payment_date"`
				Amount            string `json:"amount_kopecks"`
				OfferKind         string `json:"offer_kind"`
				RedeemedPrincipal string `json:"redeemed_principal_kopecks"`
			}
			if err := json.Unmarshal(f.Data, &data); err != nil || data.Instrument != instrument {
				continue
			}
			if prior, ok := eventPayloads[data.ID]; ok {
				if !bytes.Equal(prior, f.Data) {
					result.Reason = "conflicting bond event in pinned capture"
					return result, nil
				}
				continue
			}
			eventPayloads[data.ID] = append([]byte(nil), f.Data...)
			d, err := parseDate(data.Date)
			if err != nil {
				result.Reason = "invalid event date"
				return result, nil
			}
			amount, err := parseKopecks(data.Amount)
			if err != nil {
				result.Reason = "invalid event amount"
				return result, nil
			}
			switch data.Component {
			case "PRINCIPAL":
				terms.PrincipalPayments = append(terms.PrincipalPayments, bond.PrincipalPayment{ID: data.ID, Date: d, AmountKopecks: amount})
			case "OFFER_REDEMPTION":
				var redeemed int64
				if data.RedeemedPrincipal != "" {
					redeemed, err = parseKopecks(data.RedeemedPrincipal)
					if err != nil {
						result.Reason = "invalid redeemed principal"
						return result, nil
					}
				}
				terms.Offers = append(terms.Offers, bond.Offer{ID: data.ID, Date: d, Kind: data.OfferKind, RedeemedPrincipalKopecks: redeemed, RedemptionKopecks: amount})
			case "COUPON":
				if amount < 0 || observedCoupons[data.Date] > math.MaxInt64-amount {
					result.Reason = "invalid coupon amount"
					return result, nil
				}
				observedCoupons[data.Date] += amount
			default:
				result.Reason = "unsupported bond event component"
				return result, nil
			}
		case store.Calendar:
			var data struct {
				Date     string `json:"date"`
				Business bool   `json:"business_day"`
			}
			if err := json.Unmarshal(f.Data, &data); err != nil {
				continue
			}
			if old, ok := calendarDays[data.Date]; ok && old != data.Business {
				result.Reason = "conflicting trading calendar facts"
				return result, nil
			}
			calendarDays[data.Date] = data.Business
			calendarVersions[f.Version] = true
		}
	}
	versions := make([]string, 0, len(calendarVersions))
	for version := range calendarVersions {
		versions = append(versions, version)
	}
	sort.Strings(versions)
	terms.Calendar = bond.Calendar{Version: strings.Join(versions, ","), Days: calendarDays}
	marketLocation, err := time.LoadLocation("Europe/Moscow")
	if err != nil {
		return BondResult{}, err
	}
	marketDate := capture.Cycle.AsOf.In(marketLocation)
	tradeDate := time.Date(marketDate.Year(), marketDate.Month(), marketDate.Day(), 0, 0, 0, 0, time.UTC)
	result.TradeDate = tradeDate
	if settlementLag == nil {
		result.Reason = "sourced settlement lag unavailable; executable yield cannot be calculated"
		return result, nil
	}
	settlement, err := terms.Calendar.SettlementDate(tradeDate, *settlementLag)
	if err != nil {
		result.Reason = fmt.Sprintf("settlement date unavailable: %v", err)
		return result, nil
	}
	a, err := bond.Analyze(*terms, *quote, settlement)
	if err != nil {
		result.Reason = fmt.Sprintf("bond analysis unavailable: %v", err)
		return result, nil
	}
	if len(observedCoupons) > 0 {
		calculated := map[string]int64{}
		for _, flow := range a.CashFlows {
			if flow.Component == "COUPON" {
				calculated[flow.ContractDate.Format("2006-01-02")] += flow.AmountKopecks
			}
		}
		for day, amount := range observedCoupons {
			if calculated[day] != amount {
				result.Reason = "provider coupon schedule disagrees with calculated coupon"
				return result, nil
			}
		}
	}
	result.State = "OK"
	result.Analysis = &a
	return result, nil
}
