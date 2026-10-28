package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/config"
)

type failedCollector struct{}

var errProviderUnavailable = errors.New("provider unavailable")

func (failedCollector) Collect(context.Context, time.Time) ([]Source, error) {
	return nil, errProviderUnavailable
}

func TestMockRunPersistsBlockedStatus(t *testing.T) {
	path := filepath.Join(t.TempDir(), "status.json")
	cfg := config.Config{
		Mode: "mock", ListenAddress: "127.0.0.1:8080", StatePath: path,
		DailyTime: "07:00", MarketTimezone: "Europe/Moscow", DecisionHorizon: "2027-12-31",
		CommissionBPS: 4, EstimatedIncomeTaxBPS: 1500, StressLossBudgetBPS: 500,
		InitialBudgetKopecks: 30000000, PlannedBudgetKopecks: 150000000,
	}
	service := NewService(cfg, MockCollector{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	asOf := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)
	first, err := service.Run(context.Background(), asOf)
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Run(context.Background(), asOf)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := LoadStatus(path)
	if err != nil {
		t.Fatal(err)
	}
	if first.InputSHA256 != second.InputSHA256 || first.RecommendationsAllowed || stored.RunID != second.RunID {
		t.Fatalf("mock reproducibility/safety failed: first=%+v second=%+v stored=%+v", first, second, stored)
	}
	if len(stored.Sources) != 3 || stored.Sources[0].AccountCount != 2 || len(stored.DataGaps) == 0 {
		t.Fatalf("mock source status incomplete: %+v", stored)
	}
	archived, err := LoadStatus(filepath.Join(filepath.Dir(path), "runs", first.RunID+".json"))
	if err != nil || archived.RunID != first.RunID {
		t.Fatalf("first run archive unavailable: status=%+v err=%v", archived, err)
	}
	if archived.InputSnapshot.Config != snapshotConfig(cfg) ||
		!archived.InputSnapshot.AsOf.Equal(asOf) ||
		archived.InputSnapshot.SchemaVersion != 1 ||
		len(archived.InputSnapshot.Sources) != 3 {
		t.Fatalf("archive is missing replay inputs: %+v", archived.InputSnapshot)
	}
	input, err := json.Marshal(archived.InputSnapshot)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(input), "two anonymous mock ordinary accounts") {
		t.Fatal("diagnostic reason leaked into replay input")
	}
	configBytes, err := json.Marshal(archived.InputSnapshot.Config)
	if err != nil {
		t.Fatal(err)
	}
	inputHash, configHash := sha256.Sum256(input), sha256.Sum256(configBytes)
	if archived.InputSHA256 != hex.EncodeToString(inputHash[:]) || archived.ConfigSHA256 != hex.EncodeToString(configHash[:]) {
		t.Fatal("archived input/config does not match its hashes")
	}
}

func TestFailedRunIsVisible(t *testing.T) {
	path := filepath.Join(t.TempDir(), "status.json")
	cfg := config.Config{Mode: "mock", StatePath: path}
	service := NewService(cfg, failedCollector{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := service.Run(context.Background(), time.Now()); err == nil {
		t.Fatal("expected collection failure")
	}
	status, err := LoadStatus(path)
	if err != nil {
		t.Fatal(err)
	}
	if status.State != "FAILED" || status.FailureCode != "COLLECTION_FAILED" || status.RecommendationsAllowed {
		t.Fatalf("failure was not visible and safe: %+v", status)
	}
	if status.InputSnapshot.Config.Mode != cfg.Mode || status.InputSHA256 == "" {
		t.Fatalf("failed run lost its replay context: %+v", status)
	}
}

func TestCollectionAndStatusPersistenceFailuresAreBothReported(t *testing.T) {
	path := filepath.Join(t.TempDir(), "status.json")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Mode: "mock", StatePath: path}
	service := NewService(cfg, failedCollector{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	status, err := service.Run(context.Background(), time.Now())
	if !errors.Is(err, errProviderUnavailable) || !strings.Contains(err.Error(), "persist failed run status") {
		t.Fatalf("expected collection and persistence errors, got %v", err)
	}
	if status.State != "FAILED" || status.RunID == "" {
		t.Fatalf("failed status not returned: %+v", status)
	}
	archived, archiveErr := LoadStatus(filepath.Join(filepath.Dir(path), "runs", status.RunID+".json"))
	if archiveErr != nil || archived.State != "FAILED" {
		t.Fatalf("failed run archive unavailable: status=%+v err=%v", archived, archiveErr)
	}
}

func TestRunArchiveCannotBeOverwritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "status.json")
	first := Status{RunID: "123", State: "MOCK_ONLY"}
	if err := SaveStatus(path, first); err != nil {
		t.Fatal(err)
	}
	if err := SaveStatus(path, Status{RunID: "123", State: "FAILED"}); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected immutable archive collision, got %v", err)
	}
	archived, err := LoadStatus(filepath.Join(filepath.Dir(path), "runs", "123.json"))
	if err != nil || archived.State != first.State {
		t.Fatalf("archive changed: status=%+v err=%v", archived, err)
	}
}
