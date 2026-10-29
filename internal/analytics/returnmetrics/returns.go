// Package returnmetrics calculates historical investor and strategy returns.
package returnmetrics

import (
	"math"
	"sort"
	"time"
)

type Metric struct {
	State  string    `json:"state"` // OK, UNDEFINED, AMBIGUOUS
	Value  float64   `json:"value,omitempty"`
	Roots  []float64 `json:"roots,omitempty"`
	Reason string    `json:"reason,omitempty"`
}

type DatedCashFlow struct {
	Date time.Time
	// Investor view: contributions are negative, distributions are positive.
	AmountKopecks int64
}

type Valuation struct {
	Date                time.Time
	NAVKopecks          int64
	ExternalFlowKopecks int64 // Positive for a deposit during the period.
	Known               bool
}

type PLInputs struct {
	OpeningCostKopecks       int64
	PurchaseCostKopecks      int64
	SaleProceedsKopecks      int64
	CouponsKopecks           int64
	PrincipalReceivedKopecks int64
	LiquidationValueKopecks  int64
	ActualFeesKopecks        int64
	ActualTaxesKopecks       int64
	Complete                 bool
}

type PLResult struct {
	State         string `json:"state"`
	AmountKopecks int64  `json:"amount_kopecks,omitempty"`
	Reason        string `json:"reason,omitempty"`
}

func XIRR(flows []DatedCashFlow) Metric {
	if len(flows) < 2 {
		return Metric{State: "UNDEFINED", Reason: "at least two dated flows required"}
	}
	items := append([]DatedCashFlow(nil), flows...)
	sort.Slice(items, func(i, j int) bool { return items[i].Date.Before(items[j].Date) })
	for _, f := range items {
		if f.Date.IsZero() {
			return Metric{State: "UNDEFINED", Reason: "flow date unavailable"}
		}
	}
	var grouped []DatedCashFlow
	for _, f := range items {
		if len(grouped) > 0 && grouped[len(grouped)-1].Date.Equal(f.Date) {
			old := grouped[len(grouped)-1].AmountKopecks
			if f.AmountKopecks > 0 && old > math.MaxInt64-f.AmountKopecks || f.AmountKopecks < 0 && old < math.MinInt64-f.AmountKopecks {
				return Metric{State: "UNDEFINED", Reason: "same-day money overflow"}
			}
			grouped[len(grouped)-1].AmountKopecks += f.AmountKopecks
		} else {
			grouped = append(grouped, f)
		}
	}
	if len(grouped) < 2 || !grouped[len(grouped)-1].Date.After(grouped[0].Date) {
		return Metric{State: "UNDEFINED", Reason: "flows must span time"}
	}
	var signs []int
	for _, f := range grouped {
		sign := 0
		if f.AmountKopecks > 0 {
			sign = 1
		} else if f.AmountKopecks < 0 {
			sign = -1
		}
		if sign != 0 {
			signs = append(signs, sign)
		}
	}
	if len(signs) < 2 {
		return Metric{State: "UNDEFINED", Reason: "both contributions and distributions required"}
	}
	changes := 0
	for i := 1; i < len(signs); i++ {
		if signs[i] != signs[i-1] {
			changes++
		}
	}
	if changes == 0 {
		return Metric{State: "UNDEFINED", Reason: "no sign change"}
	}
	times := make([]float64, len(grouped))
	amounts := make([]float64, len(grouped))
	for i, f := range grouped {
		times[i] = f.Date.Sub(grouped[0].Date).Hours() / 24 / 365
		amounts[i] = float64(f.AmountKopecks)
	}
	npv := func(logRate float64) float64 {
		var sum float64
		for i, a := range amounts {
			sum += a * math.Exp(-logRate*times[i])
		}
		return sum
	}
	// Scan log(1+r), then bisect every sign-changing interval. A non-conventional
	// cash-flow sequence remains ambiguous even when the scan finds one root.
	lo, hi := math.Log(0.000001), math.Log(101)
	const steps = 8192
	prevX, prevY := lo, npv(lo)
	var roots []float64
	for i := 1; i <= steps; i++ {
		x := lo + (hi-lo)*float64(i)/steps
		y := npv(x)
		if (prevY < 0 && y > 0) || (prevY > 0 && y < 0) || y == 0 {
			a, b := prevX, x
			fa := prevY
			for j := 0; j < 100; j++ {
				m := (a + b) / 2
				fm := npv(m)
				if (fa < 0 && fm <= 0) || (fa > 0 && fm >= 0) {
					a, fa = m, fm
				} else {
					b = m
				}
			}
			r := math.Expm1((a + b) / 2)
			if len(roots) == 0 || math.Abs(r-roots[len(roots)-1]) > 1e-8 {
				roots = append(roots, r)
			}
		}
		prevX, prevY = x, y
	}
	if len(roots) == 0 {
		return Metric{State: "UNDEFINED", Reason: "no yield root in (-100%, 10000%)"}
	}
	if changes > 1 || len(roots) > 1 {
		return Metric{State: "AMBIGUOUS", Roots: roots, Reason: "non-conventional cash flows can have multiple XIRR roots"}
	}
	return Metric{State: "OK", Value: roots[0], Roots: roots}
}

func TWR(points []Valuation) Metric {
	if len(points) < 2 {
		return Metric{State: "UNDEFINED", Reason: "two valuations required"}
	}
	values := append([]Valuation(nil), points...)
	sort.Slice(values, func(i, j int) bool { return values[i].Date.Before(values[j].Date) })
	product := 1.0
	for i, p := range values {
		if !p.Known || p.Date.IsZero() || p.NAVKopecks < 0 {
			return Metric{State: "UNDEFINED", Reason: "valuation unavailable or negative"}
		}
		if i == 0 {
			continue
		}
		prev := values[i-1]
		if !p.Date.After(prev.Date) || prev.NAVKopecks <= 0 {
			return Metric{State: "UNDEFINED", Reason: "non-positive opening NAV or duplicate time"}
		}
		beforeFlow := p.NAVKopecks - p.ExternalFlowKopecks
		if beforeFlow < 0 {
			return Metric{State: "UNDEFINED", Reason: "external flow exceeds end valuation"}
		}
		product *= float64(beforeFlow) / float64(prev.NAVKopecks)
	}
	return Metric{State: "OK", Value: product - 1}
}

func TotalPL(in PLInputs) PLResult {
	if !in.Complete {
		return PLResult{State: "UNDEFINED", Reason: "opening cost or realized flows incomplete"}
	}
	values := []int64{in.OpeningCostKopecks, in.PurchaseCostKopecks, in.SaleProceedsKopecks, in.CouponsKopecks, in.PrincipalReceivedKopecks, in.LiquidationValueKopecks, in.ActualFeesKopecks, in.ActualTaxesKopecks}
	for _, v := range values {
		if v < 0 {
			return PLResult{State: "UNDEFINED", Reason: "negative input magnitude"}
		}
	}
	// Check each integer addition so a large portfolio cannot silently wrap.
	var total int64
	add := func(v int64) bool {
		if v > 0 && total > math.MaxInt64-v || v < 0 && total < math.MinInt64-v {
			return false
		}
		total += v
		return true
	}
	for _, v := range []int64{in.SaleProceedsKopecks, in.CouponsKopecks, in.PrincipalReceivedKopecks, in.LiquidationValueKopecks} {
		if !add(v) {
			return PLResult{State: "UNDEFINED", Reason: "money overflow"}
		}
	}
	for _, v := range []int64{in.OpeningCostKopecks, in.PurchaseCostKopecks, in.ActualFeesKopecks, in.ActualTaxesKopecks} {
		if !add(-v) {
			return PLResult{State: "UNDEFINED", Reason: "money overflow"}
		}
	}
	return PLResult{State: "OK", AmountKopecks: total}
}
