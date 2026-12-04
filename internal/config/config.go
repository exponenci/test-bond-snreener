package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/shorthorizon"
)

type Config struct {
	Mode                  string                 `json:"mode"`
	IngestionBackend      string                 `json:"ingestion_backend,omitempty"`
	ListenAddress         string                 `json:"listen_address"`
	StatePath             string                 `json:"state_path"`
	DailyTime             string                 `json:"daily_time"`
	MarketTimezone        string                 `json:"market_timezone"`
	DecisionHorizon       string                 `json:"decision_horizon"`
	CommissionBPS         int64                  `json:"commission_bps"`
	EstimatedIncomeTaxBPS int64                  `json:"estimated_income_tax_bps"`
	StressLossBudgetBPS   int64                  `json:"stress_loss_budget_bps"`
	InitialBudgetKopecks  int64                  `json:"initial_budget_kopecks"`
	PlannedBudgetKopecks  int64                  `json:"planned_budget_kopecks"`
	ShortHorizon          *shorthorizon.Settings `json:"short_horizon,omitempty"`
}

// AnalysisSnapshot contains only non-secret inputs that can affect a synthetic decision.
// Paths, listening addresses, and scheduling are operational settings, not replay inputs.
type AnalysisSnapshot struct {
	Mode                  string `json:"mode"`
	IngestionBackend      string `json:"ingestion_backend"`
	MarketTimezone        string `json:"market_timezone"`
	DecisionHorizon       string `json:"decision_horizon"`
	CommissionBPS         int64  `json:"commission_bps"`
	EstimatedIncomeTaxBPS int64  `json:"estimated_income_tax_bps"`
	StressLossBudgetBPS   int64  `json:"stress_loss_budget_bps"`
	InitialBudgetKopecks  int64  `json:"initial_budget_kopecks"`
	PlannedBudgetKopecks  int64  `json:"planned_budget_kopecks"`
}

func (c Config) AnalysisSnapshot() AnalysisSnapshot {
	backend := c.IngestionBackend
	if backend == "" {
		backend = "file"
	}
	return AnalysisSnapshot{c.Mode, backend, c.MarketTimezone, c.DecisionHorizon,
		c.CommissionBPS, c.EstimatedIncomeTaxBPS, c.StressLossBudgetBPS,
		c.InitialBudgetKopecks, c.PlannedBudgetKopecks}
}

func (s AnalysisSnapshot) ReplayConfig() Config {
	return Config{Mode: s.Mode, IngestionBackend: s.IngestionBackend,
		MarketTimezone: s.MarketTimezone, DecisionHorizon: s.DecisionHorizon,
		CommissionBPS: s.CommissionBPS, EstimatedIncomeTaxBPS: s.EstimatedIncomeTaxBPS,
		StressLossBudgetBPS:  s.StressLossBudgetBPS,
		InitialBudgetKopecks: s.InitialBudgetKopecks, PlannedBudgetKopecks: s.PlannedBudgetKopecks}
}

func Load(path string) (Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return Config{}, err
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	var cfg Config
	if err := dec.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("decode config: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return Config{}, errors.New("config must contain exactly one JSON object")
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) Validate() error {
	if c.Mode != "mock" {
		return errors.New("only mock mode is supported until provider and storage validation")
	}
	if c.IngestionBackend != "" && c.IngestionBackend != "file" && c.IngestionBackend != "postgres" {
		return errors.New("ingestion_backend must be file or postgres")
	}
	if strings.TrimSpace(c.ListenAddress) == "" || strings.TrimSpace(c.StatePath) == "" {
		return errors.New("listen_address and state_path are required")
	}
	host, _, err := net.SplitHostPort(c.ListenAddress)
	if err != nil || (host != "localhost" && !net.ParseIP(host).IsLoopback()) {
		return errors.New("listen_address must use a loopback host and port")
	}
	if _, err := time.Parse("15:04", c.DailyTime); err != nil {
		return fmt.Errorf("daily_time: %w", err)
	}
	if _, err := time.LoadLocation(c.MarketTimezone); err != nil {
		return fmt.Errorf("market_timezone: %w", err)
	}
	if _, err := time.Parse("2006-01-02", c.DecisionHorizon); err != nil {
		return fmt.Errorf("decision_horizon: %w", err)
	}
	if c.CommissionBPS < 0 || c.EstimatedIncomeTaxBPS < 0 || c.EstimatedIncomeTaxBPS > 10000 || c.StressLossBudgetBPS < 0 || c.StressLossBudgetBPS > 10000 {
		return errors.New("basis-point policy values are out of range")
	}
	if c.InitialBudgetKopecks < 0 || c.PlannedBudgetKopecks < c.InitialBudgetKopecks {
		return errors.New("budget values are out of range")
	}
	if c.ShortHorizon != nil {
		if err := c.ShortHorizon.Validate(); err != nil {
			return err
		}
	}
	return nil
}
