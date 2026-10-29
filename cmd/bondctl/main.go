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
		return errors.New("usage: bondctl <run|serve|status|capture-status|capture-resume|capture-replay> [-config path] [-json]")
	}
	command := args[0]
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	configPath := flags.String("config", "configs/local.example.json", "configuration file")
	jsonOutput := flags.Bool("json", false, "print JSON output")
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
	default:
		return fmt.Errorf("unknown command %q", command)
	}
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
	go schedule(ctx, cfg, service, logger)
	webServer := web.Server{StatePath: cfg.StatePath, Logger: logger}
	if db != nil {
		webServer.CaptureStatus = store.New(db).LatestStatus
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

func schedule(ctx context.Context, cfg config.Config, service *app.Service, logger *slog.Logger) {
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
