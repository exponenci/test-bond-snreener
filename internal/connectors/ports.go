package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// Resource identifies a provider capability, not a particular API endpoint.
type Resource string

const (
	Accounts       Resource = "accounts"
	Cash           Resource = "cash"
	Positions      Resource = "positions"
	Operations     Resource = "operations"
	PendingOrders  Resource = "pending_orders"
	Instruments    Resource = "instruments"
	Identifiers    Resource = "identifiers"
	BondTerms      Resource = "bond_terms"
	BondEvents     Resource = "bond_events"
	Issuers        Resource = "issuers"
	IssuerGroups   Resource = "issuer_groups"
	Prices         Resource = "prices"
	Calendars      Resource = "calendars"
	BondUniverse   Resource = "bond_universe"
	OrderBooks     Resource = "order_books"
	Liquidity      Resource = "liquidity"
	BenchmarkCurve Resource = "benchmark_curve"
	SourceCoverage Resource = "source_coverage"
)

var AccountResources = []Resource{Cash, Positions, Operations, PendingOrders}
var MarketResources = []Resource{Instruments, Identifiers, BondTerms, BondEvents, Issuers, IssuerGroups, Prices, Calendars, BondUniverse, OrderBooks, Liquidity, BenchmarkCurve, SourceCoverage}

type Request struct {
	Resource   Resource
	Provider   string
	AccountRef string
	Cursor     string
}

type Page struct {
	Raw        []byte
	NextCursor string
	Source     string
	Retrieved  time.Time
}

// Client is read-only. AccountRef is opaque and must never be logged.
type Client interface {
	Accounts(context.Context) ([]string, error)
	Fetch(context.Context, Request) (Page, error)
}

type Fact struct {
	Kind          Resource        `json:"kind"`
	Key           string          `json:"key"`
	Version       int             `json:"version"`
	ObservedAt    time.Time       `json:"observed_at"`
	EffectiveFrom time.Time       `json:"effective_from"`
	EffectiveTo   *time.Time      `json:"effective_to,omitempty"`
	PublishedAt   *time.Time      `json:"published_at,omitempty"`
	Payload       json.RawMessage `json:"payload"`
}

type Envelope struct {
	Fixture string `json:"fixture"`
	Facts   []Fact `json:"facts"`
}

func Decode(raw []byte) ([]Fact, error) {
	var envelope Envelope
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, err
	}
	if envelope.Fixture != "synthetic-v1" {
		return nil, errors.New("unsupported or unlabeled fixture")
	}
	for _, fact := range envelope.Facts {
		if fact.Kind == "" || fact.Key == "" || fact.Version < 1 || fact.ObservedAt.IsZero() || fact.EffectiveFrom.IsZero() || len(fact.Payload) == 0 {
			return nil, errors.New("incomplete synthetic fact")
		}
		if fact.PublishedAt == nil {
			return nil, errors.New("synthetic fact lacks publication time")
		}
	}
	return envelope.Facts, nil
}
