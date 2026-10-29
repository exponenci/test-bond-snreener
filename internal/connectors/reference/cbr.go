package reference

import (
	"strconv"
	"strings"
	"time"
)

const cbrCurveURL = "https://www.cbr.ru/eng/hd_base/zcyc_params/"

var curveTenorMonths = [...]int{3, 6, 9, 12, 24, 36, 60, 84, 120, 180, 240, 360}
var curveTableHeadings = [...]string{"0,25", "0.5", "0.75", "1", "2", "3", "5", "7", "10", "15", "20", "30"}

type CurvePoint struct {
	TenorMonths int   `json:"tenor_months"`
	YieldBPS    int64 `json:"yield_bps"`
}

type CurveObservation struct {
	SourceURL            string       `json:"source_url"`
	SourceKind           string       `json:"source_kind"`
	EffectiveMarketDate  string       `json:"effective_market_date"`
	RetrievedAt          time.Time    `json:"retrieved_at"`
	PublicationTimeKnown bool         `json:"publication_time_known"`
	SourceExcerptSHA256  string       `json:"source_excerpt_sha256"`
	Points               []CurvePoint `json:"points"`
	raw                  []byte
}

func (o CurveObservation) RawCopy() []byte { return append([]byte(nil), o.raw...) }

type CurveSeries struct {
	SchemaVersion int                `json:"schema_version"`
	Mode          string             `json:"mode"`
	Observations  []CurveObservation `json:"observations"`
	DecisionReady bool               `json:"decision_ready"`
	Gaps          []string           `json:"gaps"`
	seal          string
}

func parsePercentToBPS(s string) (int64, error) {
	if s == "" || strings.TrimSpace(s) != s {
		return 0, ErrUnsafeData
	}
	neg := false
	if strings.HasPrefix(s, "-") {
		neg = true
		s = s[1:]
	}
	parts := strings.Split(s, ".")
	if len(parts) != 2 || len(parts[1]) != 2 || len(parts[0]) == 0 {
		return 0, ErrUnsafeData
	}
	for _, part := range parts {
		for _, c := range part {
			if c < '0' || c > '9' {
				return 0, ErrUnsafeData
			}
		}
	}
	whole, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || whole > 100 {
		return 0, ErrUnsafeData
	}
	fraction, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return 0, ErrUnsafeData
	}
	v := whole*100 + fraction
	if neg {
		v = -v
	}
	return v, nil
}

func parseCBRRow(raw []byte, retrieved, asOf time.Time, maxCurveAgeDays int) (CurveObservation, error) {
	if len(raw) == 0 || len(raw) > 16<<10 || retrieved.IsZero() || asOf.IsZero() || retrieved.After(asOf) || maxCurveAgeDays < 0 {
		return CurveObservation{}, ErrUnsafeData
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) != 2 {
		return CurveObservation{}, ErrUnsafeData
	}
	head := strings.Split(lines[0], "\t")
	values := strings.Split(lines[1], "\t")
	if len(head) != 13 || len(values) != 13 || head[0] != "Date" {
		return CurveObservation{}, ErrUnsafeData
	}
	for i, label := range curveTableHeadings {
		if head[i+1] != label {
			return CurveObservation{}, ErrUnsafeData
		}
	}
	d, err := time.Parse("02.01.2006", values[0])
	if err != nil || d.Format("02.01.2006") != values[0] {
		return CurveObservation{}, ErrUnsafeData
	}
	u := asOf.UTC()
	asOfDate := time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
	if d.After(asOfDate) || int(asOfDate.Sub(d)/(24*time.Hour)) > maxCurveAgeDays {
		return CurveObservation{}, ErrUnsafeData
	}
	points := make([]CurvePoint, 0, 12)
	for i, months := range curveTenorMonths {
		bps, err := parsePercentToBPS(values[i+1])
		if err != nil {
			return CurveObservation{}, err
		}
		points = append(points, CurvePoint{TenorMonths: months, YieldBPS: bps})
	}
	return CurveObservation{SourceURL: cbrCurveURL, SourceKind: "SYNTHETIC_MANUAL_TABLE_TRANSCRIPTION_NOT_CBR_RESPONSE", EffectiveMarketDate: d.Format("2006-01-02"), RetrievedAt: retrieved.UTC(), PublicationTimeKnown: false, SourceExcerptSHA256: hash(raw), Points: points, raw: append([]byte(nil), raw...)}, nil
}

// NormalizeCBRTableFixtures accepts typed table transcriptions, not the CBR SOAP or HTML response.
func NormalizeCBRTableFixtures(rawRows [][]byte, retrievals []time.Time, asOf time.Time, maxCurveAgeDays int) (CurveSeries, error) {
	if len(rawRows) == 0 || len(rawRows) > 8 || len(rawRows) != len(retrievals) {
		return CurveSeries{}, ErrUnsafeData
	}
	s := CurveSeries{SchemaVersion: SchemaVersion, Mode: "OFFLINE_CBR_TABLE_TRANSCRIPTION", DecisionReady: false, Gaps: []string{"NO_VERIFIED_CBR_RESPONSE_SCHEMA_OR_PUBLICATION_TIME", "MANUAL_TRANSCRIPTION_NOT_SOURCE_VALIDATED", "NO_LIVE_USE_OR_OFZ_FIT_QUALITY"}}
	seen := map[string]string{}
	total := 0
	for i, raw := range rawRows {
		total += len(raw)
		if total > 64<<10 {
			return CurveSeries{}, ErrUnsafeData
		}
		observation, err := parseCBRRow(raw, retrievals[i], asOf, maxCurveAgeDays)
		if err != nil {
			return CurveSeries{}, err
		}
		if prev, ok := seen[observation.EffectiveMarketDate]; ok && prev != observation.SourceExcerptSHA256 && !containsGap(s.Gaps, "SAME_DATE_CURVE_REVISION_UNRESOLVED") {
			s.Gaps = append(s.Gaps, "SAME_DATE_CURVE_REVISION_UNRESOLVED")
		}
		seen[observation.EffectiveMarketDate] = observation.SourceExcerptSHA256
		s.Observations = append(s.Observations, observation)
	}
	s.seal = snapshotSeal(s)
	return s, nil
}

func containsGap(gaps []string, needle string) bool {
	for _, g := range gaps {
		if g == needle {
			return true
		}
	}
	return false
}
