package workflow

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/sigaziev/bond-screener/internal/analytics/screener"
	"github.com/sigaziev/bond-screener/internal/app"
	"github.com/sigaziev/bond-screener/internal/ingest"
)

func verifyRecomputed(ctx context.Context, archive RunArchive, repository *ingest.MemoryRepository) error {
	m := archive.Manifest
	p := archive.Package
	check := func(index int, value any) error {
		hash, err := digest(value)
		if err != nil {
			return err
		}
		if hash != p.Stages[index].ResultSHA256 {
			return fmt.Errorf("REPLAY_MISMATCH_%s", stageOrder[index])
		}
		return nil
	}
	capture, err := repository.Capture(ctx, m.RunID)
	if err != nil || capture.Cycle.RunID != m.RunID || !capture.Cycle.AsOf.Equal(m.AsOf) || capture.InputSHA256 != m.CaptureInputSHA256 || capture.ConfigSHA256 != m.ConfigSHA256 {
		return errors.New("REPLAY_CAPTURE_MISMATCH")
	}
	captureStatus, err := repository.LatestStatus(ctx)
	if err != nil {
		return err
	}
	captureStatus.LastCompleteStale = false
	if err := check(0, captureStatus); err != nil {
		return err
	}
	portfolioService := app.PortfolioService{Reader: repository}
	statement, opening, err := rehydrateSyntheticReport(p.Report)
	if err != nil {
		return err
	}
	portfolio, err := portfolioService.SummaryWithReports(ctx, m.RunID, statement, opening, p.Report.RetrievedAt)
	if err != nil {
		return err
	}
	if err := check(1, portfolio); err != nil {
		return err
	}
	screenService := app.ScreenerService{Reader: repository, Config: p.Config.ReplayConfig()}
	screen, err := screenService.Screen(ctx, m.RunID, screener.DefaultFilters())
	if err != nil {
		return err
	}
	screen.AssumptionState = "FROZEN_RUN_CONFIG_ARCHIVED_STAGE"
	if err := check(2, screen); err != nil {
		return err
	}
	research := app.DossierService{Reader: repository, Evidence: app.NewSyntheticEvidence()}
	index, err := research.Index(ctx, m.RunID)
	if err != nil {
		return err
	}
	if err := check(3, index); err != nil {
		return err
	}
	preview, err := app.BuildProposalPreview(portfolio, screen, index, p.Config.DecisionHorizon, nil)
	if err != nil {
		return err
	}
	if err := check(4, preview); err != nil {
		return err
	}
	proposalService := app.ProposalService{Portfolio: portfolioService, Screen: screenService, Research: research, DecisionHorizon: p.Config.DecisionHorizon}
	memoService := app.MemoService{Portfolio: portfolioService, Screen: screenService, Research: research, Proposal: proposalService,
		PinnedPortfolio: &portfolio, PinnedScreen: &screen, PinnedProposal: &preview}
	refs := make([]string, 0, len(index.Dossiers))
	for _, dossier := range index.Dossiers {
		refs = append(refs, dossier.IssuerRef)
	}
	sort.Strings(refs)
	memos := make([]app.MemoReport, 0, len(refs))
	for _, ref := range refs {
		report, err := memoService.Generate(ctx, m.RunID, ref)
		if err != nil {
			return err
		}
		memos = append(memos, report)
	}
	return check(5, memos)
}
