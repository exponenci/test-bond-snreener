package credit

import (
	"slices"
	"testing"
	"time"
)

func baseFacts() (time.Time, []Fact) {
	asOf := time.Date(2026, 10, 29, 0, 0, 0, 0, time.UTC)
	period := time.Date(2026, 6, 30, 0, 0, 0, 0, time.UTC)
	start := time.Date(2025, 7, 1, 0, 0, 0, 0, time.UTC)
	pub := time.Date(2026, 8, 15, 0, 0, 0, 0, time.UTC)
	values := map[Line]int64{Debt: 1000000, EBITDA: 250000, InterestExpense: 50000, OperatingCashFlow: -100000, Cash: 150000, CurrentAssets: 350000, CurrentLiabilities: 200000, DebtDue12M: 300000, DebtDue24M: 500000}
	facts := []Fact{}
	for line, value := range values {
		facts = append(facts, Fact{IssuerRef: "synthetic-issuer", Line: line, Value: value, Currency: "RUB", Unit: "KOPECKS", Standard: "IFRS", PeriodStart: start, PeriodEnd: period, PublishedAt: pub, EffectiveAt: pub, RetrievedAt: pub.Add(time.Hour), ClaimRef: "claim-" + string(line), Verified: true})
	}
	return asOf, facts
}

func feature(card Scorecard, code string) Feature {
	for _, f := range card.Features {
		if f.Code == code {
			return f
		}
	}
	return Feature{}
}

func TestScorecardRatiosAndMissingness(t *testing.T) {
	asOf, facts := baseFacts()
	card, err := Build("synthetic-issuer", asOf, 18*30*24*time.Hour, facts)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		code string
		bps  int64
	}{{"DEBT_TO_EBITDA", 40000}, {"INTEREST_COVERAGE", 50000}, {"OPERATING_CASH_FLOW_TO_DEBT", -1000}, {"CASH_TO_CURRENT_LIABILITIES", 7500}, {"CURRENT_RATIO", 17500}, {"DEBT_DUE_12M_TO_DEBT", 3000}, {"DEBT_DUE_24M_TO_DEBT", 5000}} {
		f := feature(card, tc.code)
		if f.State != "OK" || f.ValueBPS == nil || *f.ValueBPS != tc.bps || len(f.ClaimRefs) != 2 {
			t.Fatalf("%s: %+v", tc.code, f)
		}
	}
	if card.DecisionReady {
		t.Fatal("credit scorecard cannot authorize recommendation")
	}
	var missing []Fact
	for _, f := range facts {
		if f.Line != EBITDA {
			missing = append(missing, f)
		}
	}
	card, err = Build("synthetic-issuer", asOf, 18*30*24*time.Hour, missing)
	if err != nil {
		t.Fatal(err)
	}
	if feature(card, "DEBT_TO_EBITDA").State != "MISSING" || feature(card, "INTEREST_COVERAGE").State != "MISSING" {
		t.Fatal("missing EBITDA became zero")
	}
}

func TestTemporalAndConflictGates(t *testing.T) {
	asOf, facts := baseFacts()
	for i := range facts {
		if facts[i].Line == Debt {
			facts[i].Value = 2000000
			facts[i].PublishedAt = asOf.Add(time.Hour)
			facts[i].RetrievedAt = asOf.Add(2 * time.Hour)
		}
	}
	card, err := Build("synthetic-issuer", asOf, 18*30*24*time.Hour, facts)
	if err != nil {
		t.Fatal(err)
	}
	if feature(card, "DEBT_TO_EBITDA").State != "MISSING" {
		t.Fatal("future publication leaked")
	}
	_, original := baseFacts()
	var first Fact
	for _, f := range original {
		if f.Line == Debt {
			first = f
			break
		}
	}
	first.Value = 999999
	facts = append(facts, first)
	card, err = Build("synthetic-issuer", asOf, 18*30*24*time.Hour, facts)
	if err != nil {
		t.Fatal(err)
	}
	if feature(card, "DEBT_TO_EBITDA").State != "OK" {
		t.Fatal("only one temporally visible value should remain")
	}
	second := first
	second.Value = 900000
	second.ClaimRef = "contradicting-claim"
	facts = append(facts, second)
	card, err = Build("synthetic-issuer", asOf, 18*30*24*time.Hour, facts)
	if err != nil {
		t.Fatal(err)
	}
	if feature(card, "DEBT_TO_EBITDA").State != "CONFLICT_OR_UNVERIFIED" || !slices.Contains(card.Conflicts, "DEBT_TO_EBITDA_CONFLICT_OR_UNVERIFIED") {
		t.Fatal("contradiction hidden")
	}
}

func TestInvalidAndStale(t *testing.T) {
	asOf, facts := baseFacts()
	for i := range facts {
		if facts[i].Line == InterestExpense {
			facts[i].Value = 0
		}
	}
	card, err := Build("synthetic-issuer", asOf, 30*24*time.Hour, facts)
	if err != nil {
		t.Fatal(err)
	}
	if feature(card, "INTEREST_COVERAGE").State != "NOT_MEANINGFUL" || !slices.Contains(card.Gaps, "STALE_FINANCIAL_PERIOD") {
		t.Fatal("invalid denominator or staleness missed")
	}
	for i := range facts {
		if facts[i].Line == Cash {
			facts[i].Unit = "RUB"
		}
	}
	card, err = Build("synthetic-issuer", asOf, 30*24*time.Hour, facts)
	if err != nil {
		t.Fatal(err)
	}
	if feature(card, "CASH_TO_CURRENT_LIABILITIES").State != "MISSING" {
		t.Fatal("unit mismatch accepted")
	}
}

func TestPeriodCompatibility(t *testing.T) {
	asOf, facts := baseFacts()
	for i := range facts {
		if facts[i].Line == EBITDA {
			facts[i].PeriodStart = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		}
	}
	card, err := Build("synthetic-issuer", asOf, 18*30*24*time.Hour, facts)
	if err != nil {
		t.Fatal(err)
	}
	if feature(card, "DEBT_TO_EBITDA").State != "INCOMPARABLE_PERIOD" || feature(card, "INTEREST_COVERAGE").State != "INCOMPARABLE_PERIOD" {
		t.Fatal("half-year flow misused for annual or mismatched ratio")
	}
}

func TestMaturityBucketsCumulativeInvariantAndOldComparisonFreshness(t *testing.T) {
	asOf, facts := baseFacts()
	for i := range facts {
		if facts[i].Line == DebtDue12M {
			facts[i].Value = 800000
		}
	}
	card, err := Build("synthetic-issuer", asOf, 18*30*24*time.Hour, facts)
	if err != nil {
		t.Fatal(err)
	}
	if feature(card, "DEBT_DUE_12M_TO_DEBT").State != "CONFLICT_OR_UNVERIFIED" || feature(card, "DEBT_DUE_24M_TO_DEBT").State != "CONFLICT_OR_UNVERIFIED" {
		t.Fatal("impossible cumulative debt buckets accepted")
	}
	if feature(card, "DEBT_DUE_24M_TO_DEBT").Definition == "" {
		t.Fatal("maturity convention missing")
	}
	_, fresh := baseFacts()
	for i := range facts {
		facts[i].PeriodStart = time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)
		facts[i].PeriodEnd = time.Date(2023, 12, 31, 0, 0, 0, 0, time.UTC)
		facts[i].PublishedAt = time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC)
		facts[i].RetrievedAt = facts[i].PublishedAt
		facts[i].EffectiveAt = facts[i].PublishedAt
	}
	facts = append(facts, fresh...)
	card, err = Build("synthetic-issuer", asOf, 18*30*24*time.Hour, facts)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(card.Gaps, "STALE_FINANCIAL_PERIOD") {
		t.Fatal("old comparison period made fresh latest period stale")
	}
}

func TestEntirelyUnverifiedPeriodIsGap(t *testing.T) {
	asOf, facts := baseFacts()
	for i := range facts {
		facts[i].Verified = false
	}
	card, err := Build("synthetic-issuer", asOf, 18*30*24*time.Hour, facts)
	if err != nil || !slices.Contains(card.Gaps, "NO_VERIFIED_FINANCIAL_PERIOD") {
		t.Fatalf("%+v %v", card, err)
	}
}

func TestBasisPointRoundingAndOverflow(t *testing.T) {
	for _, tc := range []struct{ n, d, want int64 }{{1, 6, 1667}, {-1, 6, -1667}, {1, 16, 625}, {0, 1, 0}} {
		got, ok := basisPoints(tc.n, tc.d)
		if !ok || got != tc.want {
			t.Fatalf("%+v -> %d %t", tc, got, ok)
		}
	}
	if _, ok := basisPoints(1, 0); ok {
		t.Fatal("zero denominator")
	}
	if _, ok := basisPoints(1<<62, 1); ok {
		t.Fatal("overflow")
	}
}
