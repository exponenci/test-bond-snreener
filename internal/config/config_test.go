package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadAndValidate(t *testing.T) {
	data, err := os.ReadFile("../../configs/local.example.json")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Mode != "mock" || cfg.CommissionBPS != 4 || cfg.EstimatedIncomeTaxBPS != 1500 {
		t.Fatalf("unexpected policy: %+v", cfg)
	}
	cfg.ListenAddress = "0.0.0.0:8080"
	if err := cfg.Validate(); err == nil {
		t.Fatal("public listener was accepted")
	}
	cfg.ListenAddress = "127.0.0.1:8080"
	cfg.Mode = "live"
	if err := cfg.Validate(); err == nil {
		t.Fatal("unproven live mode was accepted")
	}
}
