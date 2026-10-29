package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/sigaziev/bond-screener/internal/app"
	"github.com/sigaziev/bond-screener/internal/config"
	"github.com/sigaziev/bond-screener/internal/connectors"
	"github.com/sigaziev/bond-screener/internal/ingest"
	"github.com/sigaziev/bond-screener/internal/store"
	"github.com/sigaziev/bond-screener/internal/web"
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
		return errors.New("usage: bondctl <run|serve|status|capture-status|capture-resume|capture-replay|portfolio summary|bond analyze> [-config path] [-json]")
	}
	command := args[0]
	if (command == "portfolio" || command == "bond") && len(args) > 1 {
		command += " " + args[1]
		args = append([]string{command}, args[2:]...)
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	configPath := flags.String("config", "configs/local.example.json", "configuration file")
	jsonOutput := flags.Bool("json", false, "print JSON output")
	runID := flags.String("run-id", "", "completed capture run ID; defaults to latest")
	isin := flags.String("isin", "", "ISIN for bond analysis")
	statementFile := flags.String("statement-file", "", "synthetic operation CSV for one-time preview")
	openingFile := flags.String("opening-file", "", "synthetic opening CSV for one-time preview")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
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
	switch command {
	case "run":
		status, err := app.NewService(cfg, collector, logger).Run(ctx, time.Now())
		if err != nil {
			return err
		}
		if db != nil {
			if err := analyzeCaptured(ctx, db, logger); err != nil {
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
		if db == nil {
			return errors.New("portfolio summary requires ingestion_backend=postgres")
		}
		portfolio := app.PortfolioService{Reader: store.New(db)}
		var snapshot app.PortfolioSnapshot
		var err error
		if *statementFile != "" || *openingFile != "" {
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
		} else {
			snapshot, err = portfolio.Summary(ctx, *runID)
		}
		if err != nil {
			return err
		}
		if !snapshot.ImportPreview {
			if _, err := saveSnapshot(ctx, db, snapshot); err != nil {
				return err
			}
		}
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
		if db == nil {
			return errors.New("bond analyze requires ingestion_backend=postgres")
		}
		result, err := (app.PortfolioService{Reader: store.New(db)}).AnalyzeBond(ctx, *runID, *isin)
		if err != nil {
			return err
		}
		if *jsonOutput {
			return json.NewEncoder(os.Stdout).Encode(result)
		}
		_, err = fmt.Fprintf(os.Stdout, "Capture: %s\nISIN: %s\nState: %s\nReason: %s\n", result.CaptureRunID, result.ISIN, result.State, result.Reason)
		if err != nil {
			return err
		}
		if result.Analysis != nil {
			_, err = fmt.Fprintf(os.Stdout, "Clean: %d kopecks\nDirty: %d kopecks\nAccrued: %d kopecks\nYTM: %.8f (%s)\nYTW: %.8f\nMacaulay duration: %.6f years\n", result.Analysis.CleanKopecks, result.Analysis.DirtyKopecks, result.Analysis.AccruedKopecks, result.Analysis.YTM.Value, result.Analysis.YieldMethod, result.Analysis.YTW.Value, result.Analysis.MacaulayDurationYears.Value)
		}
		return err
	default:
		return fmt.Errorf("unknown command %q", command)
	}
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

func analyzeCaptured(ctx context.Context, db *sql.DB, logger *slog.Logger) error {
	snapshot, err := (app.PortfolioService{Reader: store.New(db)}).Summary(ctx, "")
	if err != nil {
		return err
	}
	id, err := saveSnapshot(ctx, db, snapshot)
	if err != nil {
		return err
	}
	logger.Info("portfolio_analysis_completed", "capture_run_id", snapshot.CaptureRunID, "analysis_id", id, "reconciled", snapshot.Report.Reconciled, "incident_count", len(snapshot.Report.Incidents), "recommendations_allowed", false)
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
	service := app.NewService(cfg, collector, logger)
	if _, err := service.Run(ctx, time.Now()); err != nil {
		return err
	}
	if db != nil {
		if err := analyzeCaptured(ctx, db, logger); err != nil {
			return err
		}
	}
	go schedule(ctx, cfg, service, db, logger)
	webServer := web.Server{StatePath: cfg.StatePath, Logger: logger}
	if db != nil {
		webServer.CaptureStatus = store.New(db).LatestStatus
		portfolio := app.PortfolioService{Reader: store.New(db)}
		webServer.PortfolioSummary = portfolio.Summary
		webServer.BondAnalyze = portfolio.AnalyzeBond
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

func schedule(ctx context.Context, cfg config.Config, service *app.Service, db *sql.DB, logger *slog.Logger) {
	location, _ := time.LoadLocation(cfg.MarketTimezone)
	for {
		next := nextDaily(time.Now(), cfg.DailyTime, location)
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			if _, err := service.Run(ctx, time.Now()); err != nil {
				logger.Error("scheduled_analysis_failed", "error", err)
			} else if db != nil {
				if err := analyzeCaptured(ctx, db, logger); err != nil {
					logger.Error("scheduled_portfolio_analysis_failed", "error", err)
				}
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
