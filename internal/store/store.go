package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"
)

type FactKind string

const (
	Instrument            FactKind = "instrument"
	Identifier            FactKind = "identifier"
	BondTerms             FactKind = "bond_terms"
	BondEvent             FactKind = "bond_event"
	Issuer                FactKind = "issuer"
	RiskGroup             FactKind = "risk_group"
	IssuerGroupMembership FactKind = "issuer_group_membership"
	Guarantor             FactKind = "guarantor"
	Price                 FactKind = "price"
	Calendar              FactKind = "calendar"
	Account               FactKind = "account"
	Cash                  FactKind = "cash"
	Operation             FactKind = "operation"
	Position              FactKind = "position"
	PendingOrder          FactKind = "pending_order"
	BondUniverse          FactKind = "bond_universe"
	OrderBook             FactKind = "order_book"
	Liquidity             FactKind = "liquidity"
	BenchmarkCurve        FactKind = "benchmark_curve"
	SourceCoverage        FactKind = "source_coverage"
)

var validKinds = map[FactKind]bool{
	Instrument: true, Identifier: true, BondTerms: true, BondEvent: true,
	Issuer: true, RiskGroup: true, IssuerGroupMembership: true, Guarantor: true,
	Price: true, Calendar: true, Account: true, Cash: true, Operation: true, Position: true,
	PendingOrder: true,
	BondUniverse: true, OrderBook: true, Liquidity: true, BenchmarkCurve: true, SourceCoverage: true,
}

type SourceSpec struct {
	Name       string
	Provider   string
	AccountRef string
	Required   bool
}

type Manifest struct {
	RunID         string
	AsOf          time.Time
	StartedAt     time.Time
	Mode          string
	InputSnapshot []byte
	InputSHA256   string
	EngineVersion string
	ConfigSHA256  string
	Sources       []SourceSpec
}

type Page struct {
	ID, RunID, Source, AccountRef  string
	Provider                       string
	RequestKey, Cursor, NextCursor string
	SchemaVersion                  string
	Data                           []byte
	ObservedAt, PublishedAt        *time.Time
	RetrievedAt                    time.Time
	Done                           bool
}

type Fact struct {
	ID                  string
	Kind                FactKind
	EntityKey           string
	IdentifierType      string
	IdentifierValue     string
	MappedInstrumentKey string
	Version             string
	EffectiveFrom       time.Time
	EffectiveTo         *time.Time
	ObservedAt          time.Time
	PublishedAt         time.Time
	RetrievedAt         time.Time
	Data                []byte
	Source              string
	Provider            string
	AccountRef          string
	PageID              string
	RunID               string
}

type SourceProgress struct {
	Source, Provider, AccountRef, NextCursor string
	Required, Complete                       bool
	PageCount                                int64
}

type CycleSummary struct {
	RunID                  string     `json:"run_id"`
	Mode                   string     `json:"mode"`
	State                  string     `json:"state"`
	FailureCode            string     `json:"failure_code,omitempty"`
	AsOf                   time.Time  `json:"as_of"`
	StartedAt              time.Time  `json:"started_at"`
	CompletedAt            *time.Time `json:"completed_at,omitempty"`
	RecommendationsAllowed bool       `json:"recommendations_allowed"`
	DecisionReady          bool       `json:"decision_ready"`
}

type CaptureRecord struct {
	Cycle         CycleSummary
	InputSHA256   string
	EngineVersion string
	ConfigSHA256  string
}

type PortfolioAnalysisRecord struct {
	CaptureRunID  string
	AnalysisAsOf  time.Time
	EngineVersion string
	FactSetSHA256 string
	InputSHA256   string
	ResultJSON    []byte
	Synthetic     bool
}

type CycleStatus struct {
	Latest              CycleSummary  `json:"latest"`
	LastComplete        *CycleSummary `json:"last_complete,omitempty"`
	LatestFailure       *CycleSummary `json:"latest_failure,omitempty"`
	SourceCount         int           `json:"source_count"`
	CompleteSourceCount int           `json:"complete_source_count"`
	LastCompleteStale   bool          `json:"last_complete_stale"`
}

type Failure struct {
	Code, Reason string
	At           time.Time
}

type Store struct{ DB *sql.DB }

func New(db *sql.DB) *Store { return &Store{DB: db} }

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func validHash(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil && s == string(bytes.ToLower([]byte(s)))
}

func (s *Store) StartCycle(ctx context.Context, m Manifest) error {
	if m.Mode != "mock" || m.RunID == "" || m.EngineVersion == "" || m.AsOf.IsZero() || m.StartedAt.IsZero() || !json.Valid(m.InputSnapshot) ||
		!validHash(m.InputSHA256) || !validHash(m.ConfigSHA256) || digest(m.InputSnapshot) != m.InputSHA256 || len(m.Sources) == 0 {
		return errors.New("invalid mock capture manifest")
	}
	seen := make(map[string]bool)
	for _, src := range m.Sources {
		key := src.Name + "\x00" + src.Provider + "\x00" + src.AccountRef
		if src.Name == "" || src.Provider == "" || seen[key] {
			return errors.New("duplicate or unnamed capture source")
		}
		seen[key] = true
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `INSERT INTO capture_cycles
		(run_id, as_of, started_at, state, mode, input_snapshot, input_sha256, engine_version, config_sha256)
		VALUES ($1,$2,$3,'BUILDING',$4,$5,$6,$7,$8) ON CONFLICT (run_id) DO NOTHING`,
		m.RunID, m.AsOf.UTC(), m.StartedAt.UTC(), m.Mode, m.InputSnapshot, m.InputSHA256, m.EngineVersion, m.ConfigSHA256)
	if err != nil {
		return err
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if inserted == 0 {
		var asOf, started time.Time
		var mode, inputHash, engine, configHash string
		var snapshot []byte
		err = tx.QueryRowContext(ctx, `SELECT as_of,started_at,mode,input_snapshot,input_sha256,engine_version,config_sha256
			FROM capture_cycles WHERE run_id=$1`, m.RunID).Scan(&asOf, &started, &mode, &snapshot, &inputHash, &engine, &configHash)
		if err != nil {
			return err
		}
		if !asOf.Equal(m.AsOf) || !started.Equal(m.StartedAt) || mode != m.Mode || !bytes.Equal(snapshot, m.InputSnapshot) || inputHash != m.InputSHA256 || engine != m.EngineVersion || configHash != m.ConfigSHA256 {
			return errors.New("capture run ID already has a different manifest")
		}
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM capture_sources WHERE run_id=$1`, m.RunID).Scan(&count); err != nil {
			return err
		}
		if count != len(m.Sources) {
			return errors.New("capture run ID has a different source manifest")
		}
		for _, src := range m.Sources {
			var required bool
			if err := tx.QueryRowContext(ctx, `SELECT required FROM capture_sources WHERE run_id=$1 AND source_name=$2 AND provider_name=$3 AND account_ref=$4`, m.RunID, src.Name, src.Provider, src.AccountRef).Scan(&required); err != nil {
				return fmt.Errorf("capture source manifest differs: %w", err)
			}
			if required != src.Required {
				return errors.New("capture source requirement differs")
			}
		}
		return tx.Commit()
	}
	for _, src := range m.Sources {
		_, err = tx.ExecContext(ctx, `INSERT INTO capture_sources(run_id,source_name,provider_name,account_ref,required) VALUES($1,$2,$3,$4,$5)`, m.RunID, src.Name, src.Provider, src.AccountRef, src.Required)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func factID(pageID, source string, f Fact) string {
	var b bytes.Buffer
	for _, part := range []string{pageID, source, f.Provider, f.AccountRef, string(f.Kind), f.EntityKey, f.IdentifierType, f.IdentifierValue, f.MappedInstrumentKey, f.Version, f.EffectiveFrom.UTC().Format(time.RFC3339Nano), f.ObservedAt.UTC().Format(time.RFC3339Nano), f.PublishedAt.UTC().Format(time.RFC3339Nano), f.RetrievedAt.UTC().Format(time.RFC3339Nano), digest(f.Data)} {
		fmt.Fprintf(&b, "%d:%s", len(part), part)
	}
	if f.EffectiveTo != nil {
		fmt.Fprintf(&b, "%d:%s", len(f.EffectiveTo.UTC().Format(time.RFC3339Nano)), f.EffectiveTo.UTC().Format(time.RFC3339Nano))
	}
	return digest(b.Bytes())
}

// CanonicalFactID is shared by SQL and native synthetic capture implementations.
func CanonicalFactID(pageID, source string, f Fact) string { return factID(pageID, source, f) }

func (s *Store) AddPage(ctx context.Context, p Page, facts []Fact) error {
	if p.ID == "" || p.RunID == "" || p.Source == "" || p.Provider == "" || p.RequestKey == "" || p.SchemaVersion == "" || p.RetrievedAt.IsZero() {
		return errors.New("incomplete raw page provenance")
	}
	if p.PublishedAt != nil && p.PublishedAt.After(p.RetrievedAt) {
		return errors.New("raw page publication is after retrieval")
	}
	if p.ObservedAt != nil && p.ObservedAt.After(p.RetrievedAt) {
		return errors.New("raw page observation is after retrieval")
	}
	for _, f := range facts {
		identifierFields := f.IdentifierType != "" && f.IdentifierValue != "" && f.MappedInstrumentKey != ""
		if !validKinds[f.Kind] || f.EntityKey == "" || f.Provider != p.Provider || f.AccountRef != p.AccountRef || f.Version == "" || f.EffectiveFrom.IsZero() || f.ObservedAt.IsZero() || f.PublishedAt.IsZero() || f.RetrievedAt.IsZero() || !json.Valid(f.Data) ||
			f.PublishedAt.After(f.RetrievedAt) || f.ObservedAt.After(f.RetrievedAt) || (f.EffectiveTo != nil && !f.EffectiveTo.After(f.EffectiveFrom)) ||
			(f.Kind == Identifier) != identifierFields || (f.Kind != Identifier && (f.IdentifierType != "" || f.IdentifierValue != "" || f.MappedInstrumentKey != "")) {
			return fmt.Errorf("invalid canonical %s fact", f.Kind)
		}
		if f.RetrievedAt.After(p.RetrievedAt) {
			return errors.New("fact retrieval is after containing raw page")
		}
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var cycleState string
	if err := tx.QueryRowContext(ctx, `SELECT state FROM capture_cycles WHERE run_id=$1 FOR UPDATE`, p.RunID).Scan(&cycleState); err != nil {
		return err
	}
	if cycleState != "BUILDING" {
		return errors.New("capture cycle is closed")
	}
	var checkpoint, state string
	if err := tx.QueryRowContext(ctx, `SELECT checkpoint,state FROM capture_sources WHERE run_id=$1 AND source_name=$2 AND provider_name=$3 AND account_ref=$4 FOR UPDATE`, p.RunID, p.Source, p.Provider, p.AccountRef).Scan(&checkpoint, &state); err != nil {
		return err
	}
	var existingHash, existingRun, existingSource, existingProvider, existingAccount, existingRequest, existingCursor, existingNext, existingVersion string
	var existingDone bool
	err = tx.QueryRowContext(ctx, `SELECT payload_sha256,run_id,source_name,provider_name,account_ref,request_key,cursor_before,cursor_after,schema_version,ends_source FROM raw_pages WHERE page_id=$1`, p.ID).Scan(&existingHash, &existingRun, &existingSource, &existingProvider, &existingAccount, &existingRequest, &existingCursor, &existingNext, &existingVersion, &existingDone)
	if err == nil {
		if existingHash != digest(p.Data) || existingRun != p.RunID || existingSource != p.Source || existingProvider != p.Provider || existingAccount != p.AccountRef || existingRequest != p.RequestKey || existingCursor != p.Cursor || existingNext != p.NextCursor || existingVersion != p.SchemaVersion || existingDone != p.Done {
			return errors.New("raw page ID collision with different provenance")
		}
		rows, err := tx.QueryContext(ctx, `SELECT fact_id FROM canonical_facts WHERE page_id=$1`, p.ID)
		if err != nil {
			return err
		}
		stored := make(map[string]bool)
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			stored[id] = true
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		if len(stored) != len(facts) {
			return errors.New("raw page retry has different canonical facts")
		}
		for _, f := range facts {
			if !stored[factID(p.ID, p.Source, f)] {
				return errors.New("raw page retry has different canonical facts")
			}
		}
		return tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if state != "BUILDING" || checkpoint != p.Cursor {
		return errors.New("capture page does not match source checkpoint")
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO raw_pages
		(page_id,run_id,source_name,provider_name,account_ref,request_key,cursor_before,cursor_after,schema_version,payload,payload_sha256,observed_at,published_at,retrieved_at,ends_source)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
		p.ID, p.RunID, p.Source, p.Provider, p.AccountRef, p.RequestKey, p.Cursor, p.NextCursor, p.SchemaVersion, p.Data, digest(p.Data), p.ObservedAt, p.PublishedAt, p.RetrievedAt.UTC(), p.Done)
	if err != nil {
		return err
	}
	for _, f := range facts {
		id := factID(p.ID, p.Source, f)
		_, err = tx.ExecContext(ctx, `INSERT INTO canonical_facts
			(fact_id,run_id,page_id,source_name,provider_name,account_ref,kind,entity_key,identifier_type,identifier_value,mapped_instrument_key,version,effective_from,effective_to,observed_at,published_at,retrieved_at,payload,payload_sha256)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`,
			id, p.RunID, p.ID, p.Source, p.Provider, p.AccountRef, string(f.Kind), f.EntityKey, nullIfEmpty(f.IdentifierType), nullIfEmpty(f.IdentifierValue), nullIfEmpty(f.MappedInstrumentKey), f.Version, f.EffectiveFrom.UTC(), f.EffectiveTo, f.ObservedAt.UTC(), f.PublishedAt.UTC(), f.RetrievedAt.UTC(), f.Data, digest(f.Data))
		if err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE capture_sources SET checkpoint=$5,page_count=page_count+1,
		state=CASE WHEN $6 THEN 'COMPLETE' ELSE state END,
		completed_at=CASE WHEN $6 THEN $7 ELSE completed_at END
		WHERE run_id=$1 AND source_name=$2 AND provider_name=$3 AND account_ref=$4`, p.RunID, p.Source, p.Provider, p.AccountRef, p.NextCursor, p.Done, p.RetrievedAt.UTC())
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Progress(ctx context.Context, runID string) ([]SourceProgress, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT source_name,provider_name,account_ref,checkpoint,required,state='COMPLETE',page_count
		FROM capture_sources WHERE run_id=$1 ORDER BY source_name,provider_name,account_ref`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SourceProgress
	for rows.Next() {
		var p SourceProgress
		if err := rows.Scan(&p.Source, &p.Provider, &p.AccountRef, &p.NextCursor, &p.Required, &p.Complete, &p.PageCount); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) CompleteCycle(ctx context.Context, runID string, completedAt time.Time) error {
	if completedAt.IsZero() {
		return errors.New("missing completion time")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var state, mode string
	if err := tx.QueryRowContext(ctx, `SELECT state,mode FROM capture_cycles WHERE run_id=$1 FOR UPDATE`, runID).Scan(&state, &mode); err != nil {
		return err
	}
	if state != "BUILDING" {
		return errors.New("capture cycle is already closed")
	}
	var missing int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM capture_sources WHERE run_id=$1 AND state<>'COMPLETE'`, runID).Scan(&missing); err != nil {
		return err
	}
	if missing != 0 {
		return fmt.Errorf("%d capture sources incomplete", missing)
	}
	finalState := "CAPTURED"
	if mode == "mock" {
		finalState = "MOCK_ONLY"
	}
	_, err = tx.ExecContext(ctx, `UPDATE capture_cycles SET state=$2,completed_at=$3 WHERE run_id=$1`, runID, finalState, completedAt.UTC())
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) FailCycle(ctx context.Context, runID string, f Failure) error {
	if f.Code == "" || f.At.IsZero() {
		return errors.New("failure code and time required")
	}
	result, err := s.DB.ExecContext(ctx, `UPDATE capture_cycles SET state='FAILED',completed_at=$2,failure_code=$3,failure_reason=$4
		WHERE run_id=$1 AND state='BUILDING'`, runID, f.At.UTC(), f.Code, f.Reason)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("capture cycle not building")
	}
	return nil
}

func scanSummary(row *sql.Row) (CycleSummary, error) {
	var c CycleSummary
	err := row.Scan(&c.RunID, &c.Mode, &c.State, &c.FailureCode, &c.AsOf, &c.StartedAt, &c.CompletedAt, &c.RecommendationsAllowed, &c.DecisionReady)
	return c, err
}

const summaryColumns = `run_id,mode,state,coalesce(failure_code,''),as_of,started_at,completed_at,recommendations_allowed,decision_ready`

func (s *Store) LatestStatus(ctx context.Context) (CycleStatus, error) {
	var out CycleStatus
	latest, err := scanSummary(s.DB.QueryRowContext(ctx, `SELECT `+summaryColumns+` FROM capture_cycles ORDER BY started_at DESC,run_id DESC LIMIT 1`))
	if err != nil {
		return out, err
	}
	out.Latest = latest
	if c, err := scanSummary(s.DB.QueryRowContext(ctx, `SELECT `+summaryColumns+` FROM capture_cycles WHERE state IN ('MOCK_ONLY','CAPTURED') ORDER BY completed_at DESC,run_id DESC LIMIT 1`)); err == nil {
		out.LastComplete = &c
		out.LastCompleteStale = time.Since(c.AsOf) > 24*time.Hour
	} else if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	if c, err := scanSummary(s.DB.QueryRowContext(ctx, `SELECT `+summaryColumns+` FROM capture_cycles WHERE state='FAILED' ORDER BY completed_at DESC,run_id DESC LIMIT 1`)); err == nil {
		out.LatestFailure = &c
	} else if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	if err := s.DB.QueryRowContext(ctx, `SELECT count(*),count(*) FILTER (WHERE state='COMPLETE') FROM capture_sources WHERE run_id=$1`, latest.RunID).Scan(&out.SourceCount, &out.CompleteSourceCount); err != nil {
		return out, err
	}
	return out, nil
}

// Capture returns one immutable completed cycle for analysis pinning.
func (s *Store) Capture(ctx context.Context, runID string) (CaptureRecord, error) {
	if runID == "" {
		return CaptureRecord{}, errors.New("capture run ID required")
	}
	var out CaptureRecord
	err := s.DB.QueryRowContext(ctx, `SELECT `+summaryColumns+`,input_sha256,engine_version,config_sha256
		FROM capture_cycles WHERE run_id=$1`, runID).Scan(
		&out.Cycle.RunID, &out.Cycle.Mode, &out.Cycle.State, &out.Cycle.FailureCode,
		&out.Cycle.AsOf, &out.Cycle.StartedAt, &out.Cycle.CompletedAt,
		&out.Cycle.RecommendationsAllowed, &out.Cycle.DecisionReady,
		&out.InputSHA256, &out.EngineVersion, &out.ConfigSHA256)
	if err != nil {
		return CaptureRecord{}, err
	}
	if out.Cycle.State != "MOCK_ONLY" && out.Cycle.State != "CAPTURED" {
		return CaptureRecord{}, errors.New("capture is not complete")
	}
	return out, nil
}

func (s *Store) SavePortfolioAnalysis(ctx context.Context, record PortfolioAnalysisRecord) (string, error) {
	if record.CaptureRunID == "" || record.EngineVersion == "" || record.AnalysisAsOf.IsZero() || !record.Synthetic || !validHash(record.FactSetSHA256) || !validHash(record.InputSHA256) || !json.Valid(record.ResultJSON) {
		return "", errors.New("invalid synthetic portfolio analysis")
	}
	resultHash := digest(record.ResultJSON)
	id := digest([]byte(record.CaptureRunID + "\x00" + record.InputSHA256 + "\x00" + record.EngineVersion))
	_, err := s.DB.ExecContext(ctx, `INSERT INTO portfolio_analyses
		(analysis_id,capture_run_id,analysis_as_of,engine_version,fact_set_sha256,input_sha256,result_sha256,result_json,is_synthetic)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,true) ON CONFLICT (analysis_id) DO NOTHING`, id, record.CaptureRunID, record.AnalysisAsOf.UTC(), record.EngineVersion, record.FactSetSHA256, record.InputSHA256, resultHash, record.ResultJSON)
	if err != nil {
		return "", err
	}
	var existing string
	if err := s.DB.QueryRowContext(ctx, `SELECT result_sha256 FROM portfolio_analyses WHERE analysis_id=$1`, id).Scan(&existing); err != nil {
		return "", err
	}
	if existing != resultHash {
		return "", errors.New("analysis ID already has different result")
	}
	return id, nil
}

func scanFacts(rows *sql.Rows) ([]Fact, error) {
	var out []Fact
	for rows.Next() {
		var f Fact
		var identifierType, identifierValue, mappedInstrument sql.NullString
		if err := rows.Scan(&f.ID, &f.Kind, &f.EntityKey, &identifierType, &identifierValue, &mappedInstrument, &f.Version, &f.EffectiveFrom, &f.EffectiveTo, &f.ObservedAt, &f.PublishedAt, &f.RetrievedAt, &f.Data, &f.Source, &f.Provider, &f.AccountRef, &f.PageID, &f.RunID); err != nil {
			return nil, err
		}
		f.IdentifierType, f.IdentifierValue, f.MappedInstrumentKey = identifierType.String, identifierValue.String, mappedInstrument.String
		out = append(out, f)
	}
	return out, rows.Err()
}

const factColumns = `fact_id,kind,entity_key,identifier_type,identifier_value,mapped_instrument_key,version,effective_from,effective_to,observed_at,published_at,retrieved_at,payload,source_name,provider_name,account_ref,page_id,run_id`
const qualifiedFactColumns = `f.fact_id,f.kind,f.entity_key,f.identifier_type,f.identifier_value,f.mapped_instrument_key,f.version,f.effective_from,f.effective_to,f.observed_at,f.published_at,f.retrieved_at,f.payload,f.source_name,f.provider_name,f.account_ref,f.page_id,f.run_id`

// AsKnownAt keeps conflicting sources separate so callers can resolve them explicitly.
func (s *Store) AsKnownAt(ctx context.Context, asOf, effectiveAt time.Time, kind FactKind) ([]Fact, error) {
	if asOf.IsZero() || effectiveAt.IsZero() || !validKinds[kind] {
		return nil, errors.New("invalid point-in-time query")
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+factColumns+` FROM (
		SELECT `+factColumns+`,dense_rank() OVER (
			PARTITION BY kind,entity_key,source_name,provider_name,account_ref ORDER BY published_at DESC,retrieved_at DESC
		) AS fact_rank FROM (
			SELECT `+qualifiedFactColumns+`,row_number() OVER (
				PARTITION BY f.kind,f.entity_key,f.source_name,f.provider_name,f.account_ref,f.version,f.effective_from,f.effective_to,f.published_at,f.retrieved_at,f.payload_sha256
				ORDER BY c.completed_at DESC,f.fact_id DESC
			) AS duplicate_rank FROM canonical_facts f
			JOIN capture_cycles c ON c.run_id=f.run_id
			WHERE f.kind=$1 AND c.state IN ('MOCK_ONLY','CAPTURED') AND c.completed_at<=$2
				AND f.published_at<=$2 AND f.retrieved_at<=$2 AND f.observed_at<=$2
				AND f.effective_from<=$3 AND (f.effective_to IS NULL OR f.effective_to>$3)
		) unique_facts WHERE duplicate_rank=1
	) known WHERE fact_rank=1 ORDER BY entity_key,source_name,provider_name,account_ref,fact_id`, string(kind), asOf.UTC(), effectiveAt.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanFacts(rows)
}

// ResolveIdentifier refuses ambiguous mappings, including overlapping validity intervals.
func (s *Store) ResolveIdentifier(ctx context.Context, asOf, effectiveAt time.Time, identifierType, value string) (string, error) {
	if identifierType == "" || value == "" {
		return "", errors.New("identifier type and value required")
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT mapped_instrument_key FROM (
		SELECT f.mapped_instrument_key,dense_rank() OVER (
			PARTITION BY f.entity_key,f.source_name,f.provider_name,f.account_ref ORDER BY f.published_at DESC,f.retrieved_at DESC
		) AS fact_rank FROM canonical_facts f JOIN capture_cycles c ON c.run_id=f.run_id
		WHERE f.kind='identifier' AND f.identifier_type=$1 AND f.identifier_value=$2
			AND c.state IN ('MOCK_ONLY','CAPTURED') AND c.completed_at<=$3
			AND f.published_at<=$3 AND f.retrieved_at<=$3 AND f.observed_at<=$3
			AND f.effective_from<=$4 AND (f.effective_to IS NULL OR f.effective_to>$4)
	) known WHERE fact_rank=1`, identifierType, value, asOf.UTC(), effectiveAt.UTC())
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var target string
	for rows.Next() {
		var candidate string
		if err := rows.Scan(&candidate); err != nil {
			return "", err
		}
		if target != "" && target != candidate {
			return "", errors.New("ambiguous identifier mapping")
		}
		target = candidate
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if target == "" {
		return "", sql.ErrNoRows
	}
	return target, nil
}

func (s *Store) Replay(ctx context.Context, runID string) ([]Fact, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+factColumns+` FROM canonical_facts WHERE run_id=$1 ORDER BY page_id,kind,entity_key,fact_id`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanFacts(rows)
}

func (s *Store) RawPages(ctx context.Context, runID string) ([]Page, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT page_id,run_id,source_name,provider_name,account_ref,request_key,cursor_before,cursor_after,schema_version,payload,observed_at,published_at,retrieved_at,ends_source
		FROM raw_pages WHERE run_id=$1 ORDER BY source_name,account_ref,retrieved_at,page_id`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Page
	for rows.Next() {
		var p Page
		if err := rows.Scan(&p.ID, &p.RunID, &p.Source, &p.Provider, &p.AccountRef, &p.RequestKey, &p.Cursor, &p.NextCursor, &p.SchemaVersion, &p.Data, &p.ObservedAt, &p.PublishedAt, &p.RetrievedAt, &p.Done); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// StableFacts sorts by fact identity for byte-for-byte replay checks across runs.
func StableFacts(facts []Fact) []Fact {
	out := append([]Fact(nil), facts...)
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.EntityKey != b.EntityKey {
			return a.EntityKey < b.EntityKey
		}
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		if a.Provider != b.Provider {
			return a.Provider < b.Provider
		}
		if a.AccountRef != b.AccountRef {
			return a.AccountRef < b.AccountRef
		}
		return a.PublishedAt.Before(b.PublishedAt)
	})
	return out
}
