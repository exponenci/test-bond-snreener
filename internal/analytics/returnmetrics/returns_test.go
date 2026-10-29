package returnmetrics

import (
	"math"
	"testing"
	"time"
)

func date(s string) time.Time {
	d, e := time.Parse("2006-01-02", s)
	if e != nil {
		panic(e)
	}
	return d
}

func TestXIRRMultipleIndependentRoots(t *testing.T) {
	r := XIRR([]DatedCashFlow{{date("2025-01-01"), -10000}, {date("2026-01-01"), 23000}, {date("2027-01-01"), -13200}})
	if r.State != "AMBIGUOUS" || len(r.Roots) != 2 {
		t.Fatalf("expected two roots: %+v", r)
	}
	if math.Abs(r.Roots[0]-.1) > 1e-8 || math.Abs(r.Roots[1]-.2) > 1e-8 {
		t.Fatalf("roots %+v", r.Roots)
	}
}

func TestXIRRConventionalAndUndefined(t *testing.T) {
	r := XIRR([]DatedCashFlow{{date("2025-01-01"), -10000}, {date("2026-01-01"), 11000}})
	if r.State != "OK" || math.Abs(r.Value-.1) > 1e-8 {
		t.Fatalf("XIRR: %+v", r)
	}
	if XIRR([]DatedCashFlow{{date("2025-01-01"), 10000}, {date("2026-01-01"), 11000}}).State != "UNDEFINED" {
		t.Fatal("same-sign flows")
	}
}

func TestTWRExternalFlowAtPeriodEnd(t *testing.T) {
	r := TWR([]Valuation{{Date: date("2025-01-01"), NAVKopecks: 100000, Known: true}, {Date: date("2025-07-01"), NAVKopecks: 160000, ExternalFlowKopecks: 50000, Known: true}, {Date: date("2026-01-01"), NAVKopecks: 176000, Known: true}})
	// 10% growth before the deposit and 10% after it: 1.1*1.1-1=21%.
	if r.State != "OK" || math.Abs(r.Value-.21) > 1e-12 {
		t.Fatalf("TWR: %+v", r)
	}
	if TWR([]Valuation{{Date: date("2025-01-01"), NAVKopecks: 100000, Known: true}, {Date: date("2026-01-01"), NAVKopecks: 110000}}).State != "UNDEFINED" {
		t.Fatal("missing valuation")
	}
}

func TestTotalPLKeepsActualCostsSeparate(t *testing.T) {
	r := TotalPL(PLInputs{PurchaseCostKopecks: 100000, SaleProceedsKopecks: 110000, ActualFeesKopecks: 40, ActualTaxesKopecks: 1500, Complete: true})
	if r.State != "OK" || r.AmountKopecks != 8460 {
		t.Fatalf("P&L: %+v", r)
	}
	if TotalPL(PLInputs{PurchaseCostKopecks: 100000}).State != "UNDEFINED" {
		t.Fatal("missing history")
	}
}
