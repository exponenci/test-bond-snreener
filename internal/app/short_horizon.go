package app

import (
	"context"
	"errors"

	"github.com/sigaziev/bond-screener/internal/analytics/shorthorizon"
)

// ShortHorizonMarketSource is the source boundary for point-in-time trade bars.
// A later provider adapter must preserve source and publication timestamps.
type ShortHorizonMarketSource interface {
	Snapshot(context.Context) (shorthorizon.Input, error)
}
type ShortHorizonSignalSource interface {
	Signal(context.Context) (shorthorizon.Report, error)
}

type ShortHorizonService struct {
	Market   ShortHorizonMarketSource
	Settings shorthorizon.Settings
}

func (s ShortHorizonService) Run(ctx context.Context) (shorthorizon.Report, error) {
	if s.Market == nil {
		return shorthorizon.Report{}, errors.New("short-horizon market source unavailable")
	}
	in, err := s.Market.Snapshot(ctx)
	if err != nil {
		return shorthorizon.Report{}, err
	}
	return shorthorizon.Evaluate(in, s.Settings)
}

type ShortHorizonOutcomeService struct {
	Market       ShortHorizonMarketSource
	SignalMarket ShortHorizonMarketSource
	SavedSignal  ShortHorizonSignalSource
}

func (s ShortHorizonOutcomeService) Check(ctx context.Context) (shorthorizon.OutcomeReport, error) {
	if s.Market == nil || s.SignalMarket == nil || s.SavedSignal == nil {
		return shorthorizon.OutcomeReport{}, errors.New("short-horizon outcome sources unavailable")
	}
	signal, err := s.SavedSignal.Signal(ctx)
	if err != nil {
		return shorthorizon.OutcomeReport{}, err
	}
	original, err := s.SignalMarket.Snapshot(ctx)
	if err != nil {
		return shorthorizon.OutcomeReport{}, err
	}
	in, err := s.Market.Snapshot(ctx)
	if err != nil {
		return shorthorizon.OutcomeReport{}, err
	}
	return shorthorizon.CheckOutcome(signal, original, in)
}
