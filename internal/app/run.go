package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/sigaziev/bond-screener/internal/config"
)

const EngineVersion = "m0-mock-v1"

type Source struct {
	Name         string `json:"name"`
	State        string `json:"state"`
	AccountCount int    `json:"account_count,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

type Status struct {
	RunID                  string    `json:"run_id"`
	AsOf                   time.Time `json:"as_of"`
	CompletedAt            time.Time `json:"completed_at"`
	State                  string    `json:"state"`
	Mode                   string    `json:"mode"`
	InputSHA256            string    `json:"input_sha256"`
	ConfigSHA256           string    `json:"config_sha256"`
	InputSnapshot          RunInput  `json:"input_snapshot"`
	EngineVersion          string    `json:"engine_version"`
	DecisionHorizon        string    `json:"decision_horizon"`
	Sources                []Source  `json:"sources"`
	RecommendationsAllowed bool      `json:"recommendations_allowed"`
	DataGaps               []string  `json:"data_gaps"`
	FailureCode            string    `json:"failure_code,omitempty"`
}

// RunInput is an allowlist of replayable inputs; credentials and account identifiers do not belong here.
type RunInput struct {
	SchemaVersion int         `json:"schema_version"`
	AsOf          time.Time   `json:"as_of"`
	Config        RunConfig   `json:"config"`
	Sources       []RunSource `json:"sources"`
}

type RunConfig struct {
	Mode                  string `json:"mode"`
	IngestionBackend      string `json:"ingestion_backend"`
	ListenAddress         string `json:"listen_address"`
	StatePath             string `json:"state_path"`
	DailyTime             string `json:"daily_time"`
	MarketTimezone        string `json:"market_timezone"`
	DecisionHorizon       string `json:"decision_horizon"`
	CommissionBPS         int64  `json:"commission_bps"`
	EstimatedIncomeTaxBPS int64  `json:"estimated_income_tax_bps"`
	StressLossBudgetBPS   int64  `json:"stress_loss_budget_bps"`
	InitialBudgetKopecks  int64  `json:"initial_budget_kopecks"`
	PlannedBudgetKopecks  int64  `json:"planned_budget_kopecks"`
}

type RunSource struct {
	Name         string `json:"name"`
	State        string `json:"state"`
	AccountCount int    `json:"account_count,omitempty"`
}

func snapshotConfig(cfg config.Config) RunConfig {
	return RunConfig{
		Mode: cfg.Mode, IngestionBackend: cfg.IngestionBackend, ListenAddress: cfg.ListenAddress, StatePath: cfg.StatePath,
		DailyTime: cfg.DailyTime, MarketTimezone: cfg.MarketTimezone,
		DecisionHorizon: cfg.DecisionHorizon, CommissionBPS: cfg.CommissionBPS,
		EstimatedIncomeTaxBPS: cfg.EstimatedIncomeTaxBPS,
		StressLossBudgetBPS:   cfg.StressLossBudgetBPS,
		InitialBudgetKopecks:  cfg.InitialBudgetKopecks,
		PlannedBudgetKopecks:  cfg.PlannedBudgetKopecks,
	}
}

func (status *Status) captureInput(cfg config.Config, sources []Source) error {
	status.InputSnapshot = RunInput{SchemaVersion: 1, AsOf: status.AsOf, Config: snapshotConfig(cfg)}
	for _, source := range sources {
		status.InputSnapshot.Sources = append(status.InputSnapshot.Sources, RunSource{
			Name: source.Name, State: source.State, AccountCount: source.AccountCount,
		})
	}
	input, err := json.Marshal(status.InputSnapshot)
	if err != nil {
		return fmt.Errorf("encode run input: %w", err)
	}
	configuration, err := json.Marshal(status.InputSnapshot.Config)
	if err != nil {
		return fmt.Errorf("encode run config: %w", err)
	}
	inputHash := sha256.Sum256(input)
	configHash := sha256.Sum256(configuration)
	status.InputSHA256 = hex.EncodeToString(inputHash[:])
	status.ConfigSHA256 = hex.EncodeToString(configHash[:])
	return nil
}

type Collector interface {
	Collect(context.Context, time.Time) ([]Source, error)
}

type CycleCollector interface {
	CollectCycle(context.Context, string, time.Time) ([]Source, error)
}

type VersionedCollector interface {
	EngineVersion() string
}

type MockCollector struct{}

func (MockCollector) Collect(ctx context.Context, _ time.Time) ([]Source, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return []Source{
		{Name: "t-invest-accounts", State: "SYNTHETIC", AccountCount: 2, Reason: "two anonymous mock ordinary accounts"},
		{Name: "moex-universe", State: "UNVERIFIED", Reason: "provider access and coverage pending"},
		{Name: "cbr-curve", State: "UNVERIFIED", Reason: "provider access and coverage pending"},
	}, nil
}

type Service struct {
	cfg       config.Config
	collector Collector
	logger    *slog.Logger
	mu        sync.Mutex
}

func NewService(cfg config.Config, collector Collector, logger *slog.Logger) *Service {
	return &Service{cfg: cfg, collector: collector, logger: logger}
}

func (s *Service) Run(ctx context.Context, asOf time.Time) (Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	unlock, err := acquireRunLock(s.cfg.StatePath + ".lock")
	if err != nil {
		return Status{}, err
	}
	defer unlock()
	asOf = asOf.UTC()
	start := time.Now().UTC()
	runID := fmt.Sprintf("%d", start.UnixNano())
	s.logger.Info("analysis_started", "run_id", runID, "mode", s.cfg.Mode)
	status := Status{
		RunID: runID, AsOf: asOf, CompletedAt: time.Now().UTC(), State: "MOCK_ONLY",
		Mode: s.cfg.Mode, EngineVersion: EngineVersion, DecisionHorizon: s.cfg.DecisionHorizon,
		RecommendationsAllowed: false,
	}
	if versioned, ok := s.collector.(VersionedCollector); ok {
		status.EngineVersion = versioned.EngineVersion()
	}
	if err := status.captureInput(s.cfg, nil); err != nil {
		return Status{}, err
	}
	var sources []Source
	if cycleCollector, ok := s.collector.(CycleCollector); ok {
		sources, err = cycleCollector.CollectCycle(ctx, runID, asOf)
	} else {
		sources, err = s.collector.Collect(ctx, asOf)
	}
	if err != nil {
		status.State = "FAILED"
		status.CompletedAt = time.Now().UTC()
		status.FailureCode = "COLLECTION_FAILED"
		status.DataGaps = []string{"collection failed; inspect local diagnostics"}
		if saveErr := SaveStatus(s.cfg.StatePath, status); saveErr != nil {
			s.logger.Error("analysis_failed", "run_id", runID, "failure_code", status.FailureCode, "persistence_error", saveErr)
			return status, errors.Join(fmt.Errorf("collect sources: %w", err), fmt.Errorf("persist failed run status: %w", saveErr))
		}
		s.logger.Error("analysis_failed", "run_id", runID, "failure_code", status.FailureCode)
		return status, fmt.Errorf("collect sources: %w", err)
	}
	if err := status.captureInput(s.cfg, sources); err != nil {
		return Status{}, err
	}
	status.CompletedAt = time.Now().UTC()
	status.Sources = sources
	status.DataGaps = []string{"broker account and operations access unverified", "instrument coverage and executable prices unverified", "no recommendation engine or live analysis in M0"}
	if err := SaveStatus(s.cfg.StatePath, status); err != nil {
		s.logger.Error("analysis_failed", "run_id", runID, "error", err)
		return Status{}, err
	}
	s.logger.Info("analysis_completed", "run_id", runID, "state", status.State, "input_sha256", status.InputSHA256)
	return status, nil
}

func SaveStatus(path string, status Status) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if status.RunID != "" {
		for _, char := range status.RunID {
			if char < '0' || char > '9' {
				return fmt.Errorf("invalid run ID")
			}
		}
		archiveDir := filepath.Join(filepath.Dir(path), "runs")
		if err := os.MkdirAll(archiveDir, 0700); err != nil {
			return err
		}
		if err := saveAtomic(filepath.Join(archiveDir, status.RunID+".json"), status, true); err != nil {
			return err
		}
	}
	return saveAtomic(path, status, false)
}

func saveAtomic(path string, status Status, createOnly bool) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".status-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err := f.Chmod(0600); err != nil {
		return err
	}
	if err := json.NewEncoder(f).Encode(status); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if createOnly {
		return os.Link(f.Name(), path)
	}
	return os.Rename(f.Name(), path)
}

func acquireRunLock(path string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("analysis already running or lock unavailable: %w", err)
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}

func LoadStatus(path string) (Status, error) {
	f, err := os.Open(path)
	if err != nil {
		return Status{}, err
	}
	defer f.Close()
	var status Status
	if err := json.NewDecoder(f).Decode(&status); err != nil {
		return Status{}, err
	}
	return status, nil
}
