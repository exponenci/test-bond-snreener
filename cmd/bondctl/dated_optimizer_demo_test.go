package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/sigaziev/bond-screener/internal/app"
)

func TestDatedOptimizerDemoCLIRequiresExplicitSyntheticInput(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, args := range [][]string{
		{"dated-optimizer-demo", "-config", "../../configs/local.example.json"},
		{"dated-optimizer-demo", "-config", "../../configs/local.example.json", "-synthetic-fixture", "-run-id", "owner-run"},
	} {
		if err := run(args, logger); err == nil || !strings.Contains(err.Error(), "requires native mock mode") {
			t.Fatalf("unguarded command %v: %v", args, err)
		}
	}
	var demo app.DatedOptimizerDemo
	if err := json.Unmarshal(nativeCLI(t, "dated-optimizer-demo", "-config", "../../configs/local.example.json", "-synthetic-fixture", "-json"), &demo); err != nil {
		t.Fatal(err)
	}
	if !demo.Synthetic || demo.RecommendationAllowed || demo.OrdersAllowed || demo.Result.Comparison == nil || demo.Result.ResultSHA256 == "" || len(demo.Result.Projections) != 2 {
		t.Fatalf("unsafe CLI result: %+v", demo)
	}
}
