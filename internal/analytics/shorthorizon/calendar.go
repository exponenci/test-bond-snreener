package shorthorizon

import (
	"slices"
	"time"
)

// Calendar is a source assertion about exchange session dates, including
// zero-trade sessions and the future dates used by a saved signal. Its source
// must be captured before the decision; a later corrected calendar cannot be
// substituted into an earlier walk-forward fold.
type Calendar struct {
	SourceRef   string    `json:"source_ref"`
	PublishedAt time.Time `json:"published_at"`
	RetrievedAt time.Time `json:"retrieved_at"`
	Complete    bool      `json:"complete"`
	Dates       []string  `json:"dates"`
}

func validCalendar(c Calendar, asOf time.Time) bool {
	if c.SourceRef == "" || !c.Complete || c.PublishedAt.IsZero() || c.RetrievedAt.IsZero() || c.PublishedAt.After(c.RetrievedAt) || c.RetrievedAt.After(asOf) || len(c.Dates) == 0 || len(c.Dates) > 5000 {
		return false
	}
	last := ""
	for _, date := range c.Dates {
		parsed, err := time.Parse("2006-01-02", date)
		if err != nil || parsed.Format("2006-01-02") != date || date <= last {
			return false
		}
		last = date
	}
	return true
}

func expectedSessions(c Calendar, asOf time.Time, s Settings) []string {
	if !validCalendar(c, asOf) {
		return nil
	}
	return calendarWindowDates(c.Dates, asOf, s)
}

func calendarWindowDates(dates []string, asOf time.Time, s Settings) []string {
	date := asOf.In(moscow()).Format("2006-01-02")
	i, found := slices.BinarySearch(dates, date)
	if !found {
		return nil
	}
	if s.Mode == "intraday" {
		return []string{date}
	}
	if i+s.HorizonSessions >= len(dates) {
		return nil
	}
	return slices.Clone(dates[i+1 : i+1+s.HorizonSessions])
}

// Covered bars include one finalized interval for each elapsed session,
// including a zero-volume placeholder when the complete trade feed had no
// prints. This prevents a missing session shifting a price visit into a later
// horizon slot. The calendar itself remains a source assertion.
func calendarCoversBars(c Calendar, bars []Bar) bool {
	if len(bars) == 0 {
		return false
	}
	first, foundFirst := slices.BinarySearch(c.Dates, bars[0].MarketDate)
	last, foundLast := slices.BinarySearch(c.Dates, bars[len(bars)-1].MarketDate)
	if !foundFirst || !foundLast {
		return false
	}
	seen := make(map[string]bool, last-first+1)
	for _, bar := range bars {
		idx, found := slices.BinarySearch(c.Dates, bar.MarketDate)
		if !found || idx < first || idx > last {
			return false
		}
		seen[bar.MarketDate] = true
	}
	for _, date := range c.Dates[first : last+1] {
		if !seen[date] {
			return false
		}
	}
	return true
}
