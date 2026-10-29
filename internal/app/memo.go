package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/screener"
	"github.com/sigaziev/bond-screener/internal/research/memo"
)

const MemoServiceVersion = "m6-memo-service-v1"

type MemoService struct {
	Portfolio       PortfolioService
	Screen          ScreenerService
	Research        DossierService
	Proposal        ProposalService
	PinnedPortfolio *PortfolioSnapshot
	PinnedScreen    *ScreenerSnapshot
	PinnedProposal  *ProposalPreview
	Model           memo.Model
	Logger          *slog.Logger
}

type MemoReport struct {
	CaptureRunID string      `json:"capture_run_id"`
	AsOf         time.Time   `json:"as_of"`
	IssuerRef    string      `json:"issuer_ref"`
	Synthetic    bool        `json:"synthetic"`
	Pack         memo.Pack   `json:"pack"`
	Result       memo.Result `json:"result"`
	InputSHA256  string      `json:"input_sha256"`
	ResultSHA256 string      `json:"result_sha256"`
	Version      string      `json:"version"`
}

func (s MemoService) Generate(ctx context.Context, runID, issuerRef string) (MemoReport, error) {
	if issuerRef == "" {
		return MemoReport{}, errors.New("issuer reference required")
	}
	var portfolio PortfolioSnapshot
	if s.PinnedPortfolio != nil {
		if runID != "" && s.PinnedPortfolio.CaptureRunID != runID {
			return MemoReport{}, errors.New("pinned portfolio capture mismatch")
		}
		portfolio = *s.PinnedPortfolio
	} else {
		var err error
		portfolio, err = s.Portfolio.Summary(ctx, runID)
		if err != nil {
			return MemoReport{}, err
		}
	}
	// Pin every dependency to the resolved capture, even when the caller asked for latest.
	resolved := portfolio.CaptureRunID
	dossier, err := s.Research.Dossier(ctx, resolved, issuerRef)
	if err != nil {
		return MemoReport{}, err
	}
	if dossier.CaptureRunID != resolved || !dossier.AsOf.Equal(portfolio.CaptureAsOf) {
		return MemoReport{}, errors.New("memo inputs refer to different captures")
	}
	var proposal ProposalPreview
	if s.PinnedProposal != nil {
		proposal = *s.PinnedProposal
	} else {
		var err error
		proposal, err = s.Proposal.Preview(ctx, resolved)
		if err != nil {
			return MemoReport{}, err
		}
	}
	if proposal.CaptureRunID != resolved || !proposal.AsOf.Equal(portfolio.CaptureAsOf) {
		return MemoReport{}, errors.New("proposal preview refers to a different capture")
	}
	if proposal.CaptureInputSHA256 != portfolio.CaptureInputSHA256 || proposal.PortfolioInputSHA256 != portfolio.AnalysisInputSHA256 || !proposal.PortfolioAnalysisAsOf.Equal(portfolio.AnalysisAsOf) || !slices.Contains(proposal.EvidenceInputSHA256, dossier.EvidenceInputSHA256) {
		return MemoReport{}, errors.New("memo dependencies do not share an input snapshot")
	}
	if !portfolio.Synthetic || !dossier.Synthetic || !proposal.Synthetic {
		return MemoReport{}, errors.New("live memo generation is not validated")
	}
	screenHash := proposal.ScreenInputSHA256
	screenCoverage := "UNAVAILABLE"
	screenGaps := []string{}
	marketItems := []memo.MarketItem{}
	if s.Screen.Reader != nil {
		var screen ScreenerSnapshot
		var screenErr error
		if s.PinnedScreen != nil {
			screen = *s.PinnedScreen
		} else {
			screen, screenErr = s.Screen.Screen(ctx, resolved, screener.DefaultFilters())
		}
		if screenErr != nil {
			screenGaps = append(screenGaps, "SCREEN_LOAD_FAILED")
		} else {
			if screen.CaptureRunID != resolved || screen.AnalysisInputSHA256 != screenHash {
				return MemoReport{}, errors.New("screen and proposal refer to different inputs")
			}
			screenCoverage = screen.CoverageState
			if screen.CoverageState != "COMPLETE" {
				screenGaps = append(screenGaps, "SCREEN_COVERAGE_NOT_VERIFIED")
			}
			for _, row := range screen.Rows {
				if !slices.Contains(dossier.InstrumentRefs, row.InstrumentRef) {
					continue
				}
				item := memo.MarketItem{InstrumentRef: row.InstrumentRef, EligibilityState: "EXCLUDED", ReasonCodes: []string{}}
				if row.Eligible {
					item.EligibilityState = "PROVISIONAL_SCREEN_PASS"
				}
				for _, reason := range row.Reasons {
					item.ReasonCodes = append(item.ReasonCodes, string(reason))
				}
				marketItems = append(marketItems, item)
			}
		}
	} else {
		screenGaps = append(screenGaps, "SCREEN_NOT_CONFIGURED")
	}
	sources := make([]memo.Source, 0, len(dossier.Evidence.Artifacts))
	for _, artifact := range dossier.Evidence.Artifacts {
		_, _, sourceErr := s.Research.Source(ctx, resolved, issuerRef, artifact.ID)
		sources = append(sources, memo.Source{
			ID: artifact.ID, URL: artifact.URL, SHA256: artifact.SHA256,
			PublishedAt: artifact.PublishedAt, EffectiveFrom: artifact.EffectiveFrom,
			EffectiveTo: artifact.EffectiveTo, RetrievedAt: artifact.RetrievedAt,
			Retrievable: sourceErr == nil, Synthetic: artifact.Synthetic,
		})
	}
	facts := make([]memo.Fact, 0, len(dossier.Evidence.Claims))
	for _, claim := range dossier.Evidence.Claims {
		facts = append(facts, memo.Fact{
			ID: claim.ID, SourceID: claim.ArtifactID, IssuerRef: claim.IssuerRef,
			Kind: claim.Kind, Period: claim.Period, Value: claim.Value, Unit: claim.Unit,
			Location: claim.Location, PublishedAt: claim.PublishedAt,
			EffectiveFrom: claim.EffectiveFrom, EffectiveTo: claim.EffectiveTo,
			RetrievedAt: claim.RetrievedAt, Verified: claim.Status == "VERIFIED_SYNTHETIC",
			Synthetic: claim.Synthetic,
		})
	}
	pack, err := memo.BuildPack(memo.PackInput{
		CaptureRunID: resolved, AsOf: portfolio.CaptureAsOf, IssuerRef: issuerRef,
		InstrumentRefs: dossier.InstrumentRefs, CaptureSHA256: portfolio.CaptureInputSHA256,
		ScreenSHA256: screenHash, ProposalSHA256: proposal.ResultSHA256,
		EvidenceSHA256: dossier.EvidenceInputSHA256, DossierVersion: dossier.EngineVersion,
		ScreenVersion: screener.EngineVersion, ProposalVersion: proposal.EngineVersion,
		ScreenCoverageState: screenCoverage, ScreenGaps: screenGaps,
		CoverageState: dossier.CoverageState, ProposalState: proposal.State,
		ProposalGaps: proposal.Gaps, DossierGaps: dossier.Gaps,
		Conflicts: dossier.Conflicts, Sources: sources, Facts: facts, MarketItems: marketItems,
	})
	if err != nil {
		if s.Logger != nil {
			s.Logger.Warn("memo_pack_unavailable", "capture_run_id", resolved, "issuer_ref", issuerRef, "code", "PACK_BUILD_FAILED")
		}
		return MemoReport{}, err
	}
	model := s.Model
	if model == nil {
		model = memo.MockModel{}
	}
	result := memo.Generate(ctx, pack, model)
	report := MemoReport{CaptureRunID: resolved, AsOf: portfolio.CaptureAsOf.UTC(), IssuerRef: issuerRef, Synthetic: portfolio.Synthetic, Pack: pack, Result: result, InputSHA256: pack.Hash, Version: MemoServiceVersion}
	encoded, err := json.Marshal(report)
	if err != nil {
		return MemoReport{}, err
	}
	digest := sha256.Sum256(encoded)
	report.ResultSHA256 = hex.EncodeToString(digest[:])
	if s.Logger != nil {
		s.Logger.Info("synthetic_memo_completed", "capture_run_id", resolved, "issuer_ref", issuerRef, "state", result.State, "validation_codes", result.ValidationCodes, "pack_sha256", pack.Hash, "result_sha256", report.ResultSHA256, "source_count", len(pack.Sources), "fact_count", len(pack.Facts), "gap_count", len(pack.DossierGaps)+len(pack.ScreenGaps)+len(pack.ProposalGaps), "recommendations_allowed", false)
	}
	return report, nil
}
