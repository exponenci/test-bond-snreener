package ingest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/connectors"
	"github.com/sigaziev/bond-screener/internal/store"
)

func TestMemoryRepositoryAtomicityAndImmutableBoundaries(t *testing.T) {
	ctx := context.Background()
	asOf := time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC)
	snapshot := []byte(`{"synthetic":true}`)
	m := NewMemoryRepository()
	manifest := store.Manifest{RunID: "r1", Mode: "mock", AsOf: asOf, StartedAt: asOf, InputSnapshot: snapshot, InputSHA256: hash(snapshot), Sources: []store.SourceSpec{{Name: "fixture", Provider: "synthetic", Required: true}}}
	if err := m.StartCycle(ctx, manifest); err != nil {
		t.Fatal(err)
	}
	snapshot[2] = 'X'
	manifest.Sources[0].Name = "mutated"
	page := store.Page{ID: "p1", RunID: "r1", Source: "fixture", Provider: "synthetic", RequestKey: "fixture", SchemaVersion: "test", Data: []byte(`{"value":1}`), RetrievedAt: asOf, Done: true}
	fact := store.Fact{Kind: store.Issuer, EntityKey: "issuer", Version: "1", EffectiveFrom: asOf.Add(-time.Hour), ObservedAt: asOf.Add(-time.Hour), PublishedAt: asOf.Add(-time.Hour), RetrievedAt: asOf, Data: []byte(`{"name":"synthetic"}`), Source: "fixture", Provider: "synthetic"}
	bad := fact
	bad.Data = []byte(`not-json`)
	if err := m.AddPage(ctx, page, []store.Fact{fact, bad}); err == nil {
		t.Fatal("later invalid fact must reject entire page")
	}
	progress, err := m.Progress(ctx, "r1")
	if err != nil || progress[0].PageCount != 0 {
		t.Fatalf("partial page committed: %+v, %v", progress, err)
	}
	if err := m.AddPage(ctx, page, []store.Fact{fact}); err != nil {
		t.Fatal(err)
	}
	page.Data[2] = 'X'
	fact.Data[2] = 'X'
	if err := m.CompleteCycle(ctx, "r1", asOf); err != nil {
		t.Fatal(err)
	}
	pages, err := m.RawPages(ctx, "r1")
	if err != nil || string(pages[0].Data) != `{"value":1}` {
		t.Fatalf("raw page mutated: %+v, %v", pages, err)
	}
	facts, err := m.Replay(ctx, "r1")
	if err != nil || string(facts[0].Data) != `{"name":"synthetic"}` {
		t.Fatalf("canonical fact mutated: %+v, %v", facts, err)
	}
	pages[0].Data[2] = 'Z'
	facts[0].Data[2] = 'Z'
	again, _ := m.RawPages(ctx, "r1")
	againFacts, _ := m.Replay(ctx, "r1")
	if string(again[0].Data) != `{"value":1}` || string(againFacts[0].Data) != `{"name":"synthetic"}` {
		t.Fatal("read boundary leaked mutable bytes")
	}
	status, _ := m.LatestStatus(ctx)
	*status.Latest.CompletedAt = asOf.AddDate(99, 0, 0)
	status2, _ := m.LatestStatus(ctx)
	if !status2.Latest.CompletedAt.Equal(asOf) {
		t.Fatal("status leaked mutable completion pointer")
	}

}

func TestMemoryBundleImportFactIDAndAtomicPublication(t *testing.T) {
	ctx := context.Background()
	m := NewMemoryRepository()
	_, err := (Runner{Client: connectors.NewSyntheticClient(), Store: m, SafeConfig: map[string]any{"mode": "mock"}}).Run(ctx, "r1", time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := m.Export(ctx, "r1")
	if err != nil {
		t.Fatal(err)
	}
	forged := bundle
	forged.Facts = append([]store.Fact(nil), bundle.Facts...)
	forged.Facts[0].ID = strings.Repeat("a", 64)
	imported := NewMemoryRepository()
	if err := imported.Import(ctx, forged); err == nil {
		t.Fatal("forged canonical fact ID imported")
	}
	if _, err := imported.Capture(ctx, "r1"); err == nil {
		t.Fatal("failed import became visible")
	}
	if err := imported.Import(ctx, bundle); err != nil {
		t.Fatalf("valid bundle import: %v", err)
	}
}

func TestMemoryRepositoryRejectsFuturePage(t *testing.T) {
	ctx := context.Background()
	asOf := time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC)
	input := []byte(`{}`)
	m := NewMemoryRepository()
	if err := m.StartCycle(ctx, store.Manifest{RunID: "r", Mode: "mock", AsOf: asOf, StartedAt: asOf, InputSnapshot: input, InputSHA256: hash(input), Sources: []store.SourceSpec{{Name: "fixture", Provider: "synthetic", Required: true}}}); err != nil {
		t.Fatal(err)
	}
	p := store.Page{ID: "p", RunID: "r", Source: "fixture", Provider: "synthetic", Data: []byte(`{}`), RetrievedAt: asOf.Add(time.Second), Done: true}
	if err := m.AddPage(ctx, p, nil); err == nil {
		t.Fatal("future retrieval accepted")
	}
}
