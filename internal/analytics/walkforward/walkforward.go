// Package walkforward runs sealed, explicitly synthetic replay windows only.
package walkforward

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/replay"
)

const Version = "m7h-synthetic-multiwindow-v1"
const FixtureVersion = "m7h-frozen-synthetic-windows-v1"
const frozenSHA256 = "79cfcf6fb270525c7fb75d72f6b8414e90f02714aeed6eaf8bf6b0788a0e68e0"

//go:embed testdata/windows.json
var frozenFS embed.FS

type manifest struct {
	Version string            `json:"version"`
	Windows []json.RawMessage `json:"windows"`
}

type instrumentSource struct {
	Ref              string `json:"ref"`
	Kind             string `json:"kind"`
	LotSize          int64  `json:"lot_size"`
	FaceKopecks      int64  `json:"face_kopecks_per_lot"`
	DurationBPSYears int64  `json:"duration_bps_years"`
}

type observationSource struct {
	At        time.Time           `json:"at"`
	Available replay.Availability `json:"available"`
	Quotes    []quoteTuple        `json:"quotes"`
	Events    []eventTuple        `json:"events"`
}

type quoteTuple struct {
	Ref                       string
	Bid, Ask, Depth, Turnover int64
}

func (q *quoteTuple) UnmarshalJSON(data []byte) error {
	var xs []json.RawMessage
	if err := json.Unmarshal(data, &xs); err != nil || len(xs) != 5 {
		return errors.New("invalid quote tuple")
	}
	for i, v := range []any{&q.Ref, &q.Bid, &q.Ask, &q.Depth, &q.Turnover} {
		if err := json.Unmarshal(xs[i], v); err != nil {
			return err
		}
	}
	return nil
}

type eventTuple struct {
	Ref, Kind string
	Amount    int64
}

func (e *eventTuple) UnmarshalJSON(data []byte) error {
	var xs []json.RawMessage
	if err := json.Unmarshal(data, &xs); err != nil || len(xs) != 3 {
		return errors.New("invalid event tuple")
	}
	for i, v := range []any{&e.Ref, &e.Kind, &e.Amount} {
		if err := json.Unmarshal(xs[i], v); err != nil {
			return err
		}
	}
	return nil
}

type orderTuple struct {
	At   time.Time
	Ref  string
	Side string
	Lots int64
}

func (o *orderTuple) UnmarshalJSON(data []byte) error {
	var xs []json.RawMessage
	if err := json.Unmarshal(data, &xs); err != nil || len(xs) != 4 {
		return errors.New("invalid order tuple")
	}
	for i, v := range []any{&o.At, &o.Ref, &o.Side, &o.Lots} {
		if err := json.Unmarshal(xs[i], v); err != nil {
			return err
		}
	}
	return nil
}

type windowSource struct {
	ID                 string              `json:"id"`
	From               time.Time           `json:"from"`
	To                 time.Time           `json:"to"`
	TrainingEnd        time.Time           `json:"training_end"`
	ParametersFrozenAt time.Time           `json:"parameters_frozen_at"`
	ParameterVersion   string              `json:"parameter_version"`
	InitialCashKopecks int64               `json:"initial_cash_kopecks"`
	InitialHoldings    []replay.Holding    `json:"initial_holdings"`
	Instruments        []instrumentSource  `json:"instruments"`
	Assumptions        replay.Assumptions  `json:"assumptions"`
	Observations       []observationSource `json:"observations"`
	Orders             []orderTuple        `json:"orders"`
}

type WindowResult struct {
	ID                    string        `json:"id"`
	SourceSHA256          string        `json:"source_sha256"`
	OpeningNAVKopecks     int64         `json:"opening_nav_kopecks"`
	PriorTerminalExcluded []string      `json:"prior_terminal_excluded"`
	LifecycleOutcomes     []string      `json:"lifecycle_outcomes"`
	Report                replay.Report `json:"report"`
}

type Report struct {
	Version            string          `json:"version"`
	State              string          `json:"state"`
	SourceSHA256       string          `json:"source_sha256"`
	SourceBytes        json.RawMessage `json:"source_bytes"`
	ReplayVersion      string          `json:"replay_version"`
	Windows            []WindowResult  `json:"windows"`
	AnnualizedHeadline replay.Metric   `json:"annualized_headline"`
	CrossWindowES      replay.Metric   `json:"cross_window_expected_shortfall"`
	Calibration        replay.Metric   `json:"calibration"`
	DataGaps           []string        `json:"data_gaps"`
}

func hash(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func decodeStrict(data []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return errors.New("trailing fixture data")
	}
	return nil
}

func availability(base replay.Availability, ref string) replay.Availability {
	base.SourceRef += ":" + ref
	return base
}

func build(src windowSource) (replay.Input, error) {
	in := replay.Input{Synthetic: true, From: src.From, To: src.To, TrainingEnd: src.TrainingEnd, ParametersFrozenAt: src.ParametersFrozenAt, ParameterVersion: src.ParameterVersion, InitialCashKopecks: src.InitialCashKopecks, InitialHoldings: src.InitialHoldings, Assumptions: src.Assumptions}
	for _, x := range src.Instruments {
		// Static retrospective lifecycle labels never enter the replay universe.
		in.Instruments = append(in.Instruments, replay.Instrument{Ref: x.Ref, Kind: x.Kind, Lifecycle: "ACTIVE", LotSize: x.LotSize, FaceKopecksPerLot: x.FaceKopecks, DurationBPSYears: x.DurationBPSYears})
	}
	for _, s := range src.Observations {
		if s.Available.SourceRef == "" || !strings.HasPrefix(s.Available.SourceRef, "hypothetical:m7h:") {
			return replay.Input{}, errors.New("observation lacks synthetic source reference")
		}
		o := replay.Observation{At: s.At}
		for _, q := range s.Quotes {
			o.Quotes = append(o.Quotes, replay.Quote{InstrumentRef: q.Ref, Available: availability(s.Available, "quote:"+q.Ref), BidKopecks: q.Bid, AskKopecks: q.Ask, BidDepthLots: q.Depth, AskDepthLots: q.Depth, TurnoverLots: q.Turnover})
		}
		for _, e := range s.Events {
			ref := fmt.Sprintf("event:%s:%s", e.Ref, e.Kind)
			o.Events = append(o.Events, replay.Event{ID: "hypothetical:m7h:" + src.ID + ":" + ref + ":" + s.At.UTC().Format("20060102T150405Z"), InstrumentRef: e.Ref, Kind: e.Kind, AmountKopecks: e.Amount, Available: availability(s.Available, ref)})
		}
		in.Observations = append(in.Observations, o)
	}
	for _, o := range src.Orders {
		found := false
		for _, snap := range in.Observations {
			if !snap.At.Equal(o.At) {
				continue
			}
			for _, q := range snap.Quotes {
				if q.InstrumentRef == o.Ref {
					in.Orders = append(in.Orders, replay.Order{DecisionAt: o.At, InstrumentRef: o.Ref, Side: o.Side, Lots: o.Lots, EvidenceRefs: []string{q.Available.SourceRef}})
					found = true
					break
				}
			}
		}
		if !found {
			return replay.Input{}, errors.New("order lacks decision-time quote")
		}
	}
	return in, nil
}

func outcomes(in replay.Input) []string {
	var xs []string
	for _, snap := range in.Observations {
		for _, e := range snap.Events {
			if e.Kind == "DEFAULT" || e.Kind == "RECOVERY" || e.Kind == "PRINCIPAL" || e.Kind == "DELIST" || e.Kind == "RESTRUCTURE" {
				xs = append(xs, e.InstrumentRef+":"+e.Kind+":"+snap.At.UTC().Format(time.RFC3339))
			}
		}
	}
	sort.Strings(xs)
	return xs
}

// RunFrozen reads only the byte-sealed in-repository fixture; it has no owner route.
func RunFrozen() (Report, error) {
	b, err := frozenFS.ReadFile("testdata/windows.json")
	if err != nil {
		return Report{}, err
	}
	return runBytes(b)
}

func runBytes(b []byte) (Report, error) {
	if len(b) > 1<<20 || hash(b) != frozenSHA256 {
		return Report{}, errors.New("frozen fixture bytes changed")
	}
	var m manifest
	if err := decodeStrict(b, &m); err != nil {
		return Report{}, err
	}
	if m.Version != FixtureVersion || len(m.Windows) != 2 {
		return Report{}, errors.New("unexpected fixture version or window count")
	}
	var sources []windowSource
	for _, raw := range m.Windows {
		var w windowSource
		if err := decodeStrict(raw, &w); err != nil {
			return Report{}, err
		}
		sources = append(sources, w)
	}
	return runSources(b, m.Windows, sources)
}

func runSources(source []byte, raws []json.RawMessage, sources []windowSource) (Report, error) {
	if len(sources) != 2 || len(raws) != len(sources) {
		return Report{}, errors.New("requires exactly two independent synthetic windows")
	}
	r := Report{Version: Version, State: replay.StateInsufficient, SourceSHA256: hash(source), SourceBytes: append(json.RawMessage(nil), source...), ReplayVersion: replay.Version, AnnualizedHeadline: replay.Metric{State: replay.StateUndefined, Reason: "two sparse invented windows cannot support an annualized headline"}, CrossWindowES: replay.Metric{State: replay.StateUndefined, Reason: "too few independent return observations"}, Calibration: replay.Metric{State: replay.StateUndefined, Reason: "no calibrated probabilistic forecasts"}, DataGaps: []string{"Synthetic observations are not owner or historical market data", "No unseen regimes, validated tax/recovery model, or live shadow evaluation", "No production proposal or execution authority"}}
	seenIDs := map[string]bool{}
	coverage := map[string]bool{}
	priorTerminal := map[string]bool{}
	for i, src := range sources {
		if src.ID == "" || seenIDs[src.ID] || !src.To.After(src.From) || !src.TrainingEnd.Before(src.From) || src.ParametersFrozenAt.After(src.TrainingEnd) || src.ParametersFrozenAt.IsZero() || i > 0 && !src.From.After(sources[i-1].To) {
			return Report{}, errors.New("overlapping, unordered, or unfrozen evaluation windows")
		}
		seenIDs[src.ID] = true
		var excluded []string
		for ref := range priorTerminal {
			excluded = append(excluded, ref)
		}
		sort.Strings(excluded)
		for _, x := range src.Instruments {
			if priorTerminal[x.Ref] {
				return Report{}, fmt.Errorf("prior terminal instrument %s would reactivate", x.Ref)
			}
		}
		if i > 0 && reflect.DeepEqual(src.InitialHoldings, sources[i-1].InitialHoldings) && src.InitialCashKopecks == sources[i-1].InitialCashKopecks {
			return Report{}, errors.New("window reused prior opening portfolio")
		}
		in, err := build(src)
		if err != nil {
			return Report{}, err
		}
		for _, x := range in.Instruments {
			if x.Lifecycle != "ACTIVE" {
				return Report{}, errors.New("retrospective lifecycle leaked into decision universe")
			}
		}
		for _, snap := range in.Observations {
			for _, q := range snap.Quotes {
				if q.BidDepthLots == 0 && q.TurnoverLots == 0 {
					coverage["ILLIQUID"] = true
				}
			}
			for _, e := range snap.Events {
				coverage[e.Kind] = true
			}
		}
		one, err := replay.Run(in)
		if err != nil {
			return Report{}, fmt.Errorf("window %s: %w", src.ID, err)
		}
		start := one.Strategy.StartNAVKopecks
		if start <= 0 || one.CashBenchmark.StartNAVKopecks != start || one.OFZBenchmark.StartNAVKopecks != start || one.UnchangedBenchmark.StartNAVKopecks != start {
			return Report{}, errors.New("benchmark opening NAV mismatch")
		}
		for _, s := range []*replay.Summary{&one.Strategy, &one.CashBenchmark, &one.OFZBenchmark, &one.UnchangedBenchmark} {
			s.AnnualizedNetReturn = replay.Metric{State: replay.StateUndefined, Reason: "sparse invented window; annualized figure suppressed"}
			s.ExpectedShortfall = replay.Metric{State: replay.StateUndefined, Reason: "sparse invented window; tail sample inadequate"}
			s.Calibration = replay.Metric{State: replay.StateUndefined, Reason: "no predeclared probabilistic forecasts"}
		}
		one.State = replay.StateInsufficient
		one.Findings = append(one.Findings, "M7h independent synthetic window; no promotion")
		r.Windows = append(r.Windows, WindowResult{ID: src.ID, SourceSHA256: hash(raws[i]), OpeningNAVKopecks: start, PriorTerminalExcluded: excluded, LifecycleOutcomes: outcomes(in), Report: one})
		for _, snap := range in.Observations {
			for _, e := range snap.Events {
				if e.Kind == "DEFAULT" || e.Kind == "PRINCIPAL" || e.Kind == "DELIST" || e.Kind == "RESTRUCTURE" {
					priorTerminal[e.InstrumentRef] = true
				}
			}
		}
	}
	for _, kind := range []string{"DEFAULT", "RECOVERY", "PRINCIPAL", "DELIST", "RESTRUCTURE", "ILLIQUID"} {
		if !coverage[kind] {
			return Report{}, fmt.Errorf("fixture lacks %s coverage", kind)
		}
	}
	return r, nil
}
