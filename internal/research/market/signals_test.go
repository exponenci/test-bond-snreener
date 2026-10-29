package market

import (
	"testing"
	"time"
)

func TestObservationsReviewOnlyAndTemporal(t *testing.T) {
	at := time.Date(2026, 10, 29, 0, 0, 0, 0, time.UTC)
	makePoint := func(issue, source string, day int, gap, price, volume int64) Point {
		when := at.AddDate(0, 0, day)
		return Point{IssuerRef: "synthetic-issuer", InstrumentRef: issue, ObservedAt: when, PublishedAt: when, YieldGapBPS: gap, CleanKopecks: price, VolumeLots: volume, SourceRef: source}
	}
	points := []Point{
		makePoint("one", "one-old", -10, 200, 100000, 10), makePoint("one", "one-new", -1, 450, 90000, 40),
		makePoint("two", "two-old", -10, 250, 100000, 20), makePoint("two", "two-new", -1, 500, 88000, 80),
		makePoint("three", "future", 1, 900, 1000, 500),
	}
	r, err := Evaluate("synthetic-issuer", at, DefaultConfig(), points)
	if err != nil {
		t.Fatal(err)
	}
	if r.State != "COVERED" || len(r.Observations) != 5 {
		t.Fatalf("%+v", r)
	}
	for _, o := range r.Observations {
		if o.PolicyEffect != "REVIEW_ONLY" {
			t.Fatal("observation became trade command")
		}
		for _, source := range o.Evidence {
			if source == "future" {
				t.Fatal("future data leaked")
			}
		}
	}
}

func TestSparseAndMalformedMarketData(t *testing.T) {
	at := time.Date(2026, 10, 29, 0, 0, 0, 0, time.UTC)
	r, err := Evaluate("synthetic-issuer", at, DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.State != "INSUFFICIENT_HISTORY" || len(r.Observations) != 0 {
		t.Fatalf("%+v", r)
	}
	if _, err := Evaluate("", at, DefaultConfig(), nil); err == nil {
		t.Fatal("missing issuer accepted")
	}
	if !ratioAtLeast(1<<62, 1<<62, 10000) || ratioAtLeast(1, 1, 10001) {
		t.Fatal("overflow-safe threshold failed")
	}
	bad := Point{IssuerRef: "synthetic-issuer", InstrumentRef: "one", ObservedAt: at, PublishedAt: at, YieldGapBPS: 1 << 62, CleanKopecks: 100000, VolumeLots: 10, SourceRef: "bad"}
	r, err = Evaluate("synthetic-issuer", at, DefaultConfig(), []Point{bad})
	if err != nil || len(r.Observations) != 0 || len(r.Gaps) == 0 {
		t.Fatal("malformed gap became alert")
	}
}
