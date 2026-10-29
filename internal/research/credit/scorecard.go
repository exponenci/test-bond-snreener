package credit

import (
	"errors"
	"math/big"
	"sort"
	"time"
)

const EngineVersion = "m4-credit-v1"

type Line string

const (
	Debt               Line = "DEBT"
	EBITDA             Line = "EBITDA"
	InterestExpense    Line = "INTEREST_EXPENSE"
	OperatingCashFlow  Line = "OPERATING_CASH_FLOW"
	Cash               Line = "CASH"
	CurrentAssets      Line = "CURRENT_ASSETS"
	CurrentLiabilities Line = "CURRENT_LIABILITIES"
	DebtDue12M         Line = "DEBT_DUE_12M"
	DebtDue24M         Line = "DEBT_DUE_24M"
)

type Fact struct {
	IssuerRef   string    `json:"issuer_ref"`
	Line        Line      `json:"line"`
	Value       int64     `json:"value_kopecks"`
	Currency    string    `json:"currency"`
	Unit        string    `json:"unit"`
	Standard    string    `json:"accounting_standard"`
	PeriodStart time.Time `json:"period_start"`
	PeriodEnd   time.Time `json:"period_end"`
	PublishedAt time.Time `json:"published_at"`
	EffectiveAt time.Time `json:"effective_at"`
	RetrievedAt time.Time `json:"retrieved_at"`
	ClaimRef    string    `json:"claim_ref"`
	Verified    bool      `json:"verified"`
}

type Feature struct {
	Code        string    `json:"code"`
	State       string    `json:"state"`
	ValueBPS    *int64    `json:"value_bps,omitempty"`
	PeriodStart time.Time `json:"period_start,omitempty"`
	PeriodEnd   time.Time `json:"period_end"`
	Standard    string    `json:"accounting_standard,omitempty"`
	Currency    string    `json:"currency,omitempty"`
	ClaimRefs   []string  `json:"claim_refs,omitempty"`
	Definition  string    `json:"definition,omitempty"`
	Reason      string    `json:"reason,omitempty"`
}

type Scorecard struct {
	EngineVersion string      `json:"engine_version"`
	IssuerRef     string      `json:"issuer_ref"`
	AsOf          time.Time   `json:"as_of"`
	Periods       []time.Time `json:"periods"`
	Features      []Feature   `json:"features"`
	Gaps          []string    `json:"gaps"`
	Conflicts     []string    `json:"conflicts"`
	DecisionReady bool        `json:"decision_ready"`
}

type key struct {
	period             time.Time
	standard, currency string
	line               Line
}

// Build keeps missing and contradictory inputs visible; neither becomes zero.
func Build(issuerRef string, asOf time.Time, maxStatementAge time.Duration, facts []Fact) (Scorecard, error) {
	if issuerRef == "" || asOf.IsZero() || maxStatementAge <= 0 {
		return Scorecard{}, errors.New("invalid scorecard inputs")
	}
	card := Scorecard{EngineVersion: EngineVersion, IssuerRef: issuerRef, AsOf: asOf.UTC(), Periods: []time.Time{}, Features: []Feature{}, Gaps: []string{}, Conflicts: []string{}}
	byKey := map[key][]Fact{}
	periods := map[time.Time]bool{}
	verifiedPeriods := map[time.Time]bool{}
	for _, f := range facts {
		if f.IssuerRef != issuerRef || f.PublishedAt.After(asOf) || f.RetrievedAt.After(asOf) || f.EffectiveAt.After(asOf) {
			continue
		}
		if f.ClaimRef == "" || f.Currency == "" || f.Unit != "KOPECKS" || f.Standard == "" || f.PeriodStart.IsZero() || f.PeriodEnd.Before(f.PeriodStart) || f.PeriodEnd.After(asOf) || f.PublishedAt.IsZero() || f.RetrievedAt.IsZero() || f.EffectiveAt.IsZero() {
			card.Gaps = append(card.Gaps, "INVALID_FINANCIAL_LINE")
			continue
		}
		k := key{f.PeriodEnd, f.Standard, f.Currency, f.Line}
		byKey[k] = append(byKey[k], f)
		periods[f.PeriodEnd] = true
		if f.Verified {
			verifiedPeriods[f.PeriodEnd] = true
		}
	}
	for p := range periods {
		card.Periods = append(card.Periods, p)
	}
	sort.Slice(card.Periods, func(i, j int) bool { return card.Periods[i].After(card.Periods[j]) })
	if len(card.Periods) == 0 {
		card.Gaps = append(card.Gaps, "NO_VERIFIED_FINANCIAL_PERIOD")
		return card, nil
	}
	var latestVerified time.Time
	if len(verifiedPeriods) == 0 {
		card.Gaps = append(card.Gaps, "NO_VERIFIED_FINANCIAL_PERIOD")
	} else {
		for _, period := range card.Periods {
			if verifiedPeriods[period] {
				latestVerified = period
				break
			}
		}
	}
	for _, period := range card.Periods {
		if !latestVerified.IsZero() && period.Equal(latestVerified) && asOf.Sub(period) > maxStatementAge {
			card.Gaps = append(card.Gaps, "STALE_FINANCIAL_PERIOD")
		}
		for _, spec := range ratios {
			card.Features = append(card.Features, buildFeature(spec, period, byKey, &card))
		}
	}
	sort.Strings(card.Gaps)
	sort.Strings(card.Conflicts)
	return card, nil // M4 evidence never authorizes a trade by itself.
}

type ratioSpec struct {
	code                   string
	numerator, denominator Line
	positiveDenominator    bool
}

var ratios = []ratioSpec{
	{"DEBT_TO_EBITDA", Debt, EBITDA, true},
	{"INTEREST_COVERAGE", EBITDA, InterestExpense, true},
	{"OPERATING_CASH_FLOW_TO_DEBT", OperatingCashFlow, Debt, true},
	{"CASH_TO_CURRENT_LIABILITIES", Cash, CurrentLiabilities, true},
	{"CURRENT_RATIO", CurrentAssets, CurrentLiabilities, true},
	{"DEBT_DUE_12M_TO_DEBT", DebtDue12M, Debt, true},
	{"DEBT_DUE_24M_TO_DEBT", DebtDue24M, Debt, true},
}

func buildFeature(spec ratioSpec, period time.Time, data map[key][]Fact, card *Scorecard) Feature {
	feature := Feature{Code: spec.code, State: "MISSING", PeriodEnd: period}
	// Never mix accounting standards or currencies merely to complete a ratio.
	standards := map[string]bool{}
	for k := range data {
		if k.period.Equal(period) {
			standards[k.standard+"\x00"+k.currency] = true
		}
	}
	keys := make([]string, 0, len(standards))
	for k := range standards {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var matches []Feature
	for _, pair := range keys {
		sep := -1
		for i := range pair {
			if pair[i] == 0 {
				sep = i
				break
			}
		}
		if sep < 0 {
			continue
		}
		standard, currency := pair[:sep], pair[sep+1:]
		num, numState := selectFact(data[key{period, standard, currency, spec.numerator}])
		den, denState := selectFact(data[key{period, standard, currency, spec.denominator}])
		if numState == "MISSING" || denState == "MISSING" {
			continue
		}
		candidate := Feature{Code: spec.code, State: "OK", PeriodEnd: period, Standard: standard, Currency: currency, ClaimRefs: []string{num.ClaimRef, den.ClaimRef}}
		bucketConflict := false
		if spec.numerator == DebtDue12M || spec.numerator == DebtDue24M {
			due12, state12 := selectFact(data[key{period, standard, currency, DebtDue12M}])
			due24, state24 := selectFact(data[key{period, standard, currency, DebtDue24M}])
			bucketConflict = state12 == "OK" && state24 == "OK" && due24.Value < due12.Value
		}
		if spec.numerator == DebtDue12M {
			candidate.Definition = "cumulative contractual debt due in 0-12 months from period end"
		}
		if spec.numerator == DebtDue24M {
			candidate.Definition = "cumulative contractual debt due in 0-24 months from period end; includes 0-12 months"
		}
		if numState != "OK" || denState != "OK" {
			candidate.State = "CONFLICT_OR_UNVERIFIED"
		} else if incompatiblePeriods(spec, num, den) {
			candidate.State = "INCOMPARABLE_PERIOD"
		} else if bucketConflict || (spec.numerator == DebtDue12M || spec.numerator == DebtDue24M) && num.Value > den.Value {
			candidate.State = "CONFLICT_OR_UNVERIFIED"
		} else if (spec.positiveDenominator && den.Value <= 0) || (spec.numerator != OperatingCashFlow && num.Value < 0) {
			candidate.State = "NOT_MEANINGFUL"
		} else {
			value, ok := basisPoints(num.Value, den.Value)
			if !ok {
				candidate.State = "OVERFLOW"
			} else {
				candidate.ValueBPS = &value
			}
		}
		if flowLine(spec.numerator) {
			candidate.PeriodStart = num.PeriodStart
		}
		if flowLine(spec.denominator) {
			candidate.PeriodStart = den.PeriodStart
		}
		matches = append(matches, candidate)
	}
	if len(matches) == 0 {
		card.Gaps = append(card.Gaps, spec.code+"_MISSING")
		return feature
	}
	if len(matches) > 1 {
		card.Conflicts = append(card.Conflicts, spec.code+"_MULTIPLE_STANDARDS_OR_CURRENCIES")
		feature.State = "CONFLICT"
		return feature
	}
	feature = matches[0]
	if feature.State == "CONFLICT_OR_UNVERIFIED" {
		card.Conflicts = append(card.Conflicts, spec.code+"_CONFLICT_OR_UNVERIFIED")
	}
	if feature.State == "NOT_MEANINGFUL" {
		card.Gaps = append(card.Gaps, spec.code+"_NOT_MEANINGFUL")
	}
	if feature.State == "INCOMPARABLE_PERIOD" {
		card.Gaps = append(card.Gaps, spec.code+"_INCOMPARABLE_PERIOD")
	}
	return feature
}

func flowLine(line Line) bool {
	return line == EBITDA || line == InterestExpense || line == OperatingCashFlow
}

func incompatiblePeriods(spec ratioSpec, numerator, denominator Fact) bool {
	numFlow, denFlow := flowLine(spec.numerator), flowLine(spec.denominator)
	if numFlow && denFlow {
		return !numerator.PeriodStart.Equal(denominator.PeriodStart)
	}
	if numFlow || denFlow {
		flow := numerator
		if denFlow {
			flow = denominator
		}
		days := int(flow.PeriodEnd.Sub(flow.PeriodStart).Hours()/24) + 1
		return days < 350 || days > 380 // Stock/flow ratios require a full annual flow, not implicit annualization.
	}
	return false
}

func selectFact(facts []Fact) (Fact, string) {
	if len(facts) == 0 {
		return Fact{}, "MISSING"
	}
	first := facts[0]
	if !first.Verified {
		return first, "UNVERIFIED"
	}
	for _, f := range facts[1:] {
		if !f.Verified || f.Value != first.Value || !f.PeriodStart.Equal(first.PeriodStart) {
			return first, "CONFLICT"
		}
	}
	return first, "OK"
}

func basisPoints(numerator, denominator int64) (int64, bool) {
	if denominator == 0 {
		return 0, false
	}
	n := new(big.Int).Mul(big.NewInt(numerator), big.NewInt(10000))
	d := big.NewInt(denominator)
	q, r := new(big.Int).QuoRem(n, d, new(big.Int))
	if new(big.Int).Mul(new(big.Int).Abs(r), big.NewInt(2)).Cmp(new(big.Int).Abs(d)) >= 0 {
		if n.Sign()*d.Sign() >= 0 {
			q.Add(q, big.NewInt(1))
		} else {
			q.Sub(q, big.NewInt(1))
		}
	}
	return q.Int64(), q.IsInt64()
}
