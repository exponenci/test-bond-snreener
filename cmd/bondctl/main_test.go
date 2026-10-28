package main

import (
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
