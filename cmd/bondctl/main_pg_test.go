package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/sigaziev/bond-screener/internal/config"
	"github.com/sigaziev/bond-screener/internal/workflow"
)

func pgCLIConfig(t *testing.T) (config.Config, string) {
	t.Helper()
	base := os.Getenv("BOND_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("set BOND_TEST_DATABASE_URL for native PostgreSQL integration")
	}
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatal(err)
	}
	name := "m7c_cli_" + strings.ReplaceAll(time.Now().UTC().Format("150405.000000000"), ".", "")
	if _, err := admin.Exec(`CREATE SCHEMA ` + name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(`DROP SCHEMA ` + name + ` CASCADE`); _ = admin.Close() })
	q := u.Query()
	q.Set("search_path", name)
	u.RawQuery = q.Encode()
	t.Setenv("BOND_SCREENER_DB_DSN", u.String())
	cfg := config.Config{Mode: "mock", IngestionBackend: "postgres", StatePath: filepath.Join(t.TempDir(), "unused-native-state.json"), ListenAddress: "127.0.0.1:8080", DailyTime: "07:00", MarketTimezone: "Europe/Moscow", DecisionHorizon: "2027-12-31", CommissionBPS: 4, EstimatedIncomeTaxBPS: 1500, StressLossBudgetBPS: 500, InitialBudgetKopecks: 30000000, PlannedBudgetKopecks: 150000000}
	path := filepath.Join(t.TempDir(), "config.json")
	data, _ := json.Marshal(cfg)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return cfg, path
}

func runCaptured(t *testing.T, args ...string) []byte {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	defer func() { os.Stdout = old; _ = r.Close() }()
	output := make(chan []byte, 1)
	go func() { data, _ := io.ReadAll(r); output <- data }()
	err = run(args, slog.New(slog.NewTextHandler(io.Discard, nil)))
	_ = w.Close()
	data := <-output
	if err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	return data
}

func TestPGCLIFullAnalysisDispatch(t *testing.T) {
	_, path := pgCLIConfig(t)
	var manifest workflow.Manifest
	if err := json.Unmarshal(runCaptured(t, "analyze", "-config", path, "-json"), &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.State != "COMPLETE_SYNTHETIC" || len(manifest.Stages) != 6 || manifest.RecommendationsAllowed || manifest.OrdersAllowed {
		t.Fatalf("unsafe CLI result: %+v", manifest)
	}
	var status workflow.Status
	if err := json.Unmarshal(runCaptured(t, "analysis-status", "-config", path, "-json"), &status); err != nil {
		t.Fatal(err)
	}
	if status.StorageBackend != "postgres" || status.LastComplete == nil || status.LastComplete.RunID != manifest.RunID {
		t.Fatalf("wrong backend/status: %+v", status)
	}
	var archive workflow.RunArchive
	if err := json.Unmarshal(runCaptured(t, "analysis-run", "-config", path, "-run-id", manifest.RunID, "-json"), &archive); err != nil {
		t.Fatal(err)
	}
	if archive.StorageBackend != "postgres" || archive.Manifest.ResultSHA256 != manifest.ResultSHA256 {
		t.Fatalf("wrong archive: %+v", archive)
	}
	var portfolio map[string]any
	if err := json.Unmarshal(runCaptured(t, "portfolio", "summary", "-config", path, "-json"), &portfolio); err != nil {
		t.Fatal(err)
	}
	if portfolio["capture_run_id"] != manifest.CaptureRunID {
		t.Fatalf("not pinned to PG capture: %+v", portfolio)
	}
	var bond map[string]any
	if err := json.Unmarshal(runCaptured(t, "bond", "analyze", "-config", path, "-run-id", manifest.RunID, "-isin", "SYNTHETIC0001", "-json"), &bond); err != nil {
		t.Fatal(err)
	}
	if bond["capture_run_id"] != manifest.CaptureRunID {
		t.Fatalf("bond analysis used full run ID as capture ID: %+v", bond)
	}
}

func TestPGCLISyntheticVaultCommands(t *testing.T) {
	_, path := pgCLIConfig(t)
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BOND_MOCK_VAULT_KEY_HEX", hex.EncodeToString(key))
	var runManifest workflow.Manifest
	if err := json.Unmarshal(runCaptured(t, "analyze", "-config", path, "-json"), &runManifest); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"report-vault-create", "-config", path, "-synthetic-fixture", "-run-id", runManifest.RunID, "-statement-file", "owner.csv"}, slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil {
		t.Fatal("owner report path was silently accepted")
	}
	var metadata workflow.VaultMetadata
	if err := json.Unmarshal(runCaptured(t, "report-vault-create", "-config", path, "-synthetic-fixture", "-run-id", runManifest.RunID, "-json"), &metadata); err != nil {
		t.Fatal(err)
	}
	if metadata.DecisionReady || metadata.Header.HistoricalRunInput || metadata.Header.ParentRunID != runManifest.RunID {
		t.Fatalf("unsafe CLI vault metadata: %+v", metadata)
	}
	artifactID := metadata.Header.ArtifactID
	for _, command := range []string{"report-vault-status", "report-vault-preview", "report-vault-export", "report-vault-restore-check"} {
		if err := run([]string{command, "-config", path, "-synthetic-fixture", "-run-id", runManifest.RunID, "-artifact-id", artifactID}, slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil {
			t.Fatalf("%s silently accepted an ignored run selector", command)
		}
	}
	status := runCaptured(t, "report-vault-status", "-config", path, "-synthetic-fixture", "-artifact-id", artifactID, "-json")
	if !strings.Contains(string(status), "CONTENT_UNOPENED") {
		t.Fatal("metadata status did not disclose unopened content")
	}
	preview := runCaptured(t, "report-vault-preview", "-config", path, "-synthetic-fixture", "-artifact-id", artifactID, "-json")
	if !strings.Contains(string(preview), `"historical_replay":false`) || !strings.Contains(string(preview), "ABSTAIN") || strings.Contains(string(preview), "synthetic-account-a") {
		t.Fatalf("unsafe CLI preview: %s", preview)
	}
	backup := filepath.Join(t.TempDir(), "sealed.json")
	runCaptured(t, "report-vault-export", "-config", path, "-synthetic-fixture", "-artifact-id", artifactID, "-backup-file", backup)
	info, err := os.Stat(backup)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("backup file mode: %v %v", info, err)
	}
	sealed, err := os.ReadFile(backup)
	if err != nil || strings.Contains(string(sealed), "synthetic-account-a") || strings.Contains(string(sealed), "report-deposit-a") {
		t.Fatal("backup contains plaintext or cannot be read")
	}
	checked := runCaptured(t, "report-vault-restore-check", "-config", path, "-synthetic-fixture", "-backup-file", backup, "-json")
	if !strings.Contains(string(checked), "RESTORE_CHECK_AUTHENTICATED") {
		t.Fatalf("restore check: %s", checked)
	}
	wrong := make([]byte, 32)
	if _, err := rand.Read(wrong); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BOND_MOCK_VAULT_KEY_HEX", hex.EncodeToString(wrong))
	if err := run([]string{"report-vault-restore-check", "-config", path, "-synthetic-fixture", "-backup-file", backup}, slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil {
		t.Fatal("wrong-key CLI restore check accepted")
	}
}

func TestPGServerOnDemandAndReadback(t *testing.T) {
	cfg, _ := pgCLIConfig(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cfg.ListenAddress = listener.Addr().String()
	_ = listener.Close()
	db, _, err := openCapture(context.Background(), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	serverDone := make(chan error, 1)
	go func() { serverDone <- serve(ctx, cfg, nil, db, slog.New(slog.NewTextHandler(io.Discard, nil))) }()
	base := "http://" + cfg.ListenAddress
	client := &http.Client{Timeout: 2 * time.Second}
	var first workflow.Status
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		response, getErr := client.Get(base + "/api/analysis")
		if getErr == nil {
			_ = json.NewDecoder(response.Body).Decode(&first)
			_ = response.Body.Close()
			if first.LastComplete != nil {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	if first.LastComplete == nil {
		t.Fatal("PG server did not publish startup run")
	}
	vaultKey := make([]byte, 32)
	if _, err := rand.Read(vaultKey); err != nil {
		t.Fatal(err)
	}
	vault, err := workflow.NewPG(db, cfg, nil).CreateSyntheticVault(ctx, first.LastComplete.RunID, vaultKey)
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Get(base + "/api/report-vault?artifact_id=" + url.QueryEscape(vault.Header.ArtifactID))
	if err != nil {
		t.Fatal(err)
	}
	vaultJSON, _ := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK || !strings.Contains(string(vaultJSON), "CONTENT_UNOPENED") || strings.Contains(string(vaultJSON), "synthetic-account-a") {
		t.Fatalf("PG vault metadata API: %d %s", response.StatusCode, vaultJSON)
	}
	response, err = client.Get(base + "/report-vault?artifact_id=" + url.QueryEscape(vault.Header.ArtifactID))
	if err != nil {
		t.Fatal(err)
	}
	vaultHTML, _ := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK || !strings.Contains(string(vaultHTML), "later encrypted copy") || !strings.Contains(string(vaultHTML), first.LastComplete.RunID) {
		t.Fatalf("PG vault browser: %d %s", response.StatusCode, vaultHTML)
	}
	response, err = client.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	home, _ := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK || !strings.Contains(string(home), "Legacy M0 source-status cycle is not initialized") || !strings.Contains(string(home), first.LastComplete.RunID) || strings.Contains(string(home), "No completed run is available") {
		t.Fatal("home hides full PG completion behind absent M0 status")
	}
	response, err = client.Get(base + "/api/status")
	if err != nil {
		t.Fatal(err)
	}
	statusJSON, _ := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK || !strings.Contains(string(statusJSON), `"legacy_m0_state":"NOT_RUN"`) || !strings.Contains(string(statusJSON), first.LastComplete.RunID) {
		t.Fatalf("status API hides full PG completion: %s", statusJSON)
	}
	response, err = client.Get(base + "/analysis")
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if !strings.Contains(string(page), "Storage: postgres") || !strings.Contains(string(page), "ABSTAIN") {
		t.Fatal("browser omits PG backend/abstention")
	}
	request, err := http.NewRequest(http.MethodPost, base+"/analysis/run", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Origin", base)
	response, err = client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode >= 400 {
		t.Fatalf("on-demand POST: %d", response.StatusCode)
	}
	var second workflow.Status
	for time.Now().Before(deadline) {
		response, getErr := client.Get(base + "/api/analysis")
		if getErr == nil {
			_ = json.NewDecoder(response.Body).Decode(&second)
			_ = response.Body.Close()
			if second.LastComplete != nil && second.LastComplete.RunID != first.LastComplete.RunID {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	if second.LastComplete == nil || second.LastComplete.RunID == first.LastComplete.RunID {
		t.Fatal("on-demand did not publish new PG run")
	}
	cancel()
	select {
	case err := <-serverDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server did not stop")
	}
}
