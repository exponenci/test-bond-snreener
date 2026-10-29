package app

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/config"
	"github.com/sigaziev/bond-screener/internal/research/acquire"
	"github.com/sigaziev/bond-screener/internal/store"
)

func memoFixture(reader portfolioReaderFixture, evidence *acquire.Store) MemoService {
	reader.capture.InputSHA256 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	when := fixtureDate("2026-10-28T10:00:00Z")
	reader.facts = append(reader.facts, fact("memo-account", store.Account, "", "synthetic-memo-account", map[string]string{"account_ref": "synthetic-memo-account"}, when))
	reader.progress = append(reader.progress, store.SourceProgress{Source: "positions", AccountRef: "synthetic-memo-account", Complete: true}, store.SourceProgress{Source: "pending_orders", AccountRef: "synthetic-memo-account", Complete: true})
	cfg := config.Config{DecisionHorizon: "2027-12-31", CommissionBPS: 4, EstimatedIncomeTaxBPS: 1500}
	portfolio := PortfolioService{Reader: reader}
	screen := ScreenerService{Reader: reader, Config: cfg}
	research := DossierService{Reader: reader, Evidence: evidence}
	proposal := ProposalService{Portfolio: portfolio, Screen: screen, Research: research, DecisionHorizon: cfg.DecisionHorizon}
	return MemoService{Portfolio: portfolio, Screen: screen, Research: research, Proposal: proposal}
}

func TestMemoPinnedSyntheticAndReproducible(t *testing.T) {
	reader := issuerReader(fixtureDate("2026-10-29T00:00:00Z"))
	s := memoFixture(reader, NewSyntheticEvidence())
	a, err := s.Generate(context.Background(), "", "issuer-corp-1")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Generate(context.Background(), reader.capture.Cycle.RunID, "issuer-corp-1")
	if err != nil || !reflect.DeepEqual(a, b) {
		t.Fatalf("latest and pinned memo differ: %v", err)
	}
	if a.CaptureRunID != reader.capture.Cycle.RunID || a.Pack.CaptureRunID != a.CaptureRunID || a.InputSHA256 != a.Pack.Hash || a.Result.PackHash != a.Pack.Hash || a.ResultSHA256 == "" || !a.Synthetic || a.Result.Action == "BUY" || a.Result.Action == "SELL" {
		t.Fatalf("unsafe memo provenance/action: %+v", a)
	}
	if len(a.Pack.Facts) == 0 || len(a.Pack.Sources) == 0 {
		t.Fatal("verified synthetic source claims were lost")
	}
	if _, err := s.Generate(context.Background(), "", ""); err == nil {
		t.Fatal("missing issuer accepted")
	}
}

func TestMemoMetadataOnlySourceCannotSupportClaim(t *testing.T) {
	reader := issuerReader(fixtureDate("2026-10-29T00:00:00Z"))
	evidence := acquire.NewStore()
	pub := fixtureDate("2026-08-15T00:00:00Z")
	artifact := acquire.Artifact{ID: "metadata-only", IssuerRef: "issuer-corp-1", Source: "hypothetical-fixture", URL: "fixture://hypothetical/metadata-only", RedirectChain: []string{"fixture://hypothetical/metadata-only"}, Method: acquire.DirectDocument, MediaType: "text/plain", SHA256: acquire.ContentSHA256([]byte("not stored")), StorageRef: "fixture:missing", PublishedAt: pub, EffectiveFrom: pub, RetrievedAt: pub.Add(time.Hour), Status: "SYNTHETIC_METADATA_ONLY", Synthetic: true}
	if err := evidence.AddArtifact(artifact); err != nil {
		t.Fatal(err)
	}
	if err := evidence.AddClaim(acquire.Claim{ID: "unsupported-debt", ArtifactID: artifact.ID, IssuerRef: artifact.IssuerRef, Kind: "FINANCIAL_DEBT", Period: "2025-07-01/2026-06-30", Value: "100000000", Unit: "RUB_KOPECKS_IFRS", Location: "line 1", Method: "SYNTHETIC_STRUCTURED", Status: "VERIFIED_SYNTHETIC", PublishedAt: pub, EffectiveFrom: pub, RetrievedAt: pub.Add(time.Hour), Synthetic: true}); err != nil {
		t.Fatal(err)
	}
	report, err := memoFixture(reader, evidence).Generate(context.Background(), "", "issuer-corp-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Pack.Sources) != 0 || len(report.Pack.Facts) != 0 || report.Result.Action != "ABSTAIN" {
		t.Fatalf("unretrievable evidence reached memo: %+v", report)
	}
}

func TestMemoRejectsMismatchedDependencySnapshots(t *testing.T) {
	reader := issuerReader(fixtureDate("2026-10-29T00:00:00Z"))
	s := memoFixture(reader, NewSyntheticEvidence())
	s.Proposal.Research.Evidence = acquire.NewStore()
	if _, err := s.Generate(context.Background(), "", "issuer-corp-1"); err == nil {
		t.Fatal("proposal from a different evidence set was accepted")
	}
	s = memoFixture(reader, NewSyntheticEvidence())
	s.Screen.Config.DecisionHorizon = "2028-12-31"
	if _, err := s.Generate(context.Background(), "", "issuer-corp-1"); err == nil {
		t.Fatal("screen from a different horizon was accepted")
	}
}

func TestMemoDoesNotDefaultMockModelForLiveCapture(t *testing.T) {
	reader := issuerReader(fixtureDate("2026-10-29T00:00:00Z"))
	reader.capture.Cycle.Mode = "live"
	if _, err := memoFixture(reader, NewSyntheticEvidence()).Generate(context.Background(), "", "issuer-corp-1"); err == nil {
		t.Fatal("live capture received a mock memo")
	}
}
