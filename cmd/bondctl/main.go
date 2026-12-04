package main

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"reflect"
	"sort"
	"sync/atomic"
	"syscall"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/sigaziev/bond-screener/internal/analytics/bond"
	"github.com/sigaziev/bond-screener/internal/analytics/fundcash"
	"github.com/sigaziev/bond-screener/internal/analytics/optimizer"
	"github.com/sigaziev/bond-screener/internal/analytics/policyvariants"
	"github.com/sigaziev/bond-screener/internal/analytics/replay"
	"github.com/sigaziev/bond-screener/internal/analytics/screener"
	"github.com/sigaziev/bond-screener/internal/app"
	"github.com/sigaziev/bond-screener/internal/config"
	"github.com/sigaziev/bond-screener/internal/connectors"
	"github.com/sigaziev/bond-screener/internal/connectors/marketfile"
	"github.com/sigaziev/bond-screener/internal/coverage"
	"github.com/sigaziev/bond-screener/internal/ingest"
	"github.com/sigaziev/bond-screener/internal/policy/riskreview"
	"github.com/sigaziev/bond-screener/internal/store"
	"github.com/sigaziev/bond-screener/internal/web"
	"github.com/sigaziev/bond-screener/internal/workflow"
	"github.com/sigaziev/bond-screener/migrations"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(os.Args[1:], logger); err != nil {
		logger.Error("command_failed", "error", err)
		os.Exit(1)
	}
}

func run(args []string, logger *slog.Logger) error {
	if len(args) == 0 {
		return errors.New("usage: bondctl <short-horizon|short-horizon-check|sandbox-probe|coverage-probe|risk-review-demo|fund-cash-demo|policy-variants-demo|analyze|analysis-status|analysis-runs|analysis-run|analysis-compare|analysis-replay|report-vault-create|report-vault-status|report-vault-preview|report-vault-export|report-vault-restore-check|hypothetical-decision-build|hypothetical-decision|hypothetical-decision-replay|analysis-pause|analysis-resume|run|serve|status|capture-status|capture-resume|capture-replay|portfolio summary|bond analyze|screener|alerts|issuers|issuer dossier|issuer source|issuer retry-plan|proposals|optimizer-demo|dated-optimizer-demo|memo|backtest> [-config path] [-json]")
	}
	command := args[0]
	if command == "sandbox-probe" {
		return runSandboxProbe(args[1:], os.Stdout)
	}
	if (command == "portfolio" || command == "bond" || command == "issuer") && len(args) > 1 {
		command += " " + args[1]
		args = append([]string{command}, args[2:]...)
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	configPath := flags.String("config", "configs/local.example.json", "configuration file")
	marketFile := flags.String("market-file", "", "point-in-time bond trade-bar JSON for short-horizon research")
	signalFile := flags.String("signal-file", "", "saved short-horizon JSON report for later outcome check")
	signalMarketFile := flags.String("signal-market-file", "", "original short-horizon market JSON used to reproduce a saved signal")
	strategyMode := flags.String("strategy", "", "short-horizon strategy override: intraday or swing")
	horizonSessions := flags.Int("horizon-sessions", 0, "short-horizon session count override (1 for intraday; 1-5 for swing)")
	jsonOutput := flags.Bool("json", false, "print JSON output")
	runID := flags.String("run-id", "", "completed capture run ID; defaults to latest")
	leftRunID := flags.String("left-run-id", "", "first pinned full-analysis run for comparison")
	rightRunID := flags.String("right-run-id", "", "second pinned full-analysis run for comparison")
	isin := flags.String("isin", "", "ISIN for bond analysis")
	issuerRef := flags.String("issuer-ref", "", "issuer reference for dossier or review plan")
	artifactID := flags.String("artifact-id", "", "synthetic artifact ID for checksum-verified source view")
	researchSource := flags.String("source", "", "source label for manual retry plan")
	statementFile := flags.String("statement-file", "", "synthetic operation CSV for one-time preview")
	openingFile := flags.String("opening-file", "", "synthetic opening CSV for one-time preview")
	backupFile := flags.String("backup-file", "", "encrypted synthetic report-vault export path; never a report CSV")
	screenCSV := flags.Bool("csv", false, "export displayed screener rows as CSV")
	sortBy := flags.String("sort", "score", "screener sort: score, isin, duration, maturity")
	compare := flags.String("compare", "", "comma-separated ISINs to compare")
	includeExcluded := flags.Bool("include-excluded", true, "show excluded inventory rows")
	currency := flags.String("currency", "RUB", "screener currency filter")
	couponType := flags.String("coupon-type", "FIXED", "screener coupon-type filter")
	ratings := flags.String("ratings", "", "comma-separated accepted rating labels")
	maxMaturityDays := flags.Int64("max-maturity-days", 0, "maximum maturity in days")
	maxDurationYears := flags.Float64("max-duration-years", 0, "maximum modified duration in years")
	maxLotKopecks := flags.Int64("max-lot-kopecks", 0, "maximum one-lot ask cost in kopecks")
	minTurnoverLots := flags.Int64("min-turnover-lots", 0, "minimum window turnover in lots")
	maxZeroTradeDays := flags.Int64("max-zero-trade-days", 19, "maximum zero-trade days in window")
	maxGroupWeightBPS := flags.Int64("max-group-weight-bps", 0, "maximum group weight; requires reconciled portfolio")
	maxQuoteAgeSeconds := flags.Int64("max-quote-age-seconds", 3600, "maximum quote age in seconds")
	maxCurveAgeDays := flags.Int64("max-curve-age-days", 7, "maximum benchmark curve age in days")
	maxLiquidityAgeDays := flags.Int64("max-liquidity-age-days", 7, "maximum liquidity window age in days")
	maxParticipationBPS := flags.Int64("max-participation-bps", 1000, "maximum share of daily traded lots for one-lot liquidation")
	maxLiquidationDays := flags.Int64("max-liquidation-days", 5, "maximum estimated business days to liquidate one lot")
	syntheticFixture := flags.Bool("synthetic-fixture", false, "run only the frozen hypothetical replay fixture")
	fromDate := flags.String("from", "", "hypothetical replay start market date (YYYY-MM-DD)")
	toDate := flags.String("to", "", "hypothetical replay end market date (YYYY-MM-DD)")
	asOfDate := flags.String("as-of", "2026-10-31", "synthetic risk-review inspection date (YYYY-MM-DD, UTC)")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	if command == "short-horizon" {
		if cfg.ShortHorizon == nil || *marketFile == "" {
			return errors.New("short-horizon requires short_horizon config and -market-file")
		}
		settings := *cfg.ShortHorizon
		if *strategyMode != "" {
			settings.Mode = *strategyMode
		}
		if *horizonSessions != 0 {
			settings.HorizonSessions = *horizonSessions
		}
		if err := settings.Validate(); err != nil {
			return err
		}
		report, err := (app.ShortHorizonService{Market: marketfile.Source{Path: *marketFile}, Settings: settings}).Run(context.Background())
		if err != nil {
			return err
		}
		logger.Info("short_horizon_research_completed", "mode", report.Mode, "input_sha256", report.InputSHA256, "bond_count", len(report.Rows), "decision_ready", false)
		if *jsonOutput {
			return json.NewEncoder(os.Stdout).Encode(report)
		}
		if _, err := fmt.Fprintf(os.Stdout, "Short-horizon %s/%d-session research as of %s; expected sessions %v; input %s; decision ready: false\n", report.Mode, report.Settings.HorizonSessions, report.AsOf.Format(time.RFC3339), report.ExpectedSessions, report.InputSHA256); err != nil {
			return err
		}
		for _, row := range report.Rows {
			target := "UNPRICED"
			net := "UNPRICED"
			if row.TargetKopecks != nil {
				target = fmt.Sprint(*row.TargetKopecks)
			}
			if row.EstimatedNetKopecks != nil {
				net = fmt.Sprint(*row.EstimatedNetKopecks)
			}
			if _, err := fmt.Fprintf(os.Stdout, "%s %s target=%s kopecks illustrative-net=%s kopecks visits=%d/%d reasons=%v\n", row.ISIN, row.State, target, net, row.ObservedVisits, row.ValidationSamples, row.Reasons); err != nil {
				return err
			}
			for _, day := range row.SessionTargets {
				value := "UNPRICED"
				net := "UNPRICED"
				if day.TargetKopecks != nil {
					value = fmt.Sprint(*day.TargetKopecks)
				}
				if day.EstimatedNetKopecks != nil {
					net = fmt.Sprint(*day.EstimatedNetKopecks)
				}
				if _, err := fmt.Fprintf(os.Stdout, "  %s target=%s kopecks illustrative-net=%s kopecks visits=%d/%d reasons=%v\n", day.MarketDate, value, net, day.ObservedVisits, day.ValidationSamples, day.Reasons); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if command == "short-horizon-check" {
		if *signalFile == "" || *signalMarketFile == "" || *marketFile == "" {
			return errors.New("short-horizon-check requires -signal-file, -signal-market-file, and -market-file")
		}
		out, err := (app.ShortHorizonOutcomeService{Market: marketfile.Source{Path: *marketFile}, SignalMarket: marketfile.Source{Path: *signalMarketFile}, SavedSignal: marketfile.SignalSource{Path: *signalFile}}).Check(context.Background())
		if err != nil {
			return err
		}
		if *jsonOutput {
			return json.NewEncoder(os.Stdout).Encode(out)
		}
		if _, err := fmt.Fprintf(os.Stdout, "Short-horizon outcome check for signal %s as of %s. Visits do not prove fills.\n", out.SignalInputSHA256, out.ReviewedAsOf.Format(time.RFC3339)); err != nil {
			return err
		}
		for _, row := range out.Rows {
			visit := ""
			if !row.VisitBarAt.IsZero() {
				visit = row.VisitBarAt.Format(time.RFC3339)
			}
			if _, err := fmt.Fprintf(os.Stdout, "%s %s target=%d high=%d sessions=%d visit-bar=%s reason=%s\n", row.ISIN, row.State, row.TargetKopecks, row.MaxHighKopecks, row.ObservedSessions, visit, row.Reason); err != nil {
				return err
			}
			for _, day := range row.SessionOutcomes {
				target := "UNPRICED"
				if day.TargetKopecks != nil {
					target = fmt.Sprint(*day.TargetKopecks)
				}
				dayVisit := ""
				if !day.VisitBarAt.IsZero() {
					dayVisit = day.VisitBarAt.Format(time.RFC3339)
				}
				if _, err := fmt.Fprintf(os.Stdout, "  %s %s target=%s kopecks high=%d visit-bar=%s reasons=%v\n", day.MarketDate, day.State, target, day.MaxHighKopecks, dayVisit, day.Reasons); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if command == "coverage-probe" {
		if cfg.Mode != "mock" || cfg.IngestionBackend == "postgres" || !*syntheticFixture || *runID != "" || *leftRunID != "" || *rightRunID != "" {
			return errors.New("coverage-probe requires native mock mode, -synthetic-fixture, and no capture run ID")
		}
		result, err := coverage.RunSynthetic(context.Background())
		if err != nil {
			return err
		}
		logger.Info("synthetic_coverage_probe_completed", "state", result.State, "manifest_sha256", result.ManifestSHA256, "account_count", result.AccountCount)
		if *jsonOutput {
			return json.NewEncoder(os.Stdout).Encode(result)
		}
		_, err = fmt.Fprintf(os.Stdout, "Synthetic bounded collection: %t; state %s; owner accounts known: %t; decision ready: %t; accounts %d; BASE/ALL bonds %d/%d; manifest %s.\n", result.BoundedCollectionComplete, result.State, result.AllOwnerAccountsKnown, result.DecisionReady, result.AccountCount, result.BaseBondCount, result.AllBondCount, result.ManifestSHA256)
		return err
	}
	if command == "risk-review-demo" {
		if cfg.Mode != "mock" || cfg.IngestionBackend == "postgres" || !*syntheticFixture || *runID != "" || *leftRunID != "" || *rightRunID != "" {
			return errors.New("risk-review-demo requires native mock mode, -synthetic-fixture, and no capture run ID")
		}
		asOf, err := time.Parse("2006-01-02", *asOfDate)
		if err != nil {
			return errors.New("invalid synthetic -as-of date")
		}
		asOf = asOf.Add(24*time.Hour - time.Nanosecond)
		report, err := riskreview.SyntheticReport(asOf)
		if err != nil {
			return err
		}
		logger.Info("synthetic_risk_review_inspected", "version", report.Version, "entry_count", len(report.Entries))
		if !*jsonOutput {
			if _, err := fmt.Fprintln(os.Stdout, "Invented issuer risk review only. A synthetic reviewer is not an authenticated owner; no live blacklist, recommendation, sell instruction, or order is enabled."); err != nil {
				return err
			}
		}
		return json.NewEncoder(os.Stdout).Encode(report)
	}
	if command == "fund-cash-demo" {
		if cfg.Mode != "mock" || cfg.IngestionBackend == "postgres" || !*syntheticFixture || *runID != "" || *leftRunID != "" || *rightRunID != "" {
			return errors.New("fund-cash-demo requires native mock mode, -synthetic-fixture, and no capture run ID")
		}
		report := fundcash.BuildSyntheticReport()
		logger.Info("synthetic_fund_cash_research_completed", "version", report.Version, "scenario_count", len(report.Scenarios))
		if *jsonOutput {
			return json.NewEncoder(os.Stdout).Encode(report)
		}
		_, err = fmt.Fprintln(os.Stdout, "Invented cash versus money-market-fund sensitivities; no real TMON return, quote, recommendation, or order. Tax cases are 15% planning and 17% hypothetical.")
		if err != nil {
			return err
		}
		for _, result := range report.Scenarios {
			if _, err = fmt.Fprintf(os.Stdout, "NAV %d.%02d RUB; fund share %d bp; state %s; purchase gross %d.%02d RUB; hypothetical exit gross %d.%02d RUB; cash after buy %d.%02d RUB; interim/terminal stress %d.%02d/%d.%02d RUB; tax cases %v; reasons %v\n", result.NAVKopecks/100, result.NAVKopecks%100, result.AllocationBPS, result.State, result.CapitalKopecks/100, result.CapitalKopecks%100, result.FundGrossProceedsKopecks/100, result.FundGrossProceedsKopecks%100, result.PostBuyCashKopecks/100, result.PostBuyCashKopecks%100, result.InterimStressLossKopecks/100, result.InterimStressLossKopecks%100, result.TerminalStressLossKopecks/100, result.TerminalStressLossKopecks%100, result.TaxCases, result.ReasonCodes); err != nil {
				return err
			}
		}
		return nil
	}
	if command == "policy-variants-demo" {
		if cfg.Mode != "mock" || cfg.IngestionBackend == "postgres" || !*syntheticFixture || *runID != "" || *leftRunID != "" || *rightRunID != "" {
			return errors.New("policy-variants-demo requires native mock mode, -synthetic-fixture, and no run ID")
		}
		report, err := policyvariants.BuildSyntheticReport()
		if err != nil {
			return err
		}
		logger.Info("synthetic_policy_variants_completed", "version", report.Version, "variant_count", len(report.Results))
		if *jsonOutput {
			return json.NewEncoder(os.Stdout).Encode(report)
		}
		if _, err := fmt.Fprintln(os.Stdout, "Invented policy tradeoffs at 300k and 1.5m RUB. 5% modeled stress is fixed; 15% tax is planning and 17% hypothetical. No real market data, approved policy, recommendation, or order."); err != nil {
			return err
		}
		metric := func(value *int64) string {
			if value == nil {
				return "UNPRICED"
			}
			return fmt.Sprintf("%d", *value)
		}
		for _, r := range report.Results {
			if _, err := fmt.Fprintf(os.Stdout, "NAV %d kopecks | %s | cash %d | duration %d bp-years | interim/terminal loss %s/%s of cap %d | entry turnover %d | invented OFZ increment %d | tax ranking reversal %t | 15%% improvement %s %s %v | 17%% improvement %s %s %v | hypothetical proposal gate %s %v | input %s\n", r.NAVKopecks, r.Variant.Name, r.PostBuyCashKopecks, r.WeightedDurationBPSYears, metric(r.InterimStressLossKopecks), metric(r.TerminalStressLossKopecks), r.StressCapKopecks, r.EntryTurnoverKopecks, r.OFZAlternativeIncrementKopecks, r.TaxRankingReversal, metric(r.TaxCases[0].ImprovementVsOFZKopecks), r.TaxCases[0].ResearchState, r.TaxCases[0].ReasonCodes, metric(r.TaxCases[1].ImprovementVsOFZKopecks), r.TaxCases[1].ResearchState, r.TaxCases[1].ReasonCodes, r.TaxCases[0].ProposalGateState, r.TaxCases[0].ProposalReasonCodes, r.InputSHA256); err != nil {
				return err
			}
		}
		return nil
	}
	if command == "optimizer-demo" {
		if !*syntheticFixture || *runID != "" {
			return errors.New("optimizer-demo requires -synthetic-fixture and does not accept a capture run ID")
		}
		demo, err := app.BuildOptimizerDemo()
		if err != nil {
			return err
		}
		logger.Info("synthetic_optimizer_demo_completed", "input_sha256", demo.Result.InputSHA256, "result_sha256", demo.Result.ResultSHA256, "state", demo.Result.State)
		return writeOptimizerDemo(os.Stdout, demo, *jsonOutput)
	}
	if command == "dated-optimizer-demo" {
		if cfg.Mode != "mock" || cfg.IngestionBackend == "postgres" || !*syntheticFixture || *runID != "" {
			return errors.New("dated-optimizer-demo requires native mock mode, -synthetic-fixture and no capture run ID")
		}
		demo, err := app.BuildDatedOptimizerDemo()
		if err != nil {
			return err
		}
		logger.Info("hypothetical_dated_comparison_completed", "input_sha256", demo.Result.InputSHA256, "result_sha256", demo.Result.ResultSHA256, "state", demo.Result.State)
		if *jsonOutput {
			return json.NewEncoder(os.Stdout).Encode(demo)
		}
		_, err = fmt.Fprintf(os.Stdout, "Hypothetical dated cash-flow research only. As of %s; Moscow horizon %s. State %s; reasons %v. Recommendations and orders disabled. Input %s; result %s.\n", demo.AsOf.Format(time.RFC3339), demo.Horizon.Format("2006-01-02"), demo.Result.State, demo.Result.ReasonCodes, demo.Result.InputSHA256, demo.Result.ResultSHA256)
		return err
	}
	if command == "hypothetical-decision-build" || command == "hypothetical-decision" || command == "hypothetical-decision-replay" {
		if cfg.Mode != "mock" || cfg.IngestionBackend == "postgres" || !*syntheticFixture || *runID == "" || *leftRunID != "" || *rightRunID != "" {
			return errors.New("hypothetical decision requires native mock mode, -synthetic-fixture and explicit -run-id")
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		var decision workflow.SyntheticDecision
		var err error
		if command == "hypothetical-decision-build" {
			decision, err = workflow.BuildSyntheticDecision(ctx, cfg.StatePath, *runID, cfg)
		} else if command == "hypothetical-decision-replay" {
			decision, err = workflow.ReplaySyntheticDecision(ctx, cfg.StatePath, *runID, cfg)
		} else {
			decision, err = workflow.PinnedSyntheticDecision(ctx, cfg.StatePath, *runID)
		}
		if err != nil {
			return archiveReadbackError(err)
		}
		if !*jsonOutput {
			if _, err := fmt.Fprintln(os.Stdout, "Linked hypothetical fixture only; not owner evidence, a recommendation, or an order."); err != nil {
				return err
			}
		}
		return json.NewEncoder(os.Stdout).Encode(decision)
	}
	if command == "analysis-runs" || command == "analysis-run" || command == "analysis-compare" || command == "analysis-replay" {
		if cfg.Mode != "mock" {
			return errors.New("pinned full-analysis readback requires mock mode")
		}
		var pg *workflow.PGService
		if cfg.IngestionBackend == "postgres" {
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			db, _, openErr := openCapture(ctx, cfg, logger)
			if openErr != nil {
				return openErr
			}
			defer db.Close()
			pg = workflow.NewPG(db, cfg, logger)
		}
		switch command {
		case "analysis-runs":
			if *runID != "" || *leftRunID != "" || *rightRunID != "" {
				return errors.New("analysis-runs does not accept run IDs")
			}
			var runs []workflow.Manifest
			var err error
			if pg != nil {
				runs, err = pg.ListRuns(context.Background())
			} else {
				runs, err = workflow.ListRuns(cfg.StatePath)
			}
			if err != nil {
				return archiveReadbackError(err)
			}
			if *jsonOutput {
				return json.NewEncoder(os.Stdout).Encode(runs)
			}
			if _, err := fmt.Fprintln(os.Stdout, "Verified synthetic analysis runs only. No recommendation, order, or historical market performance."); err != nil {
				return err
			}
			for _, m := range runs {
				if _, err := fmt.Fprintf(os.Stdout, "%s  %s  %s  %s\n", m.RunID, m.AsOf.Format(time.RFC3339), m.State, m.ResultSHA256); err != nil {
					return err
				}
			}
			return nil
		case "analysis-run":
			if *runID == "" || *leftRunID != "" || *rightRunID != "" {
				return errors.New("analysis-run requires -run-id and no comparison IDs")
			}
			var archived workflow.RunArchive
			var err error
			if pg != nil {
				archived, err = pg.LoadRun(context.Background(), *runID)
			} else {
				archived, err = workflow.LoadRun(cfg.StatePath, *runID)
			}
			if err != nil {
				return archiveReadbackError(err)
			}
			if !*jsonOutput {
				if _, err := fmt.Fprintln(os.Stdout, "Verified pinned synthetic analysis archive. No recommendation, order, or historical market performance."); err != nil {
					return err
				}
			}
			return json.NewEncoder(os.Stdout).Encode(archived)
		case "analysis-compare":
			if *leftRunID == "" || *rightRunID == "" || *runID != "" {
				return errors.New("analysis-compare requires -left-run-id and -right-run-id and no -run-id")
			}
			var comparison workflow.RunComparison
			var err error
			if pg != nil {
				comparison, err = pg.CompareRuns(context.Background(), *leftRunID, *rightRunID)
			} else {
				comparison, err = workflow.CompareRuns(cfg.StatePath, *leftRunID, *rightRunID)
			}
			if err != nil {
				return archiveReadbackError(err)
			}
			if !*jsonOutput {
				if _, err := fmt.Fprintln(os.Stdout, "Verified pinned synthetic run comparison. Changed evidence is not a realized investment result."); err != nil {
					return err
				}
			}
			return json.NewEncoder(os.Stdout).Encode(comparison)
		case "analysis-replay":
			if *runID == "" || *leftRunID != "" || *rightRunID != "" {
				return errors.New("analysis-replay requires -run-id and no comparison IDs")
			}
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			var archived workflow.RunArchive
			var err error
			if pg != nil {
				archived, err = pg.ReplayRun(ctx, *runID, cfg)
			} else {
				archived, err = workflow.ReplayRun(ctx, cfg.StatePath, *runID, cfg)
			}
			if err != nil {
				return archiveReadbackError(err)
			}
			if *jsonOutput {
				return json.NewEncoder(os.Stdout).Encode(archived.Manifest)
			}
			_, err = fmt.Fprintf(os.Stdout, "Frozen synthetic replay matched: %s\nManifest SHA-256: %s\nNo recommendation, order, or historical market-performance claim.\n", archived.Manifest.RunID, archived.Manifest.ResultSHA256)
			return err
		}
	}
	if cfg.IngestionBackend == "postgres" && (command == "analysis-pause" || command == "analysis-resume") {
		return errors.New("analysis pause controls are native mock file mode only")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var db *sql.DB
	var runner ingest.Runner
	collector := app.Collector(app.MockCollector{})
	if cfg.IngestionBackend == "postgres" {
		db, runner, err = openCapture(ctx, cfg, logger)
		if err != nil {
			return err
		}
		defer db.Close()
		collector = ingest.Collector{Runner: runner}
	}
	var reader app.PortfolioReader
	var pg *workflow.PGService
	if db != nil {
		pg = workflow.NewPG(db, cfg, logger)
		if requiresAnalysisReader(command) {
			reader, err = pg.CaptureReader(ctx, *runID)
			if err != nil {
				return archiveReadbackError(err)
			}
		}
	} else if requiresAnalysisReader(command) {
		offline := workflow.New(cfg, logger)
		if err := offline.Restore(ctx); err != nil {
			return errors.New("synthetic capture archive unavailable or invalid")
		}
		reader = offline.Reader
	}
	switch command {
	case "report-vault-create", "report-vault-status", "report-vault-preview", "report-vault-export", "report-vault-restore-check":
		if pg == nil || !*syntheticFixture {
			return errors.New("report vault requires postgres mock backend and -synthetic-fixture; real report files are disabled")
		}
		if *statementFile != "" || *openingFile != "" {
			return errors.New("report vault accepts no report file paths; only the exact synthetic fixture is allowed")
		}
		if command != "report-vault-create" && *runID != "" {
			return errors.New("report vault command does not accept -run-id; use its artifact or encrypted backup selector")
		}
		var metadata workflow.VaultMetadata
		switch command {
		case "report-vault-create":
			if *runID == "" || *backupFile != "" || *artifactID != "" {
				return errors.New("report-vault-create requires only -run-id")
			}
			key, keyErr := mockVaultKey()
			if keyErr != nil {
				return keyErr
			}
			metadata, err = pg.CreateSyntheticVault(ctx, *runID, key)
		case "report-vault-status":
			if *artifactID == "" || *backupFile != "" {
				return errors.New("report-vault-status requires -artifact-id")
			}
			metadata, err = pg.VaultStatus(ctx, *artifactID)
		case "report-vault-preview":
			if *artifactID == "" || *backupFile != "" {
				return errors.New("report-vault-preview requires -artifact-id")
			}
			key, keyErr := mockVaultKey()
			if keyErr != nil {
				return keyErr
			}
			preview, previewErr := pg.PreviewSyntheticVault(ctx, *artifactID, key)
			if previewErr != nil {
				return previewErr
			}
			if *jsonOutput {
				return json.NewEncoder(os.Stdout).Encode(preview)
			}
			_, err = fmt.Fprintf(os.Stdout, "Synthetic post-run vault preview: %s; reconciled %t; incidents %d; historical run input false; decision ABSTAIN.\n", preview.State, preview.Reconciled, preview.IncidentCount)
			return err
		case "report-vault-export":
			if *artifactID == "" || *backupFile == "" {
				return errors.New("report-vault-export requires -artifact-id and -backup-file")
			}
			var sealed []byte
			sealed, err = pg.ExportEncryptedVault(ctx, *artifactID)
			if err != nil {
				return err
			}
			if err = writeEncryptedBackup(*backupFile, sealed); err != nil {
				return err
			}
			metadata, err = pg.VaultStatus(ctx, *artifactID)
		case "report-vault-restore-check":
			if *backupFile == "" || *artifactID != "" {
				return errors.New("report-vault-restore-check requires only -backup-file")
			}
			var sealed []byte
			sealed, err = readEncryptedBackup(*backupFile)
			if err != nil {
				return err
			}
			key, keyErr := mockVaultKey()
			if keyErr != nil {
				return keyErr
			}
			metadata, err = pg.VerifyEncryptedExport(ctx, sealed, key)
		}
		if err != nil {
			return err
		}
		if *jsonOutput {
			return json.NewEncoder(os.Stdout).Encode(metadata)
		}
		_, err = fmt.Fprintf(os.Stdout, "Synthetic encrypted report vault: %s; artifact %s; parent %s; key ID %s; decision ABSTAIN. No report content displayed.\n", metadata.State, metadata.Header.ArtifactID, metadata.Header.ParentRunID, metadata.Header.KeyID)
		return err
	case "analysis-pause":
		if cfg.IngestionBackend == "postgres" {
			return errors.New("analysis-pause is available only for native mock file analysis")
		}
		if err := workflow.Pause(cfg.StatePath); err != nil {
			return errors.New("could not pause full analysis")
		}
		_, err := fmt.Fprintln(os.Stdout, "Full analysis paused. Existing read-only results remain available; orders were never enabled.")
		return err
	case "analysis-resume":
		if cfg.IngestionBackend == "postgres" {
			return errors.New("analysis-resume is available only for native mock file analysis")
		}
		if err := workflow.Resume(cfg.StatePath); err != nil {
			return errors.New("could not resume full analysis")
		}
		_, err := fmt.Fprintln(os.Stdout, "Full analysis resumed; no analysis starts until the next schedule or explicit call.")
		return err
	case "backtest":
		if !*syntheticFixture || *fromDate == "" || *toDate == "" {
			return errors.New("backtest requires -synthetic-fixture -from 2026-11-02 -to 2027-06-30; no historical or live backtest is available")
		}
		from, err := time.Parse("2006-01-02", *fromDate)
		if err != nil {
			return errors.New("invalid replay from date")
		}
		to, err := time.Parse("2006-01-02", *toDate)
		if err != nil {
			return errors.New("invalid replay to date")
		}
		report, err := replay.RunSynthetic(from, to)
		if err != nil {
			return errors.New("hypothetical replay window or evidence unavailable")
		}
		if *jsonOutput {
			return json.NewEncoder(os.Stdout).Encode(report)
		}
		_, err = fmt.Fprintf(os.Stdout, "Frozen hypothetical replay only: %s\nWindow: %s to %s\nState: %s (%s)\nInput SHA-256: %s\nStrategy net end NAV: %d kopecks\nCash benchmark: %d; OFZ: %d; unchanged: %d kopecks\nNo profitability claim, live validation, recommendation, or order authorization.\n", report.Version, report.From.Format("2006-01-02"), report.To.Format("2006-01-02"), report.State, report.Reason, report.InputSHA256, report.Strategy.EndNAVKopecks, report.CashBenchmark.EndNAVKopecks, report.OFZBenchmark.EndNAVKopecks, report.UnchangedBenchmark.EndNAVKopecks)
		return err
	case "analyze":
		if db != nil {
			manifest, runErr := pg.Run(ctx, time.Now().UTC())
			if runErr != nil {
				return fmt.Errorf("PostgreSQL synthetic analysis failed at %s; inspect analysis-status: %w", manifest.FailureCode, runErr)
			}
			_, readErr := pg.LoadRun(ctx, manifest.RunID)
			if readErr != nil {
				return archiveReadbackError(readErr)
			}
			if *jsonOutput {
				return json.NewEncoder(os.Stdout).Encode(manifest)
			}
			_, err = fmt.Fprintf(os.Stdout, "PostgreSQL archived full synthetic analysis: %s\nRun: %s\nResult SHA-256: %s\nStorage: postgres; compute: private native synthetic staging\nOwner decision: ABSTAIN; recommendations and orders: disabled\n", manifest.State, manifest.RunID, manifest.ResultSHA256)
			return err
		}
		manifest, err := workflow.New(cfg, logger).Run(ctx, time.Now().UTC())
		if err != nil {
			return fmt.Errorf("full synthetic analysis failed at %s; inspect analysis-status: %w", manifest.FailureCode, err)
		}
		if *jsonOutput {
			return json.NewEncoder(os.Stdout).Encode(manifest)
		}
		_, err = fmt.Fprintf(os.Stdout, "Full synthetic analysis: %s\nRun: %s\nCapture: %s\nResult SHA-256: %s\nPinned capture bundle: %s\nGaps: %v\nRecommendations and orders: disabled\n", manifest.State, manifest.RunID, manifest.CaptureRunID, manifest.ResultSHA256, workflow.BundleFile(cfg.StatePath, manifest.RunID), manifest.Gaps)
		return err
	case "analysis-status":
		var status workflow.Status
		if pg != nil {
			status, err = pg.Status(ctx)
		} else {
			status, err = workflow.Load(cfg.StatePath)
		}
		if err != nil {
			return errors.New("full analysis status unavailable")
		}
		if *jsonOutput {
			return json.NewEncoder(os.Stdout).Encode(status)
		}
		latest := status.Latest
		if latest == nil {
			if status.IntegrityFailure != "" {
				return fmt.Errorf("full analysis archive integrity failed: %s", status.IntegrityFailure)
			}
			if status.Paused {
				_, err := fmt.Fprintln(os.Stdout, "Full analysis paused; no completed full analysis yet.")
				return err
			}
			return errors.New("latest full analysis status unavailable")
		}
		last := "none"
		if status.LastComplete != nil {
			last = status.LastComplete.RunID
		}
		_, err = fmt.Fprintf(os.Stdout, "Latest full analysis: %s (%s)\nFailure: %s\nIntegrity: %s\nPaused: %t\nLast complete: %s\nStorage: %s; compute: %s\nRecommendations and orders: disabled\n", latest.RunID, latest.State, latest.FailureCode, status.IntegrityFailure, status.Paused, last, status.StorageBackend, status.ComputeBackend)
		return err
	case "run":
		status, err := app.NewService(cfg, collector, logger).Run(ctx, time.Now())
		if err != nil {
			return err
		}
		if db != nil {
			if err := analyzeCaptured(ctx, db, cfg, logger); err != nil {
				return err
			}
		}
		return printStatus(status, *jsonOutput)
	case "status":
		status, err := app.LoadStatus(cfg.StatePath)
		if err != nil {
			return err
		}
		return printStatus(status, *jsonOutput)
	case "serve":
		return serve(ctx, cfg, collector, db, logger)
	case "capture-status":
		if db == nil {
			return errors.New("capture-status requires ingestion_backend=postgres")
		}
		capture, err := store.New(db).LatestStatus(ctx)
		if err != nil {
			return errors.New("capture status unavailable")
		}
		return printCapture(capture, *jsonOutput)
	case "capture-resume":
		if db == nil {
			return errors.New("capture-resume requires ingestion_backend=postgres")
		}
		capture, err := store.New(db).LatestStatus(ctx)
		if err != nil || capture.Latest.State != "BUILDING" {
			return errors.New("no interrupted capture to resume")
		}
		result, err := runner.Run(ctx, capture.Latest.RunID, capture.Latest.AsOf)
		if err != nil {
			return errors.New("capture resume failed; inspect capture status")
		}
		return printCapture(result, *jsonOutput)
	case "capture-replay":
		if db == nil {
			return errors.New("capture-replay requires ingestion_backend=postgres")
		}
		capture, err := store.New(db).LatestStatus(ctx)
		if err != nil || capture.LastComplete == nil {
			return errors.New("no completed capture to replay")
		}
		if err := runner.ValidateReplay(ctx, capture.LastComplete.RunID); err != nil {
			return errors.New("capture replay mismatch")
		}
		_, err = fmt.Fprintf(os.Stdout, "Replay verified: %s\n", capture.LastComplete.RunID)
		return err
	case "portfolio summary":
		if reader == nil {
			return errors.New("portfolio summary requires a completed capture")
		}
		portfolio := app.PortfolioService{Reader: reader}
		var snapshot app.PortfolioSnapshot
		var err error
		if *statementFile != "" || *openingFile != "" {
			if pg != nil {
				return errors.New("PostgreSQL archived workflow does not import owner report previews; use native mock preview only")
			}
			if *statementFile == "" || *openingFile == "" {
				return errors.New("both statement-file and opening-file are required")
			}
			statement, readErr := readSyntheticReport(*statementFile)
			if readErr != nil {
				return readErr
			}
			opening, readErr := readSyntheticReport(*openingFile)
			if readErr != nil {
				return readErr
			}
			snapshot, err = portfolio.SummaryWithReports(ctx, *runID, statement, opening, time.Now().UTC())
		} else if pg != nil {
			_, err = pg.PinnedStage(ctx, *runID, "PORTFOLIO", &snapshot)
		} else if db == nil {
			_, err = workflow.PinnedStage(cfg.StatePath, *runID, "PORTFOLIO", &snapshot)
		} else {
			snapshot, err = portfolio.Summary(ctx, *runID)
		}
		if err != nil {
			return err
		}
		// Pinned synthetic analysis is never promoted into canonical owner snapshots.
		if *jsonOutput {
			return json.NewEncoder(os.Stdout).Encode(snapshot)
		}
		if _, err = fmt.Fprintf(os.Stdout, "Capture: %s\nAnalysis as of: %s\nReconciled: %t\nConsolidated cash: %s\nRecommendations: disabled\n", snapshot.CaptureRunID, snapshot.AnalysisAsOf.Format(time.RFC3339), snapshot.Report.Reconciled, maybeKopecks(snapshot.Report.Consolidated.CashKopecks)); err != nil {
			return err
		}
		if snapshot.FreshnessWarning != "" {
			if _, err = fmt.Fprintln(os.Stdout, "Warning:", snapshot.FreshnessWarning); err != nil {
				return err
			}
		}
		for _, account := range snapshot.Report.Accounts {
			if _, err = fmt.Fprintf(os.Stdout, "Account %s: calculated cash %s, broker cash %s, reconciled %t\n", account.Ref, maybeKopecks(account.CashKopecks), maybeKopecks(account.BrokerCashKopecks), account.Reconciled); err != nil {
				return err
			}
			for _, position := range account.Positions {
				if _, err = fmt.Fprintf(os.Stdout, "  %s: units %s (broker %s), basis %s\n", position.InstrumentRef, maybeNumber(position.Units), maybeNumber(position.BrokerUnits), maybeKopecks(position.CostBasisKopecks)); err != nil {
					return err
				}
			}
		}
		for _, incident := range snapshot.Report.Incidents {
			if _, err = fmt.Fprintf(os.Stdout, "Incident %s: %s\n", incident.Code, incident.Detail); err != nil {
				return err
			}
		}
		return nil
	case "bond analyze":
		if reader == nil {
			return errors.New("bond analyze requires a completed capture")
		}
		var result app.BondResult
		var err error
		if pg != nil {
			result, err = pg.PinnedBond(ctx, *runID, *isin)
		} else {
			result, err = (app.PortfolioService{Reader: reader}).AnalyzeBond(ctx, *runID, *isin)
		}
		if err != nil {
			return err
		}
		if *jsonOutput {
			return json.NewEncoder(os.Stdout).Encode(result)
		}
		_, err = fmt.Fprintf(os.Stdout, "Capture: %s\nISIN: %s\nState: %s\nReason code: %s\nReason: %s\nDerivation: %s\n", result.CaptureRunID, result.ISIN, result.State, result.ReasonCode, result.Reason, result.DerivationState)
		if err != nil {
			return err
		}
		if result.Analysis != nil {
			_, err = fmt.Fprintf(os.Stdout, "Clean: %d kopecks\nDirty: %d kopecks\nAccrued: %d kopecks\nYTM: %s (%s)\nYTW: %s\nMacaulay duration: %s years\n", result.Analysis.CleanKopecks, result.Analysis.DirtyKopecks, result.Analysis.AccruedKopecks, formatMetric(result.Analysis.YTM), result.Analysis.YieldMethod, formatMetric(result.Analysis.YTW), formatMetric(result.Analysis.MacaulayDurationYears))
		}
		return err
	case "screener", "alerts":
		if reader == nil {
			return errors.New("screener requires a completed capture")
		}
		values := url.Values{}
		values.Set("run_id", *runID)
		values.Set("sort", *sortBy)
		values.Set("compare", *compare)
		values.Set("include_excluded", fmt.Sprint(*includeExcluded))
		values.Set("currency", *currency)
		values.Set("coupon_type", *couponType)
		values.Set("ratings", *ratings)
		values.Set("max_maturity_days", fmt.Sprint(*maxMaturityDays))
		values.Set("max_duration_years", fmt.Sprint(*maxDurationYears))
		values.Set("max_lot_kopecks", fmt.Sprint(*maxLotKopecks))
		values.Set("min_turnover_lots", fmt.Sprint(*minTurnoverLots))
		values.Set("max_zero_trade_days", fmt.Sprint(*maxZeroTradeDays))
		values.Set("max_group_weight_bps", fmt.Sprint(*maxGroupWeightBPS))
		values.Set("max_quote_age_seconds", fmt.Sprint(*maxQuoteAgeSeconds))
		values.Set("max_curve_age_days", fmt.Sprint(*maxCurveAgeDays))
		values.Set("max_liquidity_age_days", fmt.Sprint(*maxLiquidityAgeDays))
		values.Set("max_participation_bps", fmt.Sprint(*maxParticipationBPS))
		values.Set("max_liquidation_days", fmt.Sprint(*maxLiquidationDays))
		request, err := app.ParseScreenRequest(values)
		if err != nil {
			return err
		}
		if command == "alerts" && !reflect.DeepEqual(request.Filters, screener.DefaultFilters()) {
			return errors.New("native alerts require default screener filters; custom-filter alerts are not archived")
		}
		var result app.ScreenerSnapshot
		if pg != nil {
			result, err = pg.PinnedScreen(ctx, request.RunID, request.Filters)
		} else if reflect.DeepEqual(request.Filters, screener.DefaultFilters()) {
			_, err = workflow.PinnedStage(cfg.StatePath, request.RunID, "SCREENER", &result)
		} else {
			result, err = (app.ScreenerService{Reader: reader, Config: cfg}).Screen(ctx, request.RunID, request.Filters)
		}
		if err != nil {
			return err
		}
		logger.Info("screener_snapshot_loaded", "capture_run_id", result.CaptureRunID, "inventory_count", result.InventoryCount, "screen_eligible_count", result.EligibleCount, "coverage_state", result.CoverageState, "recommendations_allowed", false)
		if command == "alerts" {
			alerts := app.Alerts(result)
			if *jsonOutput {
				return json.NewEncoder(os.Stdout).Encode(alerts)
			}
			if _, err := fmt.Fprintln(os.Stdout, "Derivation: CURRENT_RULE_PROJECTION_NOT_ARCHIVED. Current alert rules applied to a synthetic screen; no alert stage was frozen."); err != nil {
				return err
			}
			for _, a := range alerts {
				if _, err := fmt.Fprintf(os.Stdout, "%s %s: %s (%s)\n", a.Severity, a.Code, a.Evidence, a.PolicyEffect); err != nil {
					return err
				}
			}
			return nil
		}
		result = app.DisplayScreen(result, request)
		if *screenCSV {
			return app.WriteScreenCSV(os.Stdout, result)
		}
		if *jsonOutput {
			return json.NewEncoder(os.Stdout).Encode(result)
		}
		if _, err := fmt.Fprintf(os.Stdout, "Capture: %s; coverage: %s; visible: %d/%d; recommendations: disabled\nDerivation: %s\n", result.CaptureRunID, result.CoverageState, len(result.Rows), result.InventoryCount, result.AssumptionState); err != nil {
			return err
		}
		for _, row := range result.Rows {
			if _, err := fmt.Fprintf(os.Stdout, "%s eligible=%t rank=%d illustrative_hold_yield_bps=%s reasons=%v\n", row.ISIN, row.Eligible, row.Rank, formatScore(row.ScoreBPS), row.Reasons); err != nil {
				return err
			}
		}
		return nil
	case "proposals":
		if reader == nil {
			return errors.New("proposals require a completed capture")
		}
		var preview app.ProposalPreview
		var err error
		if pg != nil {
			_, err = pg.PinnedStage(ctx, *runID, "PROPOSALS", &preview)
		} else if db == nil {
			_, err = workflow.PinnedStage(cfg.StatePath, *runID, "PROPOSALS", &preview)
		} else {
			preview, err = (app.ProposalService{Portfolio: app.PortfolioService{Reader: reader}, Screen: app.ScreenerService{Reader: reader, Config: cfg}, Research: app.DossierService{Reader: reader, Evidence: app.NewSyntheticEvidence()}, DecisionHorizon: cfg.DecisionHorizon, Logger: logger}).Preview(ctx, *runID)
		}
		if err != nil {
			return err
		}
		logger.Info("proposal_preview_completed", "capture_run_id", preview.CaptureRunID, "state", preview.State, "gap_count", len(preview.Gaps), "diagnostic_codes", preview.DiagnosticCodes, "input_sha256", preview.InputSHA256, "recommendations_allowed", false)
		if *jsonOutput {
			return json.NewEncoder(os.Stdout).Encode(preview)
		}
		if _, err := fmt.Fprintf(os.Stdout, "Capture: %s; proposal state: %s; confidence: %s; scenario: %s\nRationale: %s\nNo order is authorized.\n", preview.CaptureRunID, preview.State, preview.Confidence, preview.ScenarioState, preview.Rationale); err != nil {
			return err
		}
		for _, gap := range preview.Gaps {
			if _, err := fmt.Fprintln(os.Stdout, "Gap:", gap); err != nil {
				return err
			}
		}
		for _, alternative := range preview.Alternatives {
			if _, err := fmt.Fprintf(os.Stdout, "%s: %s — %s\n", alternative.Code, alternative.State, alternative.Rationale); err != nil {
				return err
			}
		}
		return nil
	case "memo":
		if *issuerRef == "" {
			return errors.New("memo requires -issuer-ref")
		}
		if reader == nil {
			return errors.New("memo requires a completed capture")
		}
		var report app.MemoReport
		var err error
		if pg != nil {
			report, err = pg.PinnedMemo(ctx, *runID, *issuerRef)
		} else if db == nil {
			report, err = workflow.PinnedMemo(cfg.StatePath, *runID, *issuerRef)
		} else {
			portfolio := app.PortfolioService{Reader: reader}
			screen := app.ScreenerService{Reader: reader, Config: cfg}
			research := app.DossierService{Reader: reader, Evidence: app.NewSyntheticEvidence()}
			proposal := app.ProposalService{Portfolio: portfolio, Screen: screen, Research: research, DecisionHorizon: cfg.DecisionHorizon, Logger: logger}
			report, err = (app.MemoService{Portfolio: portfolio, Screen: screen, Research: research, Proposal: proposal, Logger: logger}).Generate(ctx, *runID, *issuerRef)
		}
		if err != nil {
			return errors.New("memo unavailable; inspect capture and issuer status")
		}
		return writeMemo(os.Stdout, report, *jsonOutput)
	case "issuers", "issuer dossier", "issuer source", "issuer retry-plan":
		if reader == nil {
			return errors.New("issuer research requires a completed capture")
		}
		research := app.DossierService{Reader: reader, Evidence: app.NewSyntheticEvidence()}
		if command == "issuers" {
			var index app.DossierIndex
			var err error
			if pg != nil {
				_, err = pg.PinnedStage(ctx, *runID, "ISSUER_DOSSIERS", &index)
			} else if db == nil {
				_, err = workflow.PinnedStage(cfg.StatePath, *runID, "ISSUER_DOSSIERS", &index)
			} else {
				index, err = research.Index(ctx, *runID)
			}
			if err != nil {
				return err
			}
			if *jsonOutput {
				return json.NewEncoder(os.Stdout).Encode(index)
			}
			if _, err := fmt.Fprintf(os.Stdout, "Capture: %s; synthetic issuers: %d; recommendations: disabled\n", index.CaptureRunID, len(index.Dossiers)); err != nil {
				return err
			}
			for _, d := range index.Dossiers {
				if _, err := fmt.Fprintf(os.Stdout, "%s %s: %s; gaps %d, conflicts %d\n", d.IssuerRef, d.DisplayName, d.CoverageState, len(d.Gaps), len(d.Conflicts)); err != nil {
					return err
				}
			}
			return nil
		}
		if command == "issuer retry-plan" {
			plan, err := app.RetryPlan(*issuerRef, *researchSource)
			if err != nil {
				return err
			}
			if *jsonOutput {
				return json.NewEncoder(os.Stdout).Encode(map[string]string{"state": "PREVIEW_ONLY", "plan": plan})
			}
			_, err = fmt.Fprintln(os.Stdout, "Preview only:", plan)
			return err
		}
		if command == "issuer source" {
			var body []byte
			var err error
			if pg != nil {
				body, _, err = pg.PinnedSource(ctx, *runID, *issuerRef, *artifactID)
			} else if db == nil {
				body, _, err = workflow.PinnedSource(cfg.StatePath, *runID, *issuerRef, *artifactID)
			} else {
				body, _, err = research.Source(ctx, *runID, *issuerRef, *artifactID)
			}
			if err != nil {
				return err
			}
			_, err = os.Stdout.Write(body)
			return err
		}
		var d app.IssuerDossier
		var err error
		if pg != nil {
			d, err = pg.PinnedDossier(ctx, *runID, *issuerRef)
		} else if db == nil {
			d, err = workflow.PinnedDossier(cfg.StatePath, *runID, *issuerRef)
		} else {
			d, err = research.Dossier(ctx, *runID, *issuerRef)
		}
		if err != nil {
			return err
		}
		if *jsonOutput {
			return json.NewEncoder(os.Stdout).Encode(d)
		}
		if _, err := fmt.Fprintf(os.Stdout, "Issuer: %s (%s)\nCapture: %s at %s\nCoverage: %s\nRecommendations: disabled\n", d.DisplayName, d.IssuerRef, d.CaptureRunID, d.AsOf.Format(time.RFC3339), d.CoverageState); err != nil {
			return err
		}
		for _, gap := range d.Gaps {
			if _, err := fmt.Fprintln(os.Stdout, "Gap:", gap); err != nil {
				return err
			}
		}
		for _, conflict := range d.Conflicts {
			if _, err := fmt.Fprintln(os.Stdout, "Conflict:", conflict); err != nil {
				return err
			}
		}
		for _, feature := range d.Scorecard.Features {
			if _, err := fmt.Fprintf(os.Stdout, "%s %s: %s\n", feature.PeriodEnd.Format("2006-01-02"), feature.Code, feature.State); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("unknown command %q", command)
	}
}

func archiveReadbackError(err error) error {
	if errors.Is(err, workflow.ErrLegacyArchive) {
		return errors.New("LEGACY_ARCHIVE_UNSUPPORTED: retain the old binary for inspection or rerun synthetic analysis to create a new archive")
	}
	if errors.Is(err, workflow.ErrConfigDrift) {
		return errors.New("ANALYSIS_CONFIG_DRIFT: configuration drift; frozen readback remains available; restore archived analytical assumptions before replay")
	}
	return errors.New("pinned synthetic archive integrity failed or run unavailable")
}

func mockVaultKey() ([]byte, error) {
	encoded := os.Getenv("BOND_MOCK_VAULT_KEY_HEX")
	if len(encoded) != 64 {
		return nil, errors.New("mock vault key unavailable: set a 32-byte hex environment secret")
	}
	key, err := hex.DecodeString(encoded)
	if err != nil || len(key) != 32 {
		return nil, errors.New("mock vault key unavailable: invalid environment secret")
	}
	return key, nil
}

func writeEncryptedBackup(path string, data []byte) error {
	if path == "" || len(data) == 0 || len(data) > 100000 {
		return errors.New("encrypted backup target or size invalid")
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("encrypted backup target must be new and writable")
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		_ = os.Remove(path)
		return errors.New("encrypted backup write failed")
	}
	return nil
}

func readEncryptedBackup(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() <= 0 || info.Size() > 100000 {
		return nil, errors.New("encrypted backup unavailable or unsafe")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("encrypted backup unavailable")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 100001))
	if err != nil || len(data) == 0 || len(data) > 100000 || int64(len(data)) != info.Size() {
		return nil, errors.New("encrypted backup size or read mismatch")
	}
	return data, nil
}

func writeOptimizerDemo(out io.Writer, demo app.OptimizerDemo, asJSON bool) error {
	if asJSON {
		return json.NewEncoder(out).Encode(demo)
	}
	if _, err := fmt.Fprintf(out, "Hypothetical synthetic optimizer research preview: %s\nFixture: %s; as of: %s; horizon: %s\nState: %s; confidence: %s; reasons: %v\nRecommendations and orders: disabled.\n", demo.Label, demo.CaptureRef, demo.AsOf.Format(time.RFC3339), demo.Horizon.Format("2006-01-02"), demo.Result.State, demo.Result.Confidence, demo.Result.ReasonCodes); err != nil {
		return err
	}
	for _, p := range []struct {
		name string
		view optimizer.PortfolioView
	}{{"Current", demo.Result.Current}, {"Greedy baseline", demo.Result.Greedy}, {"Best bounded fixture allocation", demo.Result.Proposed}} {
		if len(p.view.Lots) == 0 {
			if _, err := fmt.Fprintf(out, "%s: unavailable; optimization stopped at a gate.\n", p.name); err != nil {
				return err
			}
			continue
		}
		if err := writeOptimizerView(out, p.name, p.view); err != nil {
			return err
		}
	}
	if len(demo.Result.Proposed.Lots) > 0 {
		if _, err := fmt.Fprintf(out, "Best alternative: %s; improvement: %d kopecks; evaluated states: %d; one-basis-point cost check passed: %t\n", demo.Result.BestAlternativeKind, demo.Result.ImprovementKopecks, demo.Result.StatesEvaluated, demo.Result.OneBPSCostCheckPass); err != nil {
			return err
		}
	} else if _, err := fmt.Fprintf(out, "Best priced alternative: %s; optimization stopped at a gate.\n", demo.Result.BestAlternativeKind); err != nil {
		return err
	}
	for _, alt := range demo.Result.Alternatives {
		value := "unpriced"
		if alt.Priced {
			value = fmt.Sprintf("%d kopecks", alt.TerminalNetKopecks)
		}
		if _, err := fmt.Fprintf(out, "Alternative %s: net=%s reason=%s source=%s\n", alt.Kind, value, alt.Reason, alt.SourceRef); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(out, "Engine: %s; input: %s; result: %s\n", demo.Result.Version, demo.Result.InputSHA256, demo.Result.ResultSHA256)
	return err
}

func writeOptimizerView(out io.Writer, name string, view optimizer.PortfolioView) error {
	if _, err := fmt.Fprintf(out, "%s: cash=%d NAV=%d terminal-net=%d interim-stress-loss=%d terminal-stress-loss=%d turnover=%d kopecks\n", name, view.CashKopecks, view.NAVKopecks, view.BaseTerminalNetKopecks, view.CombinedInterimLossKopecks, view.CombinedTerminalLossKopecks, view.TurnoverKopecks); err != nil {
		return err
	}
	ids := make([]string, 0, len(view.Lots))
	for id := range view.Lots {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if _, err := fmt.Fprintf(out, "  Hypothetical holding %s: %d lots\n", id, view.Lots[id]); err != nil {
			return err
		}
	}
	limits := make([]string, 0, len(view.ConstraintSlackBPS))
	for code := range view.ConstraintSlackBPS {
		limits = append(limits, code)
	}
	sort.Strings(limits)
	for _, code := range limits {
		if _, err := fmt.Fprintf(out, "  Constraint slack %s: %d %s\n", code, view.ConstraintSlackBPS[code], view.ConstraintSlackUnits[code]); err != nil {
			return err
		}
	}
	return nil
}

func requiresAnalysisReader(command string) bool {
	switch command {
	case "portfolio summary", "bond analyze", "screener", "alerts", "proposals", "memo", "issuers", "issuer dossier", "issuer source", "issuer retry-plan":
		return true
	default:
		return false
	}
}

func writeMemo(out io.Writer, report app.MemoReport, asJSON bool) error {
	if asJSON {
		return json.NewEncoder(out).Encode(report)
	}
	if _, err := fmt.Fprintf(out, "Hypothetical synthetic memo: %s / %s\nCapture: %s; issuer: %s; as of: %s\nCoverage: %s; proposal: %s\nNo trade or order is authorized.\n", report.Result.State, report.Result.Action, report.CaptureRunID, report.IssuerRef, report.AsOf.Format(time.RFC3339), report.Pack.CoverageState, report.Pack.ProposalState); err != nil {
		return err
	}
	for _, argument := range report.Result.Draft.Bull {
		if _, err := fmt.Fprintf(out, "Bull: %s, claims %v\n", argument.Code, argument.ClaimIDs); err != nil {
			return err
		}
	}
	for _, argument := range report.Result.Draft.Base {
		if _, err := fmt.Fprintf(out, "Base: %s, claims %v\n", argument.Code, argument.ClaimIDs); err != nil {
			return err
		}
	}
	for _, argument := range report.Result.Draft.Bear {
		if _, err := fmt.Fprintf(out, "Bear: %s, claims %v\n", argument.Code, argument.ClaimIDs); err != nil {
			return err
		}
	}
	for _, gap := range report.Pack.DossierGaps {
		if _, err := fmt.Fprintln(out, "Dossier gap:", gap); err != nil {
			return err
		}
	}
	for _, gap := range report.Pack.ScreenGaps {
		if _, err := fmt.Fprintln(out, "Screen gap:", gap); err != nil {
			return err
		}
	}
	for _, gap := range report.Pack.ProposalGaps {
		if _, err := fmt.Fprintln(out, "Proposal gap:", gap); err != nil {
			return err
		}
	}
	for _, conflict := range report.Pack.Conflicts {
		if _, err := fmt.Fprintln(out, "Conflict:", conflict); err != nil {
			return err
		}
	}
	for _, unknown := range report.Result.Draft.Unknowns {
		if _, err := fmt.Fprintln(out, "Unknown:", unknown.Code); err != nil {
			return err
		}
	}
	for _, trigger := range report.Result.Draft.Invalidation {
		if _, err := fmt.Fprintf(out, "Review trigger: %s, claim %s\n", trigger.Code, trigger.ClaimID); err != nil {
			return err
		}
	}
	for _, citation := range report.Result.Draft.Citations {
		if _, err := fmt.Fprintf(out, "Citation: claim %s; source %s; location %s\n", citation.ClaimID, citation.SourceID, citation.Location); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(out, "Pack SHA-256: %s\nResult SHA-256: %s\n", report.InputSHA256, report.ResultSHA256)
	return err
}

func formatScore(value *float64) string {
	if value == nil {
		return "undefined"
	}
	return fmt.Sprintf("%.2f", *value)
}

func formatMetric(metric bond.Metric) string {
	if metric.State != "OK" {
		return metric.State
	}
	return fmt.Sprintf("%.8f", metric.Value)
}

func maybeNumber(n *int64) string {
	if n == nil {
		return "Unknown"
	}
	return fmt.Sprintf("%d", *n)
}
func maybeKopecks(n *int64) string {
	if n == nil {
		return "Unknown"
	}
	return fmt.Sprintf("%d kopecks", *n)
}

func readSyntheticReport(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 32<<20 {
		return nil, errors.New("synthetic report file unavailable or too large")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("synthetic report file unreadable")
	}
	return data, nil
}

func saveSnapshot(ctx context.Context, db *sql.DB, snapshot app.PortfolioSnapshot) (string, error) {
	body, err := json.Marshal(snapshot)
	if err != nil {
		return "", err
	}
	return store.New(db).SavePortfolioAnalysis(ctx, store.PortfolioAnalysisRecord{
		CaptureRunID: snapshot.CaptureRunID, AnalysisAsOf: snapshot.AnalysisAsOf, EngineVersion: snapshot.EngineVersion,
		FactSetSHA256: snapshot.FactSetSHA256, InputSHA256: snapshot.AnalysisInputSHA256,
		ResultJSON: body, Synthetic: snapshot.Synthetic,
	})
}

func analyzeCaptured(ctx context.Context, db *sql.DB, cfg config.Config, logger *slog.Logger) error {
	snapshot, err := (app.PortfolioService{Reader: store.New(db)}).Summary(ctx, "")
	if err != nil {
		return err
	}
	id, err := saveSnapshot(ctx, db, snapshot)
	if err != nil {
		return err
	}
	logger.Info("portfolio_analysis_completed", "capture_run_id", snapshot.CaptureRunID, "analysis_id", id, "reconciled", snapshot.Report.Reconciled, "incident_count", len(snapshot.Report.Incidents), "recommendations_allowed", false)
	index, err := (app.DossierService{Reader: store.New(db), Evidence: app.NewSyntheticEvidence()}).Index(ctx, snapshot.CaptureRunID)
	if err != nil {
		return err
	}
	coverage := make(map[string]int)
	for _, dossier := range index.Dossiers {
		coverage[dossier.CoverageState]++
	}
	logger.Info("synthetic_issuer_research_completed", "capture_run_id", index.CaptureRunID, "issuer_count", len(index.Dossiers), "coverage_states", coverage, "recommendations_allowed", false)
	preview, err := (app.ProposalService{Portfolio: app.PortfolioService{Reader: store.New(db)}, Screen: app.ScreenerService{Reader: store.New(db), Config: cfg}, Research: app.DossierService{Reader: store.New(db), Evidence: app.NewSyntheticEvidence()}, DecisionHorizon: cfg.DecisionHorizon, Logger: logger}).Preview(ctx, snapshot.CaptureRunID)
	if err != nil {
		return err
	}
	logger.Info("proposal_preview_completed", "capture_run_id", preview.CaptureRunID, "state", preview.State, "gap_count", len(preview.Gaps), "diagnostic_codes", preview.DiagnosticCodes, "input_sha256", preview.InputSHA256, "recommendations_allowed", false)
	return nil
}

func openCapture(ctx context.Context, cfg config.Config, logger *slog.Logger) (*sql.DB, ingest.Runner, error) {
	dsn := os.Getenv("BOND_SCREENER_DB_DSN")
	if dsn == "" {
		return nil, ingest.Runner{}, errors.New("BOND_SCREENER_DB_DSN is required for PostgreSQL capture")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, ingest.Runner{}, errors.New("PostgreSQL initialization failed")
	}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, ingest.Runner{}, errors.New("PostgreSQL connection failed")
	}
	if err := migrations.Ensure(ctx, db); err != nil {
		db.Close()
		return nil, ingest.Runner{}, errors.New("PostgreSQL migration integrity unavailable or legacy schema unverified")
	}
	runner := ingest.Runner{
		Client: &connectors.LimitedClient{Client: connectors.NewSyntheticClient(), Policy: connectors.RetryPolicy{Attempts: 3, Timeout: 10 * time.Second, MinInterval: 20 * time.Millisecond, Backoff: 100 * time.Millisecond}},
		Store:  store.New(db), Logger: logger, SafeConfig: cfg,
	}
	return db, runner, nil
}

func printCapture(capture store.CycleStatus, asJSON bool) error {
	if asJSON {
		return json.NewEncoder(os.Stdout).Encode(capture)
	}
	last := "none"
	if capture.LastComplete != nil {
		last = capture.LastComplete.RunID
	}
	_, err := fmt.Fprintf(os.Stdout, "Latest capture: %s (%s)\nSources: %d/%d\nLast complete: %s\nLast complete stale (>24h): %t\nDecision ready: no\n", capture.Latest.RunID, capture.Latest.State, capture.CompleteSourceCount, capture.SourceCount, last, capture.LastCompleteStale)
	return err
}

func printStatus(status app.Status, asJSON bool) error {
	if asJSON {
		return json.NewEncoder(os.Stdout).Encode(status)
	}
	accounts := 0
	for _, source := range status.Sources {
		if source.Name == "t-invest-accounts" {
			accounts = source.AccountCount
		}
	}
	_, err := fmt.Fprintf(os.Stdout, "Run: %s\nState: %s\nAs of: %s\nAccounts (synthetic): %d\nRecommendations: disabled\n", status.RunID, status.State, status.AsOf.Format(time.RFC3339), accounts)
	return err
}

func serve(ctx context.Context, cfg config.Config, collector app.Collector, db *sql.DB, logger *slog.Logger) error {
	var full *workflow.Service
	var pg *workflow.PGService
	var fullBusy atomic.Bool
	var runDaily func(context.Context) error
	if db != nil {
		pg = workflow.NewPG(db, cfg, logger)
		if _, err := pg.Run(ctx, time.Now().UTC()); err != nil {
			logger.Error("initial_pg_full_analysis_failed", "code", "SYNTHETIC_PIPELINE_FAILED")
		}
		runDaily = func(ctx context.Context) error {
			if !fullBusy.CompareAndSwap(false, true) {
				return errors.New("full analysis already running")
			}
			defer fullBusy.Store(false)
			_, err := pg.Run(ctx, time.Now().UTC())
			return err
		}
	} else {
		full = workflow.New(cfg, logger)
		if err := full.Restore(ctx); err != nil {
			logger.Error("synthetic_archive_restore_failed", "code", "ARCHIVE_INTEGRITY_FAILED")
		}
		if _, err := full.Run(ctx, time.Now().UTC()); err != nil {
			logger.Error("initial_full_analysis_failed", "code", "SYNTHETIC_PIPELINE_FAILED")
		}
		runDaily = func(ctx context.Context) error {
			if !fullBusy.CompareAndSwap(false, true) {
				return errors.New("full analysis already running")
			}
			defer fullBusy.Store(false)
			_, err := full.Run(ctx, time.Now().UTC())
			return err
		}
	}
	go schedule(ctx, cfg, runDaily, logger)
	webServer := web.Server{StatePath: cfg.StatePath, AllowedHost: cfg.ListenAddress, Logger: logger}
	if cfg.Mode == "mock" && cfg.IngestionBackend != "postgres" {
		webServer.CoverageProbe = coverage.RunSynthetic
	}
	if db != nil {
		webServer.VaultStatus = pg.VaultStatus
		webServer.AnalysisStatus = func() (workflow.Status, error) { return pg.Status(ctx) }
		webServer.AnalysisRuns = func() ([]workflow.Manifest, error) { return pg.ListRuns(ctx) }
		webServer.AnalysisRun = func(runID string) (workflow.RunArchive, error) { return pg.LoadRun(ctx, runID) }
		webServer.AnalysisCompare = func(left, right string) (workflow.RunComparison, error) { return pg.CompareRuns(ctx, left, right) }
		webServer.CaptureStatus = func(ctx context.Context) (store.CycleStatus, error) {
			reader, err := pg.CaptureReader(ctx, "")
			if err != nil {
				return store.CycleStatus{}, err
			}
			return reader.LatestStatus(ctx)
		}
		webServer.PortfolioSummary = func(ctx context.Context, runID string) (app.PortfolioSnapshot, error) {
			var snapshot app.PortfolioSnapshot
			_, err := pg.PinnedStage(ctx, runID, "PORTFOLIO", &snapshot)
			return snapshot, err
		}
		webServer.BondAnalyze = pg.PinnedBond
		webServer.Screen = pg.PinnedScreen
		webServer.DossierIndex = func(ctx context.Context, runID string) (app.DossierIndex, error) {
			var index app.DossierIndex
			_, err := pg.PinnedStage(ctx, runID, "ISSUER_DOSSIERS", &index)
			return index, err
		}
		webServer.Dossier = pg.PinnedDossier
		webServer.DossierSource = pg.PinnedSource
		webServer.Proposals = func(ctx context.Context, runID string) (app.ProposalPreview, error) {
			var preview app.ProposalPreview
			_, err := pg.PinnedStage(ctx, runID, "PROPOSALS", &preview)
			return preview, err
		}
		webServer.Memo = pg.PinnedMemo
		webServer.StartAnalysis = func() error {
			if !fullBusy.CompareAndSwap(false, true) {
				return errors.New("full analysis already running")
			}
			go func() {
				defer fullBusy.Store(false)
				if _, err := pg.Run(ctx, time.Now().UTC()); err != nil {
					logger.Error("on_demand_pg_full_analysis_failed", "code", "SYNTHETIC_PIPELINE_FAILED")
				}
			}()
			return nil
		}
	} else {
		webServer.AnalysisStatus = func() (workflow.Status, error) { return workflow.Load(cfg.StatePath) }
		webServer.AnalysisRuns = func() ([]workflow.Manifest, error) { return workflow.ListRuns(cfg.StatePath) }
		webServer.AnalysisRun = func(runID string) (workflow.RunArchive, error) { return workflow.LoadRun(cfg.StatePath, runID) }
		webServer.AnalysisCompare = func(left, right string) (workflow.RunComparison, error) {
			return workflow.CompareRuns(cfg.StatePath, left, right)
		}
		webServer.SyntheticDecision = func(ctx context.Context, runID string) (workflow.SyntheticDecision, error) {
			return workflow.PinnedSyntheticDecision(ctx, cfg.StatePath, runID)
		}
		webServer.CaptureStatus = full.Reader.LatestStatus
		portfolio := app.PortfolioService{Reader: full.Reader}
		screen := app.ScreenerService{Reader: full.Reader, Config: cfg}
		webServer.PortfolioSummary = func(ctx context.Context, runID string) (app.PortfolioSnapshot, error) {
			if err := ctx.Err(); err != nil {
				return app.PortfolioSnapshot{}, err
			}
			var snapshot app.PortfolioSnapshot
			_, err := workflow.PinnedStage(cfg.StatePath, runID, "PORTFOLIO", &snapshot)
			return snapshot, err
		}
		webServer.BondAnalyze = portfolio.AnalyzeBond
		webServer.Screen = func(ctx context.Context, runID string, filters screener.Filters) (app.ScreenerSnapshot, error) {
			if err := ctx.Err(); err != nil {
				return app.ScreenerSnapshot{}, err
			}
			if reflect.DeepEqual(filters, screener.DefaultFilters()) {
				var snapshot app.ScreenerSnapshot
				_, err := workflow.PinnedStage(cfg.StatePath, runID, "SCREENER", &snapshot)
				return snapshot, err
			}
			return screen.Screen(ctx, runID, filters) // Custom filters are labeled current-config research views.
		}
		webServer.DossierIndex = func(ctx context.Context, runID string) (app.DossierIndex, error) {
			if err := ctx.Err(); err != nil {
				return app.DossierIndex{}, err
			}
			var index app.DossierIndex
			_, err := workflow.PinnedStage(cfg.StatePath, runID, "ISSUER_DOSSIERS", &index)
			return index, err
		}
		webServer.Dossier = func(ctx context.Context, runID, issuerRef string) (app.IssuerDossier, error) {
			if err := ctx.Err(); err != nil {
				return app.IssuerDossier{}, err
			}
			return workflow.PinnedDossier(cfg.StatePath, runID, issuerRef)
		}
		webServer.DossierSource = func(ctx context.Context, runID, issuerRef, artifactID string) ([]byte, string, error) {
			if err := ctx.Err(); err != nil {
				return nil, "", err
			}
			return workflow.PinnedSource(cfg.StatePath, runID, issuerRef, artifactID)
		}
		webServer.Proposals = func(ctx context.Context, runID string) (app.ProposalPreview, error) {
			if err := ctx.Err(); err != nil {
				return app.ProposalPreview{}, err
			}
			var preview app.ProposalPreview
			_, err := workflow.PinnedStage(cfg.StatePath, runID, "PROPOSALS", &preview)
			return preview, err
		}
		webServer.Memo = func(ctx context.Context, runID, issuerRef string) (app.MemoReport, error) {
			if err := ctx.Err(); err != nil {
				return app.MemoReport{}, err
			}
			return workflow.PinnedMemo(cfg.StatePath, runID, issuerRef)
		}
		webServer.StartAnalysis = func() error {
			if workflow.Paused(cfg.StatePath) {
				return errors.New("full analysis paused")
			}
			if !fullBusy.CompareAndSwap(false, true) {
				return errors.New("full analysis already running")
			}
			go func() {
				defer fullBusy.Store(false)
				if _, err := full.Run(ctx, time.Now().UTC()); err != nil {
					logger.Error("on_demand_full_analysis_failed", "code", "SYNTHETIC_PIPELINE_FAILED")
				}
			}()
			return nil
		}
	}
	server := &http.Server{Addr: cfg.ListenAddress, Handler: webServer.Handler(), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	logger.Info("server_started", "address", cfg.ListenAddress, "mode", cfg.Mode)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func schedule(ctx context.Context, cfg config.Config, runDaily func(context.Context) error, logger *slog.Logger) {
	location, _ := time.LoadLocation(cfg.MarketTimezone)
	for {
		next := nextDaily(time.Now(), cfg.DailyTime, location)
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			if err := runDaily(ctx); err != nil {
				logger.Error("scheduled_analysis_failed", "error", err)
			}
		}
	}
}

func nextDaily(now time.Time, hhmm string, location *time.Location) time.Time {
	clock, _ := time.Parse("15:04", hhmm)
	local := now.In(location)
	next := time.Date(local.Year(), local.Month(), local.Day(), clock.Hour(), clock.Minute(), 0, 0, location)
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next
}
