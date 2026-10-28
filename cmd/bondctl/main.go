package main

import (
	"context"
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

	"github.com/sigaziev/bond-screener/internal/app"
	"github.com/sigaziev/bond-screener/internal/config"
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
		return errors.New("usage: bondctl <run|serve|status> [-config path] [-json]")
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
	switch command {
	case "run":
		status, err := app.NewService(cfg, app.MockCollector{}, logger).Run(ctx, time.Now())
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
		return serve(ctx, cfg, logger)
	default:
		return fmt.Errorf("unknown command %q", command)
	}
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

func serve(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	service := app.NewService(cfg, app.MockCollector{}, logger)
	if _, err := service.Run(ctx, time.Now()); err != nil {
		return err
	}
	go schedule(ctx, cfg, service, logger)
	server := &http.Server{Addr: cfg.ListenAddress, Handler: web.Server{StatePath: cfg.StatePath, Logger: logger}.Handler(), ReadHeaderTimeout: 5 * time.Second}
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
