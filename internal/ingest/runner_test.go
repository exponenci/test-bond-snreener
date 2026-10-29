package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/connectors"
	"github.com/sigaziev/bond-screener/internal/store"
)

type memoryRepository struct {
	manifest   store.Manifest
	progress   []store.SourceProgress
	pages      []store.Page
	facts      []store.Fact
	state      string
	rejectPage bool
}

func (m *memoryRepository) StartCycle(_ context.Context, manifest store.Manifest) error {
	if m.state != "" {
		if m.manifest.RunID != manifest.RunID || m.manifest.InputSHA256 != manifest.InputSHA256 {
			return errors.New("changed manifest")
		}
		return nil
	}
	m.manifest = manifest
	m.state = "BUILDING"
	for _, source := range manifest.Sources {
		m.progress = append(m.progress, store.SourceProgress{Source: source.Name, Provider: source.Provider, AccountRef: source.AccountRef, Required: source.Required})
	}
	return nil
}

func (m *memoryRepository) Progress(context.Context, string) ([]store.SourceProgress, error) {
	return append([]store.SourceProgress(nil), m.progress...), nil
}

func (m *memoryRepository) AddPage(_ context.Context, page store.Page, facts []store.Fact) error {
	if m.rejectPage {
		return errors.New("synthetic validation failure")
	}
	for i := range m.progress {
		p := &m.progress[i]
		if p.Source == page.Source && p.Provider == page.Provider && p.AccountRef == page.AccountRef {
			if p.Complete || p.NextCursor != page.Cursor {
				return errors.New("wrong checkpoint")
			}
			p.NextCursor, p.Complete, p.PageCount = page.NextCursor, page.Done, p.PageCount+1
			m.pages = append(m.pages, page)
			for _, fact := range facts {
				fact.PageID, fact.RunID, fact.Source = page.ID, page.RunID, page.Source
				fact.ID = store.CanonicalFactID(page.ID, page.Source, fact)
				m.facts = append(m.facts, fact)
			}
			return nil
		}
	}
	return errors.New("source not in manifest")
}

func TestTerminalPageFailureClosesCycle(t *testing.T) {
	repo := &memoryRepository{rejectPage: true}
	runner := Runner{Client: connectors.NewSyntheticClient(), Store: repo}
	_, err := runner.Run(context.Background(), "bad-page", time.Date(2026, 10, 29, 8, 0, 0, 0, time.UTC))
	if err == nil || repo.state != "FAILED" {
		t.Fatalf("terminal page failure was left resumable: state=%s err=%v", repo.state, err)
	}
}

func TestReplayOrdersMultipleVersionsOfOneKey(t *testing.T) {
	moment := time.Date(2026, 10, 28, 10, 0, 0, 0, time.UTC)
	versions := []connectors.Fact{
		{Kind: connectors.Instruments, Key: "same-key", Version: 1, EffectiveFrom: moment, ObservedAt: moment, PublishedAt: &moment, Payload: json.RawMessage(`{"value":"one"}`)},
		{Kind: connectors.Instruments, Key: "same-key", Version: 2, EffectiveFrom: moment, ObservedAt: moment, PublishedAt: &moment, Payload: json.RawMessage(`{"value":"two"}`)},
	}
	raw, err := json.Marshal(connectors.Envelope{Fixture: connectors.SyntheticSource, Facts: versions})
	if err != nil {
		t.Fatal(err)
	}
	req := connectors.Request{Resource: connectors.Instruments, Provider: connectors.SyntheticSource}
	page, facts, err := normalize("same-key-run", req, connectors.Page{Raw: raw, Source: connectors.SyntheticSource, Retrieved: moment.Add(time.Minute)}, versions)
	if err != nil {
		t.Fatal(err)
	}
	facts[0].PageID, facts[1].PageID = page.ID, page.ID
	facts[0].ID = store.CanonicalFactID(page.ID, page.Source, facts[0])
	facts[1].ID = store.CanonicalFactID(page.ID, page.Source, facts[1])
	repo := &memoryRepository{pages: []store.Page{page}, facts: []store.Fact{facts[1], facts[0]}}
	if err := (Runner{Store: repo}).ValidateReplay(context.Background(), "same-key-run"); err != nil {
		t.Fatalf("same-key replay ordering failed: %v", err)
	}
}

type correctedInstrumentClient struct{ connectors.Client }

func (c correctedInstrumentClient) Fetch(ctx context.Context, req connectors.Request) (connectors.Page, error) {
	page, err := c.Client.Fetch(ctx, req)
	if err != nil || req.Resource != connectors.Instruments {
		return page, err
	}
	facts, err := connectors.Decode(page.Raw)
	if err != nil {
		return page, err
	}
	corrected := facts[0]
	corrected.Version = 2
	corrected.Payload = json.RawMessage(`{"instrument_ref":"bond-1","issuer_ref":"issuer-1","kind":"BOND","currency":"RUB","synthetic":true,"correction_note":"version-two"}`)
	facts = append(facts, corrected)
	page.Raw, err = json.Marshal(connectors.Envelope{Fixture: connectors.SyntheticSource, Facts: facts})
	return page, err
}

func TestRunnerAcceptsVersionedCorrectionOnOnePage(t *testing.T) {
	repo := &memoryRepository{}
	runner := Runner{Client: correctedInstrumentClient{connectors.NewSyntheticClient()}, Store: repo, SafeConfig: map[string]any{"mode": "mock"}}
	status, err := runner.Run(context.Background(), "correction-cycle", time.Date(2026, 10, 29, 8, 0, 0, 0, time.UTC))
	if err != nil || status.Latest.State != "MOCK_ONLY" {
		t.Fatalf("correction capture: %+v %v", status, err)
	}
	versions := 0
	for _, f := range repo.facts {
		if f.Kind == store.Instrument && f.EntityKey == "bond-1" {
			versions++
		}
	}
	if versions != 2 {
		t.Fatalf("stored %d correction versions", versions)
	}
}

func TestPageIdentitySeparatesProviders(t *testing.T) {
	a := pageID("same-run", connectors.Request{Resource: connectors.Prices, Provider: "synthetic-broker"})
	b := pageID("same-run", connectors.Request{Resource: connectors.Prices, Provider: "synthetic-exchange"})
	if a == b {
		t.Fatal("providers shared a page identity")
	}
}

func (m *memoryRepository) CompleteCycle(_ context.Context, _ string, _ time.Time) error {
	for _, p := range m.progress {
		if p.Required && !p.Complete {
			return errors.New("incomplete manifest")
		}
	}
	m.state = "MOCK_ONLY"
	return nil
}

func (m *memoryRepository) FailCycle(_ context.Context, _ string, _ store.Failure) error {
	m.state = "FAILED"
	return nil
}

func (m *memoryRepository) LatestStatus(context.Context) (store.CycleStatus, error) {
	status := store.CycleStatus{Latest: store.CycleSummary{RunID: m.manifest.RunID, State: m.state, Mode: "mock"}, SourceCount: len(m.progress)}
	for _, p := range m.progress {
		if p.Complete {
			status.CompleteSourceCount++
		}
	}
	if m.state == "MOCK_ONLY" {
		status.LastComplete = &status.Latest
	}
	return status, nil
}

func (m *memoryRepository) RawPages(context.Context, string) ([]store.Page, error) {
	return m.pages, nil
}

func (m *memoryRepository) Replay(context.Context, string) ([]store.Fact, error) {
	return m.facts, nil
}

func TestSyntheticCycleIsCompleteButNeverDecisionReady(t *testing.T) {
	repo := &memoryRepository{}
	runner := Runner{Client: connectors.NewSyntheticClient(), Store: repo, SafeConfig: map[string]any{"mode": "mock"}}
	asOf := time.Date(2026, 10, 29, 8, 0, 0, 0, time.UTC)
	status, err := runner.Run(context.Background(), "cycle-1", asOf)
	if err != nil {
		t.Fatal(err)
	}
	if status.Latest.State != "MOCK_ONLY" || status.Latest.DecisionReady || status.Latest.RecommendationsAllowed || status.SourceCount != 22 || status.CompleteSourceCount != 22 {
		t.Fatalf("unexpected capture state: %+v", status)
	}
	if len(repo.pages) != 23 { // Two pages of operations for the first account.
		t.Fatalf("missing captured pages: %d", len(repo.pages))
	}
	if err := runner.ValidateReplay(context.Background(), "cycle-1"); err != nil {
		t.Fatalf("raw replay failed: %v", err)
	}
	repo.facts[0].Data = []byte(`{"changed":true}`)
	if err := runner.ValidateReplay(context.Background(), "cycle-1"); err == nil {
		t.Fatal("replay failed to detect canonical drift")
	}
}

type interruptClient struct {
	inner  connectors.Client
	cancel context.CancelFunc
}

func (c interruptClient) Accounts(ctx context.Context) ([]string, error) {
	return c.inner.Accounts(ctx)
}
func (c interruptClient) Fetch(ctx context.Context, req connectors.Request) (connectors.Page, error) {
	if req.Resource == connectors.Instruments {
		c.cancel()
		return connectors.Page{}, context.Canceled
	}
	return c.inner.Fetch(ctx, req)
}

func TestInterruptedCycleResumesFromCheckpoint(t *testing.T) {
	repo := &memoryRepository{}
	ctx, cancel := context.WithCancel(context.Background())
	runner := Runner{Client: interruptClient{inner: connectors.NewSyntheticClient(), cancel: cancel}, Store: repo}
	asOf := time.Date(2026, 10, 29, 8, 0, 0, 0, time.UTC)
	if _, err := runner.Run(ctx, "resume-1", asOf); !errors.Is(err, context.Canceled) {
		t.Fatalf("interruption not surfaced: %v", err)
	}
	if repo.state != "BUILDING" || len(repo.pages) != 1 {
		t.Fatalf("partial cycle not resumable: state=%s pages=%d", repo.state, len(repo.pages))
	}
	runner.Client = connectors.NewSyntheticClient()
	status, err := runner.Run(context.Background(), "resume-1", asOf)
	if err != nil || status.Latest.State != "MOCK_ONLY" || len(repo.pages) != 23 {
		t.Fatalf("resume failed: status=%+v pages=%d err=%v", status, len(repo.pages), err)
	}
}

func TestSyntheticCaptureRejectsFutureFixture(t *testing.T) {
	repo := &memoryRepository{}
	runner := Runner{Client: connectors.NewSyntheticClient(), Store: repo}
	beforeRetrieval := time.Date(2026, 10, 28, 10, 0, 30, 0, time.UTC)
	if _, err := runner.Run(context.Background(), "future-fixture", beforeRetrieval); err == nil {
		t.Fatal("capture accepted a fixture retrieved after its as-of")
	}
	if repo.state != "FAILED" || len(repo.pages) != 0 {
		t.Fatalf("future fixture should fail without storing pages: state=%s pages=%d", repo.state, len(repo.pages))
	}
}

func TestUniverseCoverageValidationBlocksInventedAvailability(t *testing.T) {
	observed := time.Date(2026, 10, 28, 10, 0, 0, 0, time.UTC)
	makeFact := func(payload string) connectors.Fact {
		return connectors.Fact{Kind: connectors.BondUniverse, Key: "bond-x", Version: 1, EffectiveFrom: observed, ObservedAt: observed, PublishedAt: &observed, Payload: json.RawMessage(payload)}
	}
	request := connectors.Request{Resource: connectors.BondUniverse}
	roster := []string{"synthetic-account-a"}
	if err := validatePage(request, []connectors.Fact{makeFact(`{"instrument_ref":"bond-x","accessible_account_refs":["synthetic-account-b"],"required_qualification":"NONE","trading_status":"TRADING","synthetic":true}`)}, roster); err == nil {
		t.Fatal("universe accepted account outside captured roster")
	}
	if err := validatePage(request, []connectors.Fact{makeFact(`{"instrument_ref":"bond-x","accessible_account_refs":["synthetic-account-a"],"required_qualification":"NONE","trading_status":"TRADING","synthetic":false}`)}, roster); err == nil {
		t.Fatal("unlabeled mock universe accepted")
	}
	if err := validatePage(connectors.Request{Resource: connectors.SourceCoverage}, nil, roster); err == nil {
		t.Fatal("empty source coverage accepted")
	}
}

func TestNormalizationRejectsFuturePublication(t *testing.T) {
	retrieved := time.Date(2026, 10, 28, 10, 0, 0, 0, time.UTC)
	future := retrieved.Add(time.Minute)
	f := connectors.Fact{Kind: connectors.BenchmarkCurve, Key: "tenor-1", Version: 1, EffectiveFrom: retrieved, ObservedAt: retrieved, PublishedAt: &future, Payload: json.RawMessage(`{"tenor_days":365,"yield_bps":800,"synthetic":true}`)}
	raw, err := json.Marshal(connectors.Envelope{Fixture: connectors.SyntheticSource, Facts: []connectors.Fact{f}})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = normalize("future-publication", connectors.Request{Resource: connectors.BenchmarkCurve, Provider: connectors.SyntheticSource}, connectors.Page{Raw: raw, Source: connectors.SyntheticSource, Retrieved: retrieved}, []connectors.Fact{f})
	if err == nil {
		t.Fatal("future publication normalized")
	}
}
