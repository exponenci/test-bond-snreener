package app

import (
	"errors"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/optimizer"
)

// OptimizerDemo is an isolated hypothetical research case. It is never built
// from owner account captures and does not authorize an order.
type OptimizerDemo struct {
	Label                 string           `json:"label"`
	CaptureRef            string           `json:"capture_ref"`
	PortfolioRef          string           `json:"portfolio_ref"`
	AsOf                  time.Time        `json:"as_of"`
	Horizon               time.Time        `json:"horizon"`
	Synthetic             bool             `json:"synthetic"`
	RecommendationAllowed bool             `json:"recommendation_allowed"`
	OrdersAllowed         bool             `json:"orders_allowed"`
	Result                optimizer.Result `json:"result"`
}

func BuildOptimizerDemo() (OptimizerDemo, error) {
	in := optimizer.SyntheticFixture()
	result, err := optimizer.Evaluate(in)
	if err != nil {
		return OptimizerDemo{}, err
	}
	if !in.Current.Synthetic || !in.Gates.Synthetic || !result.Synthetic || result.RecommendationAllowed || result.ResultSHA256 == "" {
		return OptimizerDemo{}, errors.New("optimizer demo safety boundary violated")
	}
	return OptimizerDemo{
		Label:        "HYPOTHETICAL_SYNTHETIC_RESEARCH_ONLY",
		CaptureRef:   in.CaptureRef,
		PortfolioRef: in.PortfolioRef,
		AsOf:         in.Current.AsOf,
		Horizon:      in.Current.Horizon,
		Synthetic:    true,
		Result:       result,
	}, nil
}
