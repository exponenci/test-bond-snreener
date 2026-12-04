package shorthorizon

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

type OutcomeRow struct {
	InstrumentRef    string           `json:"instrument_ref"`
	ISIN             string           `json:"isin"`
	State            string           `json:"state"`
	TargetKopecks    int64            `json:"target_kopecks,omitempty"`
	MaxHighKopecks   int64            `json:"max_high_kopecks,omitempty"`
	VisitBarAt       time.Time        `json:"visit_bar_at,omitempty"`
	ObservedSessions int              `json:"observed_sessions"`
	WindowEnd        time.Time        `json:"window_end,omitempty"`
	Reason           string           `json:"reason,omitempty"`
	SessionOutcomes  []SessionOutcome `json:"session_outcomes,omitempty"`
}

type SessionOutcome struct {
	MarketDate     string    `json:"market_date"`
	State          string    `json:"state"`
	TargetKopecks  *int64    `json:"target_kopecks,omitempty"`
	MaxHighKopecks int64     `json:"max_high_kopecks,omitempty"`
	VisitBarAt     time.Time `json:"visit_bar_at,omitempty"`
	Reasons        []string  `json:"reasons,omitempty"`
}

type OutcomeReport struct {
	Version           string       `json:"version"`
	SignalInputSHA256 string       `json:"signal_input_sha256"`
	ReviewInputSHA256 string       `json:"review_input_sha256"`
	SignalAsOf        time.Time    `json:"signal_as_of"`
	ReviewedAsOf      time.Time    `json:"reviewed_as_of"`
	Mode              string       `json:"mode"`
	DecisionReady     bool         `json:"decision_ready"`
	Rows              []OutcomeRow `json:"rows"`
	Limitation        string       `json:"limitation"`
}

func datedOutcomes(targets []SessionTarget, dates []string, byDate map[string][]Bar, reviewDate string) []SessionOutcome {
	out := make([]SessionOutcome, 0, len(dates))
	for i, date := range dates {
		day := SessionOutcome{MarketDate: date, State: "UNSUPPORTED_TARGET"}
		if i >= len(targets) || targets[i].MarketDate != date {
			day.Reasons = []string{"SIGNAL_DATED_TARGET_MISMATCH"}
			out = append(out, day)
			continue
		}
		day.TargetKopecks = targets[i].TargetKopecks
		if day.TargetKopecks == nil || len(targets[i].Reasons) > 0 {
			day.Reasons = slices.Clone(targets[i].Reasons)
			out = append(out, day)
			continue
		}
		g := byDate[date]
		if len(g) == 0 {
			if date < reviewDate {
				day.State = "UNVERIFIED"
				day.Reasons = []string{"ELAPSED_SESSION_COVERAGE_MISSING"}
			} else {
				day.State = "PENDING"
			}
			out = append(out, day)
			continue
		}
		for _, bar := range g {
			if bar.VolumeLots > 0 && bar.HighKopecks > day.MaxHighKopecks {
				day.MaxHighKopecks = bar.HighKopecks
			}
			if day.VisitBarAt.IsZero() && bar.VolumeLots > 0 && bar.HighKopecks >= *day.TargetKopecks {
				day.VisitBarAt = bar.At
			}
		}
		switch {
		case !day.VisitBarAt.IsZero():
			day.State = "VISITED"
		case g[len(g)-1].SessionComplete:
			day.State = "NOT_VISITED"
		case date < reviewDate:
			day.State = "UNVERIFIED"
			day.Reasons = []string{"SESSION_COMPLETION_MISSING"}
		default:
			day.State = "PENDING"
		}
		out = append(out, day)
	}
	return out
}

// CheckOutcome first reproduces the saved signal from its pinned input, then
// checks subsequent complete sessions. A high-price visit is not an executable
// bid, available depth, or evidence that a proposed limit order filled.
func CheckOutcome(signal Report, original Input, observed Input) (OutcomeReport, error) {
	if signal.Version != Version || signal.DecisionReady || signal.InputSHA256 == "" || signal.CalendarSourceRef == "" || signal.CalendarRetrievedAt.IsZero() || signal.CalendarRetrievedAt.After(signal.AsOf) || signal.AsOf.IsZero() || !observed.AsOf.After(signal.AsOf) || observed.SourceRef == "" || observed.Synthetic != signal.Synthetic {
		return OutcomeReport{}, errors.New("invalid signal or review time")
	}
	if err := signal.Settings.Validate(); err != nil {
		return OutcomeReport{}, err
	}
	if signal.Mode != signal.Settings.Mode {
		return OutcomeReport{}, errors.New("signal mode mismatch")
	}
	recomputed, err := Evaluate(original, signal.Settings)
	if err != nil {
		return OutcomeReport{}, err
	}
	savedBytes, err := json.Marshal(signal)
	if err != nil {
		return OutcomeReport{}, err
	}
	recomputedBytes, err := json.Marshal(recomputed)
	if err != nil || !bytes.Equal(savedBytes, recomputedBytes) {
		return OutcomeReport{}, errors.New("saved signal differs from original input replay")
	}
	data, err := json.Marshal(observed)
	if err != nil {
		return OutcomeReport{}, err
	}
	h := sha256.Sum256(data)
	out := OutcomeReport{Version: Version, SignalInputSHA256: signal.InputSHA256, ReviewInputSHA256: hex.EncodeToString(h[:]), SignalAsOf: signal.AsOf, ReviewedAsOf: observed.AsOf, Mode: signal.Mode, Rows: []OutcomeRow{}, Limitation: "A visited trade-bar high does not prove an executable exit, order priority, size, net profit, or a filled trade. The local original input and saved report are not authenticated or immutable."}
	byRef := map[string]Bond{}
	for _, b := range observed.Bonds {
		if b.InstrumentRef == "" || byRef[b.InstrumentRef].InstrumentRef != "" {
			return OutcomeReport{}, errors.New("missing or duplicate observed instrument_ref")
		}
		byRef[b.InstrumentRef] = b
	}
	for _, r := range signal.Rows {
		row := OutcomeRow{InstrumentRef: r.InstrumentRef, ISIN: r.ISIN, State: "UNVERIFIED"}
		if r.State != "RESEARCH_CANDIDATE" || r.TargetKopecks == nil || *r.TargetKopecks <= 0 {
			row.Reason = "signal was not a priced research candidate"
			out.Rows = append(out.Rows, row)
			continue
		}
		row.TargetKopecks = *r.TargetKopecks
		b, ok := byRef[r.InstrumentRef]
		if !ok || b.ISIN != r.ISIN || b.PriceConvention != "DIRTY_KOPECKS_PER_BOND" || !b.HistoryComplete || b.HistorySourceRef == "" || b.HistoryPublishedAt.IsZero() || b.HistoryRetrievedAt.IsZero() || b.HistoryPublishedAt.After(b.HistoryRetrievedAt) || b.HistoryRetrievedAt.After(observed.AsOf) {
			row.Reason = "missing or mismatched outcome evidence"
			out.Rows = append(out.Rows, row)
			continue
		}
		if !validCalendar(observed.Calendar, observed.AsOf) || !slices.Equal(signal.ExpectedSessions, calendarWindowDates(observed.Calendar.Dates, signal.AsOf, signal.Settings)) || len(signal.ExpectedSessions) != signal.Settings.HorizonSessions {
			row.Reason = "session calendar missing or changed since signal"
			out.Rows = append(out.Rows, row)
			continue
		}
		bars := slices.Clone(b.Bars)
		slices.SortFunc(bars, func(a, c Bar) int { return a.At.Compare(c.At) })
		valid := true
		for i, bar := range bars {
			if !validBar(bar, observed.AsOf) || i > 0 && bar.StartAt.Before(bars[i-1].At) || i+1 < len(bars) && bar.MarketDate == bars[i+1].MarketDate && bar.SessionComplete || i+1 < len(bars) && bar.MarketDate != bars[i+1].MarketDate && !bar.SessionComplete {
				valid = false
				break
			}
		}
		if !valid {
			row.Reason = "invalid outcome bar provenance or values"
			out.Rows = append(out.Rows, row)
			continue
		}
		byDate := make(map[string][]Bar, len(signal.ExpectedSessions))
		for _, bar := range bars {
			if !bar.At.After(signal.AsOf) {
				continue
			}
			if !slices.Contains(signal.ExpectedSessions, bar.MarketDate) {
				continue
			}
			if bar.StartAt.Before(signal.AsOf) {
				row.Reason = "outcome bar straddles signal time"
				valid = false
				break
			}
			byDate[bar.MarketDate] = append(byDate[bar.MarketDate], bar)
		}
		if !valid {
			row.State = "UNVERIFIED"
			out.Rows = append(out.Rows, row)
			continue
		}
		reviewDate := observed.AsOf.In(moscow()).Format("2006-01-02")
		row.SessionOutcomes = datedOutcomes(r.SessionTargets, signal.ExpectedSessions, byDate, reviewDate)
		for _, date := range signal.ExpectedSessions {
			g := byDate[date]
			if len(g) == 0 {
				if date < reviewDate {
					row.State = "UNVERIFIED"
					row.Reason = "elapsed session has no trade or zero-trade coverage bar"
				} else {
					row.State = "PENDING"
				}
				break
			}
			for _, bar := range g {
				if bar.VolumeLots > 0 && bar.HighKopecks > row.MaxHighKopecks {
					row.MaxHighKopecks = bar.HighKopecks
				}
				if row.VisitBarAt.IsZero() && bar.VolumeLots > 0 && bar.HighKopecks >= row.TargetKopecks {
					row.VisitBarAt = bar.At
				}
			}
			if g[len(g)-1].SessionComplete {
				row.ObservedSessions++
				row.WindowEnd = g[len(g)-1].At
			} else {
				if date < reviewDate {
					row.State = "UNVERIFIED"
					row.Reason = "elapsed session has no completion evidence"
				} else {
					row.State = "PENDING"
				}
				break
			}
		}
		if row.MaxHighKopecks >= row.TargetKopecks {
			row.State = "VISITED"
		} else if row.State == "UNVERIFIED" && row.Reason != "" {
			// A missing elapsed session cannot establish a miss.
		} else if row.ObservedSessions < len(signal.ExpectedSessions) {
			row.State = "PENDING"
		} else {
			row.State = "NOT_VISITED"
		}
		out.Rows = append(out.Rows, row)
	}
	return out, nil
}
