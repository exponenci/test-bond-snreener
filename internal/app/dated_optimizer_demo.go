package app

import (
	"errors"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/optimizer"
)

type DatedOptimizerDemo struct {
	Label                 string                `json:"label"`
	AsOf                  time.Time             `json:"as_of"`
	Horizon               time.Time             `json:"horizon"`
	Synthetic             bool                  `json:"synthetic"`
	RecommendationAllowed bool                  `json:"recommendation_allowed"`
	OrdersAllowed         bool                  `json:"orders_allowed"`
	Result                optimizer.DatedResult `json:"result"`
}

func BuildDatedOptimizerDemo() (DatedOptimizerDemo, error) {
	in, err := optimizer.DatedSyntheticFixture()
	if err != nil {
		return DatedOptimizerDemo{}, err
	}
	r, err := optimizer.EvaluateDated(in)
	if err != nil {
		return DatedOptimizerDemo{}, err
	}
	if !r.Synthetic || r.RecommendationAllowed || r.ResultSHA256 == "" {
		return DatedOptimizerDemo{}, errors.New("dated demo safety boundary violated")
	}
	return DatedOptimizerDemo{Label: "HYPOTHETICAL_DATED_CASHFLOWS_RESEARCH_ONLY", AsOf: in.Base.Current.AsOf, Horizon: in.Base.Current.Horizon, Synthetic: true, Result: r}, nil
}
