package ingest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"time"

	"github.com/sigaziev/bond-screener/internal/config"
	"github.com/sigaziev/bond-screener/internal/connectors"
	"github.com/sigaziev/bond-screener/internal/store"
)

const EngineVersion = "m3-synthetic-v1"

type Repository interface {
	StartCycle(context.Context, store.Manifest) error
	Progress(context.Context, string) ([]store.SourceProgress, error)
	AddPage(context.Context, store.Page, []store.Fact) error
	CompleteCycle(context.Context, string, time.Time) error
	FailCycle(context.Context, string, store.Failure) error
	LatestStatus(context.Context) (store.CycleStatus, error)
	RawPages(context.Context, string) ([]store.Page, error)
	Replay(context.Context, string) ([]store.Fact, error)
}

type Runner struct {
	Client     connectors.Client
	Store      Repository
	Logger     *slog.Logger
	SafeConfig any
}

func hash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func pageID(runID string, req connectors.Request) string {
	parts := []string{runID, string(req.Resource), req.Provider, req.AccountRef, req.Cursor}
	var buf bytes.Buffer
	for _, part := range parts {
		fmt.Fprintf(&buf, "%d:%s", len(part), part)
	}
	return hash(buf.Bytes())
}

func sourceManifest(accounts []string) []store.SourceSpec {
	sources := []store.SourceSpec{{Name: string(connectors.Accounts), Provider: connectors.SyntheticSource, Required: true}}
	for _, resource := range connectors.MarketResources {
		sources = append(sources, store.SourceSpec{Name: string(resource), Provider: connectors.SyntheticSource, Required: true})
	}
	for _, account := range accounts {
		for _, resource := range connectors.AccountResources {
			sources = append(sources, store.SourceSpec{Name: string(resource), Provider: connectors.SyntheticSource, AccountRef: account, Required: true})
		}
	}
	return sources
}

func (r Runner) Run(ctx context.Context, runID string, asOf time.Time) (store.CycleStatus, error) {
	if r.Client == nil || r.Store == nil || runID == "" || asOf.IsZero() {
		return store.CycleStatus{}, errors.New("invalid capture runner")
	}
	accounts, err := r.Client.Accounts(ctx)
	if err != nil {
		return store.CycleStatus{}, fmt.Errorf("account roster unavailable: %w", err)
	}
	if len(accounts) == 0 {
		return store.CycleStatus{}, errors.New("empty account roster")
	}
	sort.Strings(accounts)
	for i, account := range accounts {
		if account == "" || (i > 0 && account == accounts[i-1]) {
			return store.CycleStatus{}, errors.New("invalid account roster")
		}
	}
	safeConfig := r.SafeConfig
	if typed, ok := safeConfig.(config.Config); ok {
		safeConfig = typed.AnalysisSnapshot()
	}
	configBytes, err := json.Marshal(safeConfig)
	if err != nil {
		return store.CycleStatus{}, fmt.Errorf("encode safe configuration: %w", err)
	}
	input, err := json.Marshal(struct {
		SchemaVersion int             `json:"schema_version"`
		Mode          string          `json:"mode"`
		Fixture       string          `json:"fixture"`
		AsOf          time.Time       `json:"as_of"`
		AccountCount  int             `json:"account_count"`
		Config        json.RawMessage `json:"config"`
	}{1, "mock", connectors.SyntheticSource, asOf.UTC(), len(accounts), configBytes})
	if err != nil {
		return store.CycleStatus{}, err
	}
	manifest := store.Manifest{
		RunID: runID, AsOf: asOf.UTC(), StartedAt: asOf.UTC(), Mode: "mock",
		InputSnapshot: input, InputSHA256: hash(input), ConfigSHA256: hash(configBytes),
		EngineVersion: EngineVersion, Sources: sourceManifest(accounts),
	}
	if err := r.Store.StartCycle(ctx, manifest); err != nil {
		return store.CycleStatus{}, err
	}
	progress, err := r.Store.Progress(ctx, runID)
	if err != nil {
		if ctx.Err() == nil {
			r.failCycle(runID, "PROGRESS_READ_FAILED")
		}
		return store.CycleStatus{}, err
	}
	for _, source := range progress {
		if source.Complete {
			continue
		}
		req := connectors.Request{Resource: connectors.Resource(source.Source), Provider: source.Provider, AccountRef: source.AccountRef, Cursor: source.NextCursor}
		seenCursors := map[string]bool{}
		for {
			if seenCursors[req.Cursor] || len(seenCursors) >= 10000 {
				r.failCycle(runID, "PAGINATION_LOOP")
				return store.CycleStatus{}, errors.New("capture pagination did not progress")
			}
			seenCursors[req.Cursor] = true
			if err := ctx.Err(); err != nil {
				return store.CycleStatus{}, err // BUILDING is resumable after interruption.
			}
			page, err := r.Client.Fetch(ctx, req)
			if err != nil {
				if ctx.Err() != nil {
					return store.CycleStatus{}, ctx.Err()
				}
				r.failCycle(runID, "SOURCE_UNAVAILABLE")
				return store.CycleStatus{}, fmt.Errorf("capture %s failed: %w", req.Resource, err)
			}
			facts, err := connectors.Decode(page.Raw)
			if err != nil {
				r.failCycle(runID, "NORMALIZATION_FAILED")
				return store.CycleStatus{}, fmt.Errorf("normalize %s: %w", req.Resource, err)
			}
			if err := validatePage(req, facts, accounts); err != nil {
				r.failCycle(runID, "COVERAGE_MISMATCH")
				return store.CycleStatus{}, err
			}
			if page.Retrieved.After(asOf) {
				r.failCycle(runID, "FUTURE_FIXTURE_PAGE")
				return store.CycleStatus{}, errors.New("synthetic fixture was retrieved after capture as-of")
			}
			stored, canonical, err := normalize(runID, req, page, facts)
			if err != nil {
				r.failCycle(runID, "NORMALIZATION_FAILED")
				return store.CycleStatus{}, err
			}
			if err := r.Store.AddPage(ctx, stored, canonical); err != nil {
				if ctx.Err() == nil {
					r.failCycle(runID, "PAGE_COMMIT_FAILED")
				}
				return store.CycleStatus{}, err
			}
			if page.NextCursor == "" {
				break
			}
			req.Cursor = page.NextCursor
		}
	}
	if err := r.Store.CompleteCycle(ctx, runID, time.Now().UTC()); err != nil {
		if ctx.Err() == nil {
			r.failCycle(runID, "CYCLE_COMPLETION_FAILED")
		}
		return store.CycleStatus{}, err
	}
	status, err := r.Store.LatestStatus(ctx)
	if err != nil {
		return store.CycleStatus{}, err
	}
	if r.Logger != nil {
		r.Logger.Info("synthetic_capture_completed", "run_id", runID, "sources", status.SourceCount, "complete_sources", status.CompleteSourceCount, "decision_ready", false)
	}
	return status, nil
}

func (r Runner) failCycle(runID, code string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := r.Store.FailCycle(ctx, runID, store.Failure{Code: code, Reason: "inspect capture diagnostics", At: time.Now().UTC()}); err != nil && r.Logger != nil {
		r.Logger.Error("synthetic_capture_failure_record_failed", "run_id", runID, "failure_code", code)
	}
	if r.Logger != nil {
		r.Logger.Error("synthetic_capture_failed", "run_id", runID, "failure_code", code)
	}
}

func validatePage(req connectors.Request, facts []connectors.Fact, roster []string) error {
	if (req.Resource == connectors.BondUniverse || req.Resource == connectors.BenchmarkCurve || req.Resource == connectors.SourceCoverage) && len(facts) == 0 {
		return errors.New("required market source has no coverage facts")
	}
	seenKeys := make(map[string]bool, len(facts))
	for _, f := range facts {
		if f.Kind != req.Resource {
			return errors.New("fixture resource mismatch")
		}
		if (req.Resource == connectors.BondUniverse || req.Resource == connectors.OrderBooks || req.Resource == connectors.Liquidity || req.Resource == connectors.BenchmarkCurve || req.Resource == connectors.SourceCoverage) && seenKeys[f.Key] {
			return errors.New("duplicate fixture entity key on one page")
		}
		seenKeys[f.Key] = true
		if req.AccountRef != "" {
			var identity struct {
				AccountRef string `json:"account_ref"`
			}
			if err := json.Unmarshal(f.Payload, &identity); err != nil || identity.AccountRef != req.AccountRef {
				return errors.New("account fixture identity mismatch")
			}
		}
		if req.Resource == connectors.BondUniverse {
			var item struct {
				InstrumentRef string   `json:"instrument_ref"`
				Accounts      []string `json:"accessible_account_refs"`
				Qualification string   `json:"required_qualification"`
				TradingStatus string   `json:"trading_status"`
				Synthetic     bool     `json:"synthetic"`
			}
			if err := json.Unmarshal(f.Payload, &item); err != nil || item.InstrumentRef != f.Key || len(item.Accounts) == 0 || !item.Synthetic || item.Qualification == "" || item.TradingStatus == "" {
				return errors.New("invalid synthetic universe fact")
			}
			for _, account := range item.Accounts {
				if !containsAccount(roster, account) {
					return errors.New("universe fact references account outside capture roster")
				}
			}
		}
		if req.Resource == connectors.SourceCoverage {
			var coverage struct {
				Scope      string `json:"scope"`
				State      string `json:"coverage_state"`
				TotalKnown bool   `json:"total_count_known"`
				Synthetic  bool   `json:"synthetic"`
			}
			if err := json.Unmarshal(f.Payload, &coverage); err != nil || coverage.Scope != f.Key || coverage.State != "SYNTHETIC_PARTIAL" || coverage.TotalKnown || !coverage.Synthetic {
				return errors.New("invalid synthetic source coverage marker")
			}
		}
	}
	if req.Resource == connectors.Accounts {
		if len(facts) != len(roster) {
			return errors.New("account roster coverage mismatch")
		}
		seen := make(map[string]bool)
		for _, f := range facts {
			seen[f.Key] = true
		}
		for _, account := range roster {
			if !seen[account] {
				return errors.New("account roster fact missing")
			}
		}
	}
	return nil
}

func containsAccount(roster []string, account string) bool {
	for _, known := range roster {
		if account == known {
			return true
		}
	}
	return false
}

func normalize(runID string, req connectors.Request, page connectors.Page, facts []connectors.Fact) (store.Page, []store.Fact, error) {
	if page.Source != connectors.SyntheticSource || req.Provider != page.Source || page.Retrieved.IsZero() {
		return store.Page{}, nil, errors.New("unverified source or retrieval time")
	}
	p := store.Page{
		ID: pageID(runID, req), RunID: runID, Source: string(req.Resource), Provider: page.Source, AccountRef: req.AccountRef,
		RequestKey: string(req.Resource), Cursor: req.Cursor, NextCursor: page.NextCursor,
		SchemaVersion: connectors.SyntheticSource, Data: page.Raw,
		RetrievedAt: page.Retrieved.UTC(), Done: page.NextCursor == "",
	}
	var out []store.Fact
	for _, f := range facts {
		kind, err := factKind(f.Kind)
		if err != nil {
			return store.Page{}, nil, err
		}
		if f.PublishedAt == nil {
			return store.Page{}, nil, errors.New("publication time unavailable")
		}
		if f.ObservedAt.After(page.Retrieved) || f.PublishedAt.After(page.Retrieved) || (f.EffectiveTo != nil && !f.EffectiveTo.After(f.EffectiveFrom)) {
			return store.Page{}, nil, errors.New("fixture temporal provenance is invalid")
		}
		canonical := store.Fact{
			Kind: kind, EntityKey: f.Key, Version: strconv.Itoa(f.Version), Source: string(req.Resource), Provider: page.Source, AccountRef: req.AccountRef,
			EffectiveFrom: f.EffectiveFrom.UTC(), EffectiveTo: f.EffectiveTo,
			ObservedAt: f.ObservedAt.UTC(), PublishedAt: f.PublishedAt.UTC(),
			RetrievedAt: page.Retrieved.UTC(), Data: f.Payload,
		}
		if f.Kind == connectors.Identifiers {
			var id struct {
				Scheme        string `json:"scheme"`
				Value         string `json:"value"`
				InstrumentRef string `json:"instrument_ref"`
			}
			if err := json.Unmarshal(f.Payload, &id); err != nil {
				return store.Page{}, nil, err
			}
			canonical.IdentifierType, canonical.IdentifierValue, canonical.MappedInstrumentKey = id.Scheme, id.Value, id.InstrumentRef
		}
		out = append(out, canonical)
		if p.ObservedAt == nil || f.ObservedAt.After(*p.ObservedAt) {
			observed := f.ObservedAt.UTC()
			p.ObservedAt = &observed
		}
		if p.PublishedAt == nil || f.PublishedAt.After(*p.PublishedAt) {
			published := f.PublishedAt.UTC()
			p.PublishedAt = &published
		}
	}
	return p, out, nil
}

func factKind(resource connectors.Resource) (store.FactKind, error) {
	switch resource {
	case connectors.Accounts:
		return store.Account, nil
	case connectors.Cash:
		return store.Cash, nil
	case connectors.Positions:
		return store.Position, nil
	case connectors.Operations:
		return store.Operation, nil
	case connectors.PendingOrders:
		return store.PendingOrder, nil
	case connectors.Instruments:
		return store.Instrument, nil
	case connectors.Identifiers:
		return store.Identifier, nil
	case connectors.BondTerms:
		return store.BondTerms, nil
	case connectors.BondEvents:
		return store.BondEvent, nil
	case connectors.Issuers:
		return store.Issuer, nil
	case connectors.IssuerGroups:
		return store.IssuerGroupMembership, nil
	case connectors.Prices:
		return store.Price, nil
	case connectors.Calendars:
		return store.Calendar, nil
	case connectors.BondUniverse:
		return store.BondUniverse, nil
	case connectors.OrderBooks:
		return store.OrderBook, nil
	case connectors.Liquidity:
		return store.Liquidity, nil
	case connectors.BenchmarkCurve:
		return store.BenchmarkCurve, nil
	case connectors.SourceCoverage:
		return store.SourceCoverage, nil
	default:
		return "", errors.New("unknown fixture fact kind")
	}
}

// ValidateReplay re-normalizes immutable raw pages and checks canonical content.
func (r Runner) ValidateReplay(ctx context.Context, runID string) error {
	pages, err := r.Store.RawPages(ctx, runID)
	if err != nil {
		return err
	}
	stored, err := r.Store.Replay(ctx, runID)
	if err != nil {
		return err
	}
	byPage := make(map[string][]store.Fact)
	for _, fact := range stored {
		byPage[fact.PageID] = append(byPage[fact.PageID], fact)
	}
	for _, page := range pages {
		facts, err := connectors.Decode(page.Data)
		if err != nil {
			return err
		}
		_, normalized, err := normalize(page.RunID, connectors.Request{Resource: connectors.Resource(page.Source), Provider: page.Provider, AccountRef: page.AccountRef, Cursor: page.Cursor}, connectors.Page{Raw: page.Data, NextCursor: page.NextCursor, Source: page.Provider, Retrieved: page.RetrievedAt}, facts)
		if err != nil {
			return err
		}
		actual := byPage[page.ID]
		if len(normalized) != len(actual) {
			return errors.New("replay canonical count mismatch")
		}
		for i := range normalized {
			normalized[i].ID = store.CanonicalFactID(page.ID, page.Source, normalized[i])
		}
		sort.Slice(normalized, func(i, j int) bool { return canonicalSortKey(normalized[i]) < canonicalSortKey(normalized[j]) })
		sort.Slice(actual, func(i, j int) bool { return canonicalSortKey(actual[i]) < canonicalSortKey(actual[j]) })
		for i := range normalized {
			if normalized[i].ID != actual[i].ID || normalized[i].Kind != actual[i].Kind || normalized[i].EntityKey != actual[i].EntityKey || normalized[i].Version != actual[i].Version ||
				!normalized[i].EffectiveFrom.Equal(actual[i].EffectiveFrom) || !normalized[i].ObservedAt.Equal(actual[i].ObservedAt) || !normalized[i].PublishedAt.Equal(actual[i].PublishedAt) || !normalized[i].RetrievedAt.Equal(actual[i].RetrievedAt) ||
				!sameOptionalTime(normalized[i].EffectiveTo, actual[i].EffectiveTo) ||
				normalized[i].IdentifierType != actual[i].IdentifierType || normalized[i].IdentifierValue != actual[i].IdentifierValue || normalized[i].MappedInstrumentKey != actual[i].MappedInstrumentKey ||
				normalized[i].Source != actual[i].Source || normalized[i].Provider != actual[i].Provider || normalized[i].AccountRef != actual[i].AccountRef ||
				!bytes.Equal(normalized[i].Data, actual[i].Data) {
				return errors.New("replay canonical fact mismatch")
			}
		}
		delete(byPage, page.ID)
	}
	if len(byPage) != 0 {
		return errors.New("replay contains facts without raw pages")
	}
	return nil
}

func sameOptionalTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

func canonicalSortKey(f store.Fact) string {
	end := ""
	if f.EffectiveTo != nil {
		end = f.EffectiveTo.UTC().Format(time.RFC3339Nano)
	}
	parts := []string{string(f.Kind), f.EntityKey, f.Version, f.Source, f.Provider, f.AccountRef,
		f.EffectiveFrom.UTC().Format(time.RFC3339Nano), end, f.ObservedAt.UTC().Format(time.RFC3339Nano),
		f.PublishedAt.UTC().Format(time.RFC3339Nano), f.RetrievedAt.UTC().Format(time.RFC3339Nano),
		f.IdentifierType, f.IdentifierValue, f.MappedInstrumentKey, string(f.Data)}
	var b bytes.Buffer
	for _, part := range parts {
		fmt.Fprintf(&b, "%d:%s", len(part), part)
	}
	return b.String()
}
