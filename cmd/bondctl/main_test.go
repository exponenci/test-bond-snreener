package main

import (
	"github.com/sigaziev/bond-screener/internal/analytics/bond"
	"testing"
	"time"
)

func TestNextDaily(t *testing.T) {
	zone, err := time.LoadLocation("Europe/Moscow")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 28, 7, 0, 0, 0, zone)
	next := nextDaily(now, "07:00", zone)
	if got := next.Format(time.RFC3339); got != "2026-10-29T07:00:00+03:00" {
		t.Fatalf("next run = %s", got)
	}
}

func TestUndefinedMetricNeverPrintsZero(t *testing.T) {
	if got := formatMetric(bond.Metric{State: "UNDEFINED"}); got != "UNDEFINED" {
		t.Fatalf("undefined printed %q", got)
	}
	if got := formatMetric(bond.Metric{State: "OK", Value: .125}); got != "0.12500000" {
		t.Fatalf("value printed %q", got)
	}
}
