package ingest

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/sigaziev/bond-screener/internal/app"
)

// Collector adapts durable mock capture to the shared CLI/server cycle.
type Collector struct{ Runner Runner }

func (Collector) EngineVersion() string { return EngineVersion }

func (c Collector) Collect(ctx context.Context, asOf time.Time) ([]app.Source, error) {
	return c.CollectCycle(ctx, fmt.Sprintf("%d", time.Now().UTC().UnixNano()), asOf)
}

func (c Collector) CollectCycle(ctx context.Context, runID string, asOf time.Time) ([]app.Source, error) {
	status, err := c.Runner.Run(ctx, runID, asOf)
	if err != nil {
		// Provider errors can contain account or request data, so callers get a fixed code.
		return nil, errors.New("synthetic capture failed; inspect capture status")
	}
	return []app.Source{{
		Name: "synthetic-capture", State: status.Latest.State, AccountCount: 2,
		Reason: fmt.Sprintf("%d of %d required sources captured; no live decision readiness", status.CompleteSourceCount, status.SourceCount),
	}}, nil
}
