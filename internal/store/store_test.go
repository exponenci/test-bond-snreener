package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func moment(s string) time.Time {
	return time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC).Add(mustDuration(s))
}

func mustDuration(s string) time.Duration {
	d, err := time.ParseDuration(s)
	if err != nil {
		panic(err)
	}
	return d
}

func testManifest(id string, start time.Time) Manifest {
	snapshot := []byte(`{"schema_version":1,"mode":"mock"}`)
	h := sha256.Sum256(snapshot)
	return Manifest{RunID: id, AsOf: start, StartedAt: start, Mode: "mock", InputSnapshot: snapshot,
		InputSHA256: hex.EncodeToString(h[:]), ConfigSHA256: strings.Repeat("a", 64), EngineVersion: "m1-test",
		Sources: []SourceSpec{{Name: "synthetic-broker", Provider: "synthetic-provider", AccountRef: "synthetic-account-1", Required: true}}}
}

func testFact(value string, published, retrieved time.Time) Fact {
	return Fact{Kind: Instrument, EntityKey: "bond-1", Version: "v1", EffectiveFrom: moment("0h"),
		ObservedAt: published, PublishedAt: published, RetrievedAt: retrieved,
		Provider: "synthetic-provider", AccountRef: "synthetic-account-1",
		Data: []byte(fmt.Sprintf(`{"synthetic":true,"value":%q}`, value))}
}

func testPage(id, run, cursor, next string, retrieved time.Time, done bool) Page {
	return Page{ID: id, RunID: run, Source: "synthetic-broker", AccountRef: "synthetic-account-1",
		Provider:   "synthetic-provider",
		RequestKey: "instruments", Cursor: cursor, NextCursor: next, SchemaVersion: "v1", Data: []byte(`{"synthetic":true}`),
		RetrievedAt: retrieved, Done: done}
}

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("BOND_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set BOND_TEST_DATABASE_URL to run native PostgreSQL integration tests")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	if err := db.PingContext(context.Background()); err != nil {
		db.Close()
		t.Fatal(err)
	}
	schema := fmt.Sprintf("m1_store_test_%d", time.Now().UnixNano())
	if _, err := db.Exec(`CREATE SCHEMA ` + schema); err != nil {
		db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Exec(`SET search_path TO public`)
		_, _ = db.Exec(`DROP SCHEMA ` + schema + ` CASCADE`)
		_ = db.Close()
	})
	if _, err := db.Exec(`SET search_path TO ` + schema); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"0001_foundation.up.sql", "0002_ingestion.up.sql", "0003_portfolio_analysis.up.sql", "0004_market_sources.up.sql"} {
		body, err := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(body)); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
	return db
}

func TestLocalValidationAndFactIdentity(t *testing.T) {
	s := New(nil)
	m := testManifest("local", moment("24h"))
	m.InputSHA256 = strings.Repeat("0", 64)
	if err := s.StartCycle(context.Background(), m); err == nil {
		t.Fatal("incorrect manifest checksum accepted")
	}
	p := testPage("local-page", "local", "", "", moment("25h"), true)
	f := testFact("one", moment("2h"), moment("25h"))
	if got := factID(p.ID, p.Source, f); got != factID(p.ID, p.Source, f) {
		t.Fatal("fact identity is unstable")
	}
	changed := f
	changed.Data = []byte(`{"value":"two"}`)
	if factID(p.ID, p.Source, f) == factID(p.ID, p.Source, changed) {
		t.Fatal("fact identity ignored content change")
	}
	f.PublishedAt = time.Time{}
	if err := s.AddPage(context.Background(), p, []Fact{f}); err == nil {
		t.Fatal("unknown publication time accepted")
	}
}

func TestManifestCheckpointAndReplay(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	s := New(db)
	m := testManifest("cycle-1", moment("24h"))
	if err := s.StartCycle(ctx, m); err != nil {
		t.Fatal(err)
	}
	if err := s.StartCycle(ctx, m); err != nil {
		t.Fatalf("same manifest should resume: %v", err)
	}
	changed := m
	changed.Sources = []SourceSpec{{Name: "different", Provider: "synthetic-provider", Required: true}}
	if err := s.StartCycle(ctx, changed); err == nil {
		t.Fatal("changed source manifest accepted")
	}
	if err := s.CompleteCycle(ctx, m.RunID, moment("30h")); err == nil {
		t.Fatal("incomplete required source accepted")
	}
	p1 := testPage("page-1", m.RunID, "", "cursor-2", moment("25h"), false)
	bad := testFact("bad", moment("2h"), moment("25h"))
	bad.Data = []byte("invalid-json")
	if err := s.AddPage(ctx, p1, []Fact{bad}); err == nil {
		t.Fatal("invalid canonical fact accepted")
	}
	progress, err := s.Progress(ctx, m.RunID)
	if err != nil || len(progress) != 1 || progress[0].PageCount != 0 || progress[0].NextCursor != "" {
		t.Fatalf("checkpoint advanced on error: %+v %v", progress, err)
	}
	if err := s.AddPage(ctx, p1, []Fact{testFact("original", moment("2h"), moment("25h"))}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddPage(ctx, p1, []Fact{testFact("original", moment("2h"), moment("25h"))}); err != nil {
		t.Fatalf("idempotent page: %v", err)
	}
	progress, err = s.Progress(ctx, m.RunID)
	if err != nil || progress[0].PageCount != 1 || progress[0].NextCursor != "cursor-2" {
		t.Fatalf("wrong checkpoint after duplicate: %+v %v", progress, err)
	}
	p2 := testPage("page-2", m.RunID, "cursor-2", "", moment("26h"), true)
	if err := s.AddPage(ctx, p2, nil); err != nil {
		t.Fatal(err)
	}
	progress, err = s.Progress(ctx, m.RunID)
	if err != nil || progress[0].PageCount != 2 || !progress[0].Complete {
		t.Fatalf("source not complete: %+v %v", progress, err)
	}
	if err := s.CompleteCycle(ctx, m.RunID, moment("30h")); err != nil {
		t.Fatal(err)
	}
	status, err := s.LatestStatus(ctx)
	if err != nil || status.Latest.State != "MOCK_ONLY" || status.Latest.DecisionReady || status.Latest.RecommendationsAllowed || status.LastComplete == nil {
		t.Fatalf("unsafe completion status: %+v %v", status, err)
	}
	raw, err := s.RawPages(ctx, m.RunID)
	if err != nil || len(raw) != 2 || string(raw[0].Data) != string(p1.Data) || !raw[1].Done {
		t.Fatalf("raw replay mismatch: %+v %v", raw, err)
	}
	facts, err := s.Replay(ctx, m.RunID)
	if err != nil || len(facts) != 1 || string(facts[0].Data) != string(testFact("original", moment("2h"), moment("25h")).Data) {
		t.Fatalf("fact replay mismatch: %+v %v", facts, err)
	}
	if _, err := db.Exec(`UPDATE raw_pages SET payload='changed' WHERE page_id='page-1'`); err == nil {
		t.Fatal("raw evidence was mutable")
	}
	if _, err := db.Exec(`DELETE FROM canonical_facts WHERE fact_id=$1`, facts[0].ID); err == nil {
		t.Fatal("canonical fact was mutable")
	}
}

func TestRepeatedCaptureDeduplicatesOnlyIdenticalFacts(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	s := New(db)
	for i, value := range []string{"same", "same", "conflict"} {
		id := fmt.Sprintf("repeated-%d", i)
		m := testManifest(id, moment(fmt.Sprintf("%dh", 24+i*24)))
		if err := s.StartCycle(ctx, m); err != nil {
			t.Fatal(err)
		}
		p := testPage("page-"+id, id, "", "", moment("25h"), true)
		if err := s.AddPage(ctx, p, []Fact{testFact(value, moment("2h"), moment("25h"))}); err != nil {
			t.Fatal(err)
		}
		if err := s.CompleteCycle(ctx, id, moment(fmt.Sprintf("%dh", 26+i*24))); err != nil {
			t.Fatal(err)
		}
		facts, err := s.AsKnownAt(ctx, moment(fmt.Sprintf("%dh", 27+i*24)), moment("27h"), Instrument)
		if err != nil {
			t.Fatal(err)
		}
		want := 1
		if i == 2 {
			want = 2 // Equal source times with different content remain visible.
		}
		if len(facts) != want {
			t.Fatalf("cycle %d yielded %d facts; want %d", i, len(facts), want)
		}
	}
}

func TestAccountLocalKeysAndProviderIdentityRemainSeparate(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	s := New(db)
	m := testManifest("scope-accounts", moment("24h"))
	m.Sources = []SourceSpec{{Name: "cash", Provider: "synthetic-provider", AccountRef: "synthetic-account-1", Required: true}, {Name: "cash", Provider: "synthetic-provider", AccountRef: "synthetic-account-2", Required: true}}
	if err := s.StartCycle(ctx, m); err != nil {
		t.Fatal(err)
	}
	for i, account := range []string{"synthetic-account-1", "synthetic-account-2"} {
		p := testPage(fmt.Sprintf("scope-page-%d", i), m.RunID, "", "", moment("25h"), true)
		p.Source, p.AccountRef = "cash", account
		f := testFact(fmt.Sprintf("%d", i), moment(fmt.Sprintf("%dh", 2+i)), moment("25h"))
		f.Kind, f.EntityKey, f.AccountRef = Cash, "RUB", account
		facts := []Fact{f}
		if i == 0 {
			facts = append(facts, testFact("first-provider", moment("2h"), moment("25h")))
		}
		if err := s.AddPage(ctx, p, facts); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CompleteCycle(ctx, m.RunID, moment("26h")); err != nil {
		t.Fatal(err)
	}
	facts, err := s.AsKnownAt(ctx, moment("30h"), moment("30h"), Cash)
	if err != nil || len(facts) != 2 || facts[0].AccountRef == facts[1].AccountRef {
		t.Fatalf("account-local keys collapsed: %+v %v", facts, err)
	}
	m2 := testManifest("scope-provider", moment("48h"))
	m2.Sources = []SourceSpec{{Name: "synthetic-broker", Provider: "second-provider", AccountRef: "synthetic-account-1", Required: true}}
	if err := s.StartCycle(ctx, m2); err != nil {
		t.Fatal(err)
	}
	p := testPage("provider-page", m2.RunID, "", "", moment("49h"), true)
	p.Provider = "second-provider"
	f := testFact("second", moment("3h"), moment("49h"))
	f.Provider = p.Provider
	if err := s.AddPage(ctx, p, []Fact{f}); err != nil {
		t.Fatal(err)
	}
	if err := s.CompleteCycle(ctx, m2.RunID, moment("50h")); err != nil {
		t.Fatal(err)
	}
	providerFacts, err := s.AsKnownAt(ctx, moment("55h"), moment("55h"), Instrument)
	if err != nil || len(providerFacts) != 2 || providerFacts[0].Provider == providerFacts[1].Provider {
		t.Fatalf("provider evidence collapsed: %+v %v", providerFacts, err)
	}
}

func TestTwoProvidersShareResourceWithoutSharingCheckpoint(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	s := New(db)
	m := testManifest("same-cycle-providers", moment("24h"))
	m.Sources = []SourceSpec{
		{Name: "prices", Provider: "synthetic-broker", Required: true},
		{Name: "prices", Provider: "synthetic-exchange", Required: true},
	}
	if err := s.StartCycle(ctx, m); err != nil {
		t.Fatal(err)
	}
	for i, provider := range []string{"synthetic-broker", "synthetic-exchange"} {
		p := testPage(fmt.Sprintf("provider-shared-page-%d", i), m.RunID, "", "", moment("25h"), true)
		p.Source, p.Provider, p.AccountRef, p.RequestKey = "prices", provider, "", "prices"
		f := testFact(provider, moment("2h"), moment("25h"))
		f.Kind, f.Provider, f.AccountRef = Price, provider, ""
		if err := s.AddPage(ctx, p, []Fact{f}); err != nil {
			t.Fatal(err)
		}
	}
	progress, err := s.Progress(ctx, m.RunID)
	if err != nil || len(progress) != 2 || !progress[0].Complete || !progress[1].Complete || progress[0].Provider == progress[1].Provider {
		t.Fatalf("providers shared progress: %+v %v", progress, err)
	}
	if err := s.CompleteCycle(ctx, m.RunID, moment("26h")); err != nil {
		t.Fatal(err)
	}
	facts, err := s.AsKnownAt(ctx, moment("30h"), moment("30h"), Price)
	if err != nil || len(facts) != 2 {
		t.Fatalf("providers collapsed canonical facts: %+v %v", facts, err)
	}
}

func TestPointInTimeExcludesLateCorrectionsAndFailedCycles(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	s := New(db)
	m1 := testManifest("cycle-old", moment("24h"))
	if err := s.StartCycle(ctx, m1); err != nil {
		t.Fatal(err)
	}
	old := testFact("old", moment("2h"), moment("25h"))
	if err := s.AddPage(ctx, testPage("page-old", m1.RunID, "", "", moment("25h"), true), []Fact{old}); err != nil {
		t.Fatal(err)
	}
	if facts, err := s.AsKnownAt(ctx, moment("28h"), moment("28h"), Instrument); err != nil || len(facts) != 0 {
		t.Fatalf("building cycle leaked: %+v %v", facts, err)
	}
	if err := s.CompleteCycle(ctx, m1.RunID, moment("30h")); err != nil {
		t.Fatal(err)
	}
	if facts, err := s.AsKnownAt(ctx, moment("28h"), moment("28h"), Instrument); err != nil || len(facts) != 0 {
		t.Fatalf("future completion leaked: %+v %v", facts, err)
	}
	m2 := testManifest("cycle-correction", moment("72h"))
	if err := s.StartCycle(ctx, m2); err != nil {
		t.Fatal(err)
	}
	correction := testFact("corrected", moment("50h"), moment("73h"))
	if err := s.AddPage(ctx, testPage("page-correction", m2.RunID, "", "", moment("73h"), true), []Fact{correction}); err != nil {
		t.Fatal(err)
	}
	if err := s.CompleteCycle(ctx, m2.RunID, moment("75h")); err != nil {
		t.Fatal(err)
	}
	before, err := s.AsKnownAt(ctx, moment("40h"), moment("40h"), Instrument)
	if err != nil || len(before) != 1 || string(before[0].Data) != string(old.Data) {
		t.Fatalf("wrong historical fact: %+v %v", before, err)
	}
	after, err := s.AsKnownAt(ctx, moment("80h"), moment("80h"), Instrument)
	if err != nil || len(after) != 1 || string(after[0].Data) != string(correction.Data) {
		t.Fatalf("correction invisible: %+v %v", after, err)
	}
	m3 := testManifest("cycle-failed", moment("90h"))
	if err := s.StartCycle(ctx, m3); err != nil {
		t.Fatal(err)
	}
	failed := testFact("failed", moment("88h"), moment("91h"))
	if err := s.AddPage(ctx, testPage("page-failed", m3.RunID, "", "", moment("91h"), true), []Fact{failed}); err != nil {
		t.Fatal(err)
	}
	if err := s.FailCycle(ctx, m3.RunID, Failure{Code: "SYNTHETIC_FAILURE", At: moment("92h")}); err != nil {
		t.Fatal(err)
	}
	last, err := s.AsKnownAt(ctx, moment("100h"), moment("100h"), Instrument)
	if err != nil || len(last) != 1 || string(last[0].Data) != string(correction.Data) {
		t.Fatalf("failed cycle leaked: %+v %v", last, err)
	}
	status, err := s.LatestStatus(ctx)
	if err != nil || status.Latest.State != "FAILED" || status.LastComplete == nil || status.LastComplete.RunID != m2.RunID || status.LatestFailure == nil {
		t.Fatalf("failure erased last complete cycle: %+v %v", status, err)
	}
}

func TestIdentifierValidityAndAmbiguity(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	s := New(db)
	m := testManifest("cycle-identifiers", moment("24h"))
	if err := s.StartCycle(ctx, m); err != nil {
		t.Fatal(err)
	}
	f := testFact("mapping", moment("2h"), moment("25h"))
	f.Kind, f.EntityKey, f.IdentifierType, f.IdentifierValue, f.MappedInstrumentKey = Identifier, "ISIN:SYNTHETIC001", "ISIN", "SYNTHETIC001", "bond-1"
	end := moment("48h")
	f.EffectiveTo = &end
	if err := s.AddPage(ctx, testPage("page-identifiers", m.RunID, "", "", moment("25h"), true), []Fact{f}); err != nil {
		t.Fatal(err)
	}
	if err := s.CompleteCycle(ctx, m.RunID, moment("26h")); err != nil {
		t.Fatal(err)
	}
	got, err := s.ResolveIdentifier(ctx, moment("30h"), moment("30h"), "ISIN", "SYNTHETIC001")
	if err != nil || got != "bond-1" {
		t.Fatalf("valid identifier not resolved: %q %v", got, err)
	}
	if _, err := s.ResolveIdentifier(ctx, moment("50h"), moment("50h"), "ISIN", "SYNTHETIC001"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expired mapping visible: %v", err)
	}
	m2 := testManifest("cycle-conflict", moment("30h"))
	if err := s.StartCycle(ctx, m2); err != nil {
		t.Fatal(err)
	}
	conflict := f
	conflict.EntityKey = "ISIN:SYNTHETIC001:other"
	conflict.MappedInstrumentKey = "bond-2"
	conflict.RetrievedAt = moment("31h")
	if err := s.AddPage(ctx, testPage("page-conflict", m2.RunID, "", "", moment("31h"), true), []Fact{conflict}); err != nil {
		t.Fatal(err)
	}
	if err := s.CompleteCycle(ctx, m2.RunID, moment("32h")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResolveIdentifier(ctx, moment("40h"), moment("40h"), "ISIN", "SYNTHETIC001"); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("conflicting mapping accepted: %v", err)
	}
}
