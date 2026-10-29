package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/sigaziev/bond-screener/internal/store"
)

// MemoryRepository holds only explicit synthetic captures for native offline analysis.
type MemoryRepository struct {
	mu     sync.RWMutex
	cycles map[string]*memoryCycle
	order  []string
}

type memoryCycle struct {
	manifest store.Manifest
	summary  store.CycleSummary
	progress []store.SourceProgress
	pages    []store.Page
	facts    []store.Fact
}

// MemoryBundle is a local, synthetic-only replay bundle; never export live account data this way.
type MemoryBundle struct {
	Manifest store.Manifest         `json:"manifest"`
	Summary  store.CycleSummary     `json:"summary"`
	Progress []store.SourceProgress `json:"progress"`
	Pages    []store.Page           `json:"pages"`
	Facts    []store.Fact           `json:"facts"`
}

func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{cycles: make(map[string]*memoryCycle)}
}

func cloneTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := *t
	return &v
}

func cloneSummary(s store.CycleSummary) store.CycleSummary {
	s.CompletedAt = cloneTime(s.CompletedAt)
	return s
}

func clonePage(p store.Page) store.Page {
	p.Data = append([]byte(nil), p.Data...)
	p.ObservedAt, p.PublishedAt = cloneTime(p.ObservedAt), cloneTime(p.PublishedAt)
	return p
}

func cloneFact(f store.Fact) store.Fact {
	f.Data = append([]byte(nil), f.Data...)
	f.EffectiveTo = cloneTime(f.EffectiveTo)
	return f
}

func (m *MemoryRepository) StartCycle(ctx context.Context, manifest store.Manifest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if manifest.Mode != "mock" || manifest.RunID == "" || manifest.AsOf.IsZero() || len(manifest.Sources) == 0 || !json.Valid(manifest.InputSnapshot) || hash(manifest.InputSnapshot) != manifest.InputSHA256 {
		return errors.New("invalid synthetic memory capture manifest")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.cycles[manifest.RunID]; ok {
		return errors.New("memory capture run already exists")
	}
	manifest.InputSnapshot = append([]byte(nil), manifest.InputSnapshot...)
	manifest.Sources = append([]store.SourceSpec(nil), manifest.Sources...)
	c := &memoryCycle{manifest: manifest, summary: store.CycleSummary{RunID: manifest.RunID, Mode: "mock", State: "BUILDING", AsOf: manifest.AsOf.UTC(), StartedAt: manifest.StartedAt.UTC()}}
	seen := map[string]bool{}
	for _, src := range manifest.Sources {
		key := src.Name + "\x00" + src.Provider + "\x00" + src.AccountRef
		if src.Name == "" || src.Provider == "" || seen[key] {
			return errors.New("invalid synthetic source manifest")
		}
		seen[key] = true
		c.progress = append(c.progress, store.SourceProgress{Source: src.Name, Provider: src.Provider, AccountRef: src.AccountRef, Required: src.Required})
	}
	sort.Slice(c.progress, func(i, j int) bool {
		a, b := c.progress[i], c.progress[j]
		return a.Source+"\x00"+a.Provider+"\x00"+a.AccountRef < b.Source+"\x00"+b.Provider+"\x00"+b.AccountRef
	})
	m.cycles[manifest.RunID] = c
	m.order = append(m.order, manifest.RunID)
	return nil
}

func (m *MemoryRepository) Progress(ctx context.Context, runID string) ([]store.SourceProgress, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	c := m.cycles[runID]
	if c == nil {
		return nil, errors.New("memory capture not found")
	}
	return append([]store.SourceProgress(nil), c.progress...), nil
}

func (m *MemoryRepository) AddPage(ctx context.Context, page store.Page, facts []store.Fact) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if page.ID == "" || page.RunID == "" || page.Provider == "" || page.Source == "" || page.RetrievedAt.IsZero() || !json.Valid(page.Data) {
		return errors.New("invalid synthetic page")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.cycles[page.RunID]
	if c == nil || c.summary.State != "BUILDING" {
		return errors.New("memory capture is not building")
	}
	if page.RetrievedAt.After(c.summary.AsOf) || page.PublishedAt != nil && page.PublishedAt.After(page.RetrievedAt) || page.ObservedAt != nil && page.ObservedAt.After(page.RetrievedAt) || page.Done != (page.NextCursor == "") {
		return errors.New("synthetic page temporal or cursor mismatch")
	}
	var progress *store.SourceProgress
	for i := range c.progress {
		p := &c.progress[i]
		if p.Source == page.Source && p.Provider == page.Provider && p.AccountRef == page.AccountRef {
			progress = p
			break
		}
	}
	if progress == nil || progress.Complete || progress.NextCursor != page.Cursor {
		return errors.New("synthetic page checkpoint mismatch")
	}
	for _, p := range c.pages {
		if p.ID == page.ID {
			return errors.New("duplicate synthetic page")
		}
	}
	prepared := make([]store.Fact, 0, len(facts))
	seenFactIDs := map[string]bool{}
	for _, f := range facts {
		if f.EntityKey == "" || f.Kind == "" || f.Version == "" || f.EffectiveFrom.IsZero() || f.ObservedAt.IsZero() || f.PublishedAt.IsZero() || f.RetrievedAt.IsZero() || !json.Valid(f.Data) || f.PublishedAt.After(f.RetrievedAt) || f.ObservedAt.After(f.RetrievedAt) || f.RetrievedAt.After(page.RetrievedAt) || f.PublishedAt.After(c.summary.AsOf) || f.ObservedAt.After(c.summary.AsOf) || f.EffectiveFrom.After(c.summary.AsOf) || f.EffectiveTo != nil && !f.EffectiveTo.After(f.EffectiveFrom) || f.Provider != page.Provider || f.Source != page.Source || f.AccountRef != page.AccountRef {
			return errors.New("invalid synthetic fact")
		}
		f.PageID, f.RunID = page.ID, page.RunID
		f.ID = store.CanonicalFactID(page.ID, page.Source, f)
		if seenFactIDs[f.ID] {
			return errors.New("duplicate canonical synthetic fact")
		}
		seenFactIDs[f.ID] = true
		prepared = append(prepared, cloneFact(f))
	}
	c.facts = append(c.facts, prepared...)
	c.pages = append(c.pages, clonePage(page))
	progress.NextCursor, progress.Complete = page.NextCursor, page.Done
	progress.PageCount++
	return nil
}

func (m *MemoryRepository) CompleteCycle(ctx context.Context, runID string, at time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.cycles[runID]
	if c == nil || c.summary.State != "BUILDING" || at.IsZero() {
		return errors.New("memory capture not building")
	}
	for _, p := range c.progress {
		if !p.Complete {
			return errors.New("synthetic source incomplete")
		}
	}
	c.summary.State = "MOCK_ONLY"
	t := at.UTC()
	c.summary.CompletedAt = &t
	return nil
}

func (m *MemoryRepository) FailCycle(ctx context.Context, runID string, failure store.Failure) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.cycles[runID]
	if c == nil || c.summary.State != "BUILDING" || failure.Code == "" {
		return errors.New("memory capture not building")
	}
	c.summary.State, c.summary.FailureCode = "FAILED", failure.Code
	t := failure.At.UTC()
	c.summary.CompletedAt = &t
	return nil
}

func (m *MemoryRepository) LatestStatus(ctx context.Context) (store.CycleStatus, error) {
	if err := ctx.Err(); err != nil {
		return store.CycleStatus{}, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(m.order) == 0 {
		return store.CycleStatus{}, errors.New("no memory capture")
	}
	latest := m.cycles[m.order[len(m.order)-1]]
	out := store.CycleStatus{Latest: cloneSummary(latest.summary), SourceCount: len(latest.progress)}
	for _, p := range latest.progress {
		if p.Complete {
			out.CompleteSourceCount++
		}
	}
	for i := len(m.order) - 1; i >= 0; i-- {
		c := m.cycles[m.order[i]]
		if out.LastComplete == nil && c.summary.State == "MOCK_ONLY" {
			s := cloneSummary(c.summary)
			out.LastComplete = &s
			out.LastCompleteStale = time.Since(s.AsOf) > 24*time.Hour
		}
		if out.LatestFailure == nil && c.summary.State == "FAILED" {
			s := cloneSummary(c.summary)
			out.LatestFailure = &s
		}
	}
	return out, nil
}

func (m *MemoryRepository) Capture(ctx context.Context, runID string) (store.CaptureRecord, error) {
	if err := ctx.Err(); err != nil {
		return store.CaptureRecord{}, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	c := m.cycles[runID]
	if c == nil || c.summary.State != "MOCK_ONLY" {
		return store.CaptureRecord{}, errors.New("completed synthetic capture not found")
	}
	return store.CaptureRecord{Cycle: cloneSummary(c.summary), InputSHA256: c.manifest.InputSHA256, EngineVersion: c.manifest.EngineVersion, ConfigSHA256: c.manifest.ConfigSHA256}, nil
}

func (m *MemoryRepository) RawPages(ctx context.Context, runID string) ([]store.Page, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	c := m.cycles[runID]
	if c == nil {
		return nil, errors.New("memory capture not found")
	}
	out := make([]store.Page, len(c.pages))
	for i, p := range c.pages {
		out[i] = clonePage(p)
	}
	return out, nil
}

func (m *MemoryRepository) Replay(ctx context.Context, runID string) ([]store.Fact, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	c := m.cycles[runID]
	if c == nil || c.summary.State != "MOCK_ONLY" {
		return nil, errors.New("completed synthetic capture not found")
	}
	out := make([]store.Fact, len(c.facts))
	for i, f := range c.facts {
		out[i] = cloneFact(f)
	}
	return store.StableFacts(out), nil
}

func (m *MemoryRepository) Export(ctx context.Context, runID string) (MemoryBundle, error) {
	if err := ctx.Err(); err != nil {
		return MemoryBundle{}, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	c := m.cycles[runID]
	if c == nil || c.summary.State != "MOCK_ONLY" || c.manifest.Mode != "mock" {
		return MemoryBundle{}, errors.New("completed synthetic capture not found")
	}
	b := MemoryBundle{Manifest: c.manifest, Summary: cloneSummary(c.summary), Progress: append([]store.SourceProgress(nil), c.progress...)}
	b.Manifest.InputSnapshot = append([]byte(nil), c.manifest.InputSnapshot...)
	b.Manifest.Sources = append([]store.SourceSpec(nil), c.manifest.Sources...)
	for _, p := range c.pages {
		b.Pages = append(b.Pages, clonePage(p))
	}
	for _, f := range c.facts {
		b.Facts = append(b.Facts, cloneFact(f))
	}
	return b, nil
}

func (m *MemoryRepository) Import(ctx context.Context, b MemoryBundle) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if b.Manifest.Mode != "mock" || b.Summary.Mode != "mock" || b.Summary.State != "MOCK_ONLY" || b.Summary.RunID == "" || b.Summary.RunID != b.Manifest.RunID || !b.Summary.AsOf.Equal(b.Manifest.AsOf) || b.Summary.CompletedAt == nil || hash(b.Manifest.InputSnapshot) != b.Manifest.InputSHA256 || len(b.Progress) != len(b.Manifest.Sources) {
		return errors.New("invalid synthetic replay bundle")
	}
	progress := make(map[string]bool, len(b.Progress))
	for _, p := range b.Progress {
		key := p.Source + "\x00" + p.Provider + "\x00" + p.AccountRef
		if !p.Complete || progress[key] {
			return errors.New("incomplete or duplicate replay source")
		}
		progress[key] = true
	}
	for _, source := range b.Manifest.Sources {
		if !progress[source.Name+"\x00"+source.Provider+"\x00"+source.AccountRef] {
			return errors.New("replay source manifest mismatch")
		}
	}
	pageIDs := map[string]bool{}
	for _, p := range b.Pages {
		if p.ID == "" || pageIDs[p.ID] || p.RunID != b.Summary.RunID || !json.Valid(p.Data) || p.RetrievedAt.After(b.Summary.AsOf) || p.RetrievedAt.IsZero() || !progress[p.Source+"\x00"+p.Provider+"\x00"+p.AccountRef] {
			return errors.New("invalid replay page")
		}
		pageIDs[p.ID] = true
	}
	seenFactIDs := map[string]bool{}
	for _, f := range b.Facts {
		if f.ID == "" || f.RunID != b.Summary.RunID || !pageIDs[f.PageID] || !json.Valid(f.Data) || f.PublishedAt.After(b.Summary.AsOf) || f.ObservedAt.After(b.Summary.AsOf) || f.RetrievedAt.After(b.Summary.AsOf) || f.EffectiveFrom.After(b.Summary.AsOf) {
			return errors.New("invalid replay fact")
		}
		if f.ID != store.CanonicalFactID(f.PageID, f.Source, f) || seenFactIDs[f.ID] {
			return errors.New("replay fact ID does not match canonical bytes")
		}
		seenFactIDs[f.ID] = true
	}
	copyBundle := MemoryBundle{Manifest: b.Manifest, Summary: cloneSummary(b.Summary), Progress: append([]store.SourceProgress(nil), b.Progress...)}
	copyBundle.Manifest.InputSnapshot = append([]byte(nil), b.Manifest.InputSnapshot...)
	copyBundle.Manifest.Sources = append([]store.SourceSpec(nil), b.Manifest.Sources...)
	for _, p := range b.Pages {
		copyBundle.Pages = append(copyBundle.Pages, clonePage(p))
	}
	for _, f := range b.Facts {
		copyBundle.Facts = append(copyBundle.Facts, cloneFact(f))
	}
	cycle := &memoryCycle{manifest: copyBundle.Manifest, summary: copyBundle.Summary, progress: copyBundle.Progress, pages: copyBundle.Pages, facts: copyBundle.Facts}
	temporary := NewMemoryRepository()
	temporary.cycles[b.Summary.RunID] = cycle
	temporary.order = []string{b.Summary.RunID}
	if err := (Runner{Store: temporary}).ValidateReplay(ctx, b.Summary.RunID); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.cycles[b.Summary.RunID]; ok {
		return errors.New("replay bundle already imported")
	}
	m.cycles[b.Summary.RunID] = cycle
	m.order = append(m.order, b.Summary.RunID)
	return nil
}
