package observed

import (
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/ledger"
)

func fixture() Input {
	t0 := time.Date(2026, 10, 29, 0, 0, 0, 0, time.UTC)
	event := t0.Add(time.Hour)
	pub := t0.Add(2 * time.Hour)
	retrieved := t0.Add(3 * time.Hour)
	reviewed := t0.Add(4 * time.Hour)
	asOf := t0.Add(5 * time.Hour)
	rows := []Row{
		{AccountRef: "a", ProviderID: "coupon-id", Kind: string(ledger.Coupon), InstrumentRef: "bond", CashKopecks: 100, EffectiveAt: event},
		{AccountRef: "a", ProviderID: "amort-id", Kind: string(ledger.Amortize), InstrumentRef: "bond", CashKopecks: 1000, PrincipalPerUnitKopecks: 100, EffectiveAt: event.Add(time.Minute)},
		{AccountRef: "a", ProviderID: "reused-id", Kind: string(ledger.Fee), CashKopecks: -4, EffectiveAt: event.Add(2 * time.Minute)},
		{AccountRef: "a", ProviderID: "reused-id", Kind: string(ledger.Tax), CashKopecks: -15, EffectiveAt: event.Add(3 * time.Minute)},
		{AccountRef: "a", ProviderID: "cash-out", Kind: string(ledger.TransferOut), TransferRef: "cash-pair", CashKopecks: -5000, EffectiveAt: event.Add(4 * time.Minute)},
		{AccountRef: "b", ProviderID: "cash-in", Kind: string(ledger.TransferIn), TransferRef: "cash-pair", CashKopecks: 5000, EffectiveAt: event.Add(4 * time.Minute)},
		{AccountRef: "a", ProviderID: "security-out", Kind: string(SecurityOut), InstrumentRef: "bond", TransferRef: "security-pair", Units: 4, PrincipalPerUnitKopecks: 900, EffectiveAt: event.Add(5 * time.Minute)},
		{AccountRef: "b", ProviderID: "security-in", Kind: string(SecurityIn), InstrumentRef: "bond", TransferRef: "security-pair", Units: 4, PrincipalPerUnitKopecks: 900, EffectiveAt: event.Add(5 * time.Minute)},
		{AccountRef: "a", ProviderID: "sell-id", Kind: string(ledger.Sell), InstrumentRef: "bond", Units: 3, CashKopecks: 4500, EffectiveAt: event.Add(6 * time.Minute)},
	}
	broker := Source{Kind: Broker, PublishedAt: pub, RetrievedAt: retrieved, Rows: rows, Synthetic: true}
	report := Source{Kind: Report, PublishedAt: pub, RetrievedAt: retrieved, Rows: []Row{rows[0]}, Synthetic: true}
	report.Rows[0].ProviderID = "changed-coupon-id"
	brokerHash, reportHash := hash(broker), hash(report)
	decisions := make([]Decision, 0, len(rows))
	ids := []string{"coupon", "amort", "fee", "tax", "cash-out", "cash-in", "security-out", "security-in", "sell"}
	for i, id := range ids {
		d := Decision{EventRef: id, Primary: RowRef{brokerHash, i}, ReviewedAt: reviewed}
		if i == 0 {
			d.Equivalent = []RowRef{{reportHash, 0}}
		}
		if i == 2 {
			d.DistinctFrom = []string{"tax"}
		}
		if i == 3 {
			d.DistinctFrom = []string{"fee"}
		}
		decisions = append(decisions, d)
	}
	return Input{Version: Version, Synthetic: true, AsOf: asOf, RosterComplete: true, RosterSourceRef: "synthetic-roster", RosterPublishedAt: t0, RosterRetrievedAt: t0, ExpectedAccounts: []string{"a", "b"}, Accounts: []Account{
		{Ref: "a", Opening: &Opening{At: t0, PublishedAt: t0, RetrievedAt: t0, SourceRef: "synthetic-opening-a", Complete: true, CashKopecks: 100000, Lots: []Lot{{EventRef: "opening-lot", InstrumentRef: "bond", AcquiredAt: t0, Units: 10, BasisKopecks: 10000, BasisKnown: true, PrincipalPerUnitKopecks: 1000}}}, Snapshot: &Snapshot{At: reviewed, PublishedAt: reviewed, RetrievedAt: reviewed, CashKopecks: 100581, Positions: []Position{{InstrumentRef: "bond", Units: 3}}, PendingKnown: true, SourceRef: "synthetic-snapshot-a"}},
		{Ref: "b", Opening: &Opening{At: t0, PublishedAt: t0, RetrievedAt: t0, SourceRef: "synthetic-opening-b", Complete: true, CashKopecks: 20000, Lots: []Lot{}}, Snapshot: &Snapshot{At: reviewed, PublishedAt: reviewed, RetrievedAt: reviewed, CashKopecks: 25000, Positions: []Position{{InstrumentRef: "bond", Units: 4}}, PendingKnown: true, SourceRef: "synthetic-snapshot-b"}},
	}, Sources: []Source{broker, report}, Decisions: decisions}
}

func requireState(t *testing.T, in Input, want string) Result {
	t.Helper()
	r, err := Evaluate(in)
	if err != nil || r.State != want || r.DecisionReady {
		t.Fatalf("state=%s gaps=%v err=%v", r.State, r.Gaps, err)
	}
	return r
}

func rehashSource(in *Input, sourceIndex int) {
	old := in.Decisions[0].Primary.SourceSHA256
	if sourceIndex != 0 {
		old = in.Decisions[0].Equivalent[0].SourceSHA256
	}
	newHash := hash(in.Sources[sourceIndex])
	for i := range in.Decisions {
		if in.Decisions[i].Primary.SourceSHA256 == old {
			in.Decisions[i].Primary.SourceSHA256 = newHash
		}
		for j := range in.Decisions[i].Equivalent {
			if in.Decisions[i].Equivalent[j].SourceSHA256 == old {
				in.Decisions[i].Equivalent[j].SourceSHA256 = newHash
			}
		}
	}
}

func TestExplicitAdjudicationAndSecurityBasisCarry(t *testing.T) {
	r := requireState(t, fixture(), "RECONCILED_SYNTHETIC")
	if len(r.Observations) != 10 || len(r.SelectedEventRefs) != 9 || r.ConsolidatedCashKopecks == nil || *r.ConsolidatedCashKopecks != 125581 || r.ConsolidatedUnits["bond"] != 7 || r.ConsolidatedBasisKopecks["bond"] != 6300 || *r.ConsolidatedExternalFlowKopecks != 0 {
		t.Fatalf("wrong consolidated projection: %+v", r)
	}
	a, b := r.Accounts[0], r.Accounts[1]
	if a.CashKopecks != 100581 || a.RealizedGrossKopecks != 1800 || a.CouponsKopecks != 100 || a.AmortizationKopecks != 1000 || a.FeesKopecks != 4 || a.TaxesKopecks != 15 || a.InternalFlowKopecks != -5000 || len(a.Lots) != 1 || a.Lots[0].Units != 3 || a.Lots[0].BasisKopecks != 2700 || b.CashKopecks != 25000 || b.InternalFlowKopecks != 5000 || len(b.Lots) != 1 || b.Lots[0].Units != 4 || b.Lots[0].BasisKopecks != 3600 || b.Lots[0].AcquiredAt != a.Lots[0].AcquiredAt {
		t.Fatalf("basis, cash or actual postings wrong: a=%+v b=%+v", a, b)
	}
	again := requireState(t, fixture(), "RECONCILED_SYNTHETIC")
	if !reflect.DeepEqual(r, again) || r.InputSHA256 == "" || r.ResultSHA256 == "" {
		t.Fatal("fixture replay drift")
	}
	reordered := fixture()
	slices.Reverse(reordered.ExpectedAccounts)
	slices.Reverse(reordered.Accounts)
	slices.Reverse(reordered.Sources)
	slices.Reverse(reordered.Decisions)
	canonical := requireState(t, reordered, "RECONCILED_SYNTHETIC")
	if canonical.InputSHA256 != r.InputSHA256 || canonical.ResultSHA256 != r.ResultSHA256 {
		t.Fatal("insertion order changed reproducible projection")
	}
}

func TestTwoLotFIFOTransferAndSale(t *testing.T) {
	in := fixture()
	t0 := in.Accounts[0].Opening.At
	in.Accounts[0].Opening.Lots = []Lot{
		{EventRef: "first", InstrumentRef: "bond", AcquiredAt: t0.Add(-48 * time.Hour), Units: 5, BasisKopecks: 5500, BasisKnown: true, PrincipalPerUnitKopecks: 1000},
		{EventRef: "second", InstrumentRef: "bond", AcquiredAt: t0.Add(-24 * time.Hour), Units: 5, BasisKopecks: 4500, BasisKnown: true, PrincipalPerUnitKopecks: 1000},
	}
	r := requireState(t, in, "RECONCILED_SYNTHETIC")
	a, b := r.Accounts[0], r.Accounts[1]
	// After 100 principal per unit, transfer 4 of the first lot; sale consumes its last unit then 2 from the second lot.
	if a.RealizedGrossKopecks != 1890 || len(a.Lots) != 1 || a.Lots[0].EventRef != "second" || a.Lots[0].Units != 3 || a.Lots[0].BasisKopecks != 2430 || len(b.Lots) != 1 || b.Lots[0].EventRef != "first" || b.Lots[0].Units != 4 || b.Lots[0].BasisKopecks != 3960 || b.Lots[0].AcquiredAt != t0.Add(-48*time.Hour) || b.Lots[0].PrincipalPerUnitKopecks != 900 || r.ConsolidatedBasisKopecks["bond"] != 6390 || *r.ConsolidatedExternalFlowKopecks != 0 {
		t.Fatalf("two-lot allocation mismatch: a=%+v b=%+v consolidated=%+v", a, b, r)
	}
}

func TestSameTimeOrderAmbiguityIsLabelIndependent(t *testing.T) {
	for _, names := range [][2]string{{"a", "z"}, {"z", "a"}} {
		t.Run("deposit-buy-"+names[0], func(t *testing.T) {
			in := fixture()
			at := in.Sources[0].Rows[8].EffectiveAt.Add(time.Minute)
			in.Sources[0].Rows = append(in.Sources[0].Rows,
				Row{AccountRef: "b", Kind: string(ledger.Deposit), CashKopecks: 5000, EffectiveAt: at},
				Row{AccountRef: "b", Kind: string(ledger.Buy), InstrumentRef: "bond", Units: 2, CashKopecks: -30000, PrincipalPerUnitKopecks: 900, EffectiveAt: at},
			)
			rehashSource(&in, 0)
			sha := hash(in.Sources[0])
			in.Decisions = append(in.Decisions, Decision{EventRef: names[0], Primary: RowRef{sha, 9}, ReviewedAt: in.Decisions[0].ReviewedAt}, Decision{EventRef: names[1], Primary: RowRef{sha, 10}, ReviewedAt: in.Decisions[0].ReviewedAt})
			in.Accounts[1].Snapshot.CashKopecks = 0
			in.Accounts[1].Snapshot.Positions[0].Units = 6
			r := requireState(t, in, "BLOCKED")
			if !slices.Contains(r.Gaps, "SAME_TIME_ORDER_UNKNOWN") || len(r.Accounts) != 0 || r.ConsolidatedCashKopecks != nil {
				t.Fatalf("label-dependent deposit/buy outcome: %+v", r)
			}
		})
		t.Run("buy-security-out-"+names[0], func(t *testing.T) {
			in := fixture()
			at := in.Sources[0].Rows[8].EffectiveAt.Add(time.Minute)
			in.Sources[0].Rows = append(in.Sources[0].Rows,
				Row{AccountRef: "a", Kind: string(ledger.Buy), InstrumentRef: "bond", Units: 2, CashKopecks: -2000, PrincipalPerUnitKopecks: 900, EffectiveAt: at},
				Row{AccountRef: "a", Kind: string(SecurityOut), InstrumentRef: "bond", TransferRef: "later-security", Units: 4, PrincipalPerUnitKopecks: 900, EffectiveAt: at},
				Row{AccountRef: "b", Kind: string(SecurityIn), InstrumentRef: "bond", TransferRef: "later-security", Units: 4, PrincipalPerUnitKopecks: 900, EffectiveAt: at},
			)
			rehashSource(&in, 0)
			sha := hash(in.Sources[0])
			in.Decisions = append(in.Decisions,
				Decision{EventRef: names[0], Primary: RowRef{sha, 9}, ReviewedAt: in.Decisions[0].ReviewedAt},
				Decision{EventRef: names[1], Primary: RowRef{sha, 10}, ReviewedAt: in.Decisions[0].ReviewedAt},
				Decision{EventRef: "later-in", Primary: RowRef{sha, 11}, ReviewedAt: in.Decisions[0].ReviewedAt},
			)
			in.Accounts[0].Snapshot.CashKopecks -= 2000
			in.Accounts[0].Snapshot.Positions[0].Units = 1
			in.Accounts[1].Snapshot.Positions[0].Units = 8
			r := requireState(t, in, "BLOCKED")
			if !slices.Contains(r.Gaps, "SAME_TIME_ORDER_UNKNOWN") || len(r.Accounts) != 0 || r.ConsolidatedCashKopecks != nil {
				t.Fatalf("label-dependent security transfer outcome: %+v", r)
			}
		})
	}
	in := fixture()
	in.Sources[0].Rows[3].EffectiveAt = in.Sources[0].Rows[2].EffectiveAt
	rehashSource(&in, 0)
	r := requireState(t, in, "BLOCKED")
	if !slices.Contains(r.Gaps, "SAME_TIME_ORDER_UNKNOWN") {
		t.Fatalf("same-time fee/tax was silently ordered: %v", r.Gaps)
	}
}

func TestMissingOrConflictingEvidenceBlocks(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Input)
		gap    string
	}{
		{"missing-account", func(in *Input) { in.Accounts = in.Accounts[:1] }, "ACCOUNT_ROSTER_MISMATCH"},
		{"roster-incomplete", func(in *Input) { in.RosterComplete = false }, "ACCOUNT_ROSTER_INCOMPLETE"},
		{"roster-retrieved-late", func(in *Input) { in.RosterRetrievedAt = in.AsOf.Add(time.Second) }, "ACCOUNT_ROSTER_INCOMPLETE"},
		{"opening-incomplete", func(in *Input) { in.Accounts[0].Opening.Complete = false }, "OPENING_UNKNOWN_OR_LATE"},
		{"basis-unknown", func(in *Input) { in.Accounts[0].Opening.Lots[0].BasisKnown = false }, "OPENING_LOT_BASIS_UNKNOWN"},
		{"pending-unknown", func(in *Input) { in.Accounts[1].Snapshot.PendingKnown = false }, "SNAPSHOT_OR_PENDING_UNKNOWN"},
		{"cash-conflict", func(in *Input) { in.Accounts[0].Snapshot.CashKopecks++ }, "LEDGER_PROJECTION_UNAVAILABLE"},
		{"report-conflict", func(in *Input) { in.Sources[1].Rows[0].CashKopecks++; rehashSource(in, 1) }, "BROKER_REPORT_CONFLICT"},
		{"unadjudicated", func(in *Input) { in.Decisions = in.Decisions[:8] }, "UNADJUDICATED_OBSERVATION"},
		{"cash-unpaired", func(in *Input) { in.Sources[0].Rows[5].TransferRef = "other"; rehashSource(in, 0) }, "TRANSFER_UNPAIRED_OR_UNEQUAL"},
		{"security-unpaired", func(in *Input) { in.Sources[0].Rows[7].TransferRef = "other"; rehashSource(in, 0) }, "TRANSFER_UNPAIRED_OR_UNEQUAL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := fixture()
			tc.mutate(&in)
			r := requireState(t, in, "BLOCKED")
			if !slices.Contains(r.Gaps, tc.gap) || r.ConsolidatedCashKopecks != nil || len(r.Accounts) != 0 {
				t.Fatalf("not fail closed: %+v", r)
			}
			if len(r.Observations) != 10 {
				t.Fatal("blocked result lost source-pinned rows")
			}
		})
	}
}

func TestActualSignedTaxAndTemporalGates(t *testing.T) {
	in := fixture()
	in.Sources[0].Rows[3].CashKopecks = 5 // A refund is not a modeled 15% deduction.
	rehashSource(&in, 0)
	in.Accounts[0].Snapshot.CashKopecks += 20
	r := requireState(t, in, "RECONCILED_SYNTHETIC")
	if r.Accounts[0].TaxesKopecks != -5 || r.Accounts[0].FeesKopecks != 4 {
		t.Fatalf("actual signed postings distorted: %+v", r.Accounts[0])
	}
	for _, tc := range []struct {
		name   string
		mutate func(*Input)
		gap    string
	}{
		{"opening-retrieved-late", func(x *Input) { x.Accounts[0].Opening.RetrievedAt = x.AsOf.Add(time.Second) }, "OPENING_UNKNOWN_OR_LATE"},
		{"opening-before-balance-time", func(x *Input) { x.Accounts[0].Opening.PublishedAt = x.Accounts[0].Opening.At.Add(-time.Second) }, "OPENING_UNKNOWN_OR_LATE"},
		{"snapshot-before-balance-time", func(x *Input) {
			x.Accounts[0].Snapshot.PublishedAt = x.Accounts[0].Opening.At
			x.Accounts[0].Snapshot.RetrievedAt = x.Accounts[0].Opening.At
		}, "SNAPSHOT_OR_PENDING_UNKNOWN"},
		{"snapshot-published-late", func(x *Input) {
			x.Accounts[0].Snapshot.PublishedAt = x.AsOf.Add(time.Second)
			x.Accounts[0].Snapshot.RetrievedAt = x.AsOf.Add(2 * time.Second)
		}, "SNAPSHOT_OR_PENDING_UNKNOWN"},
		{"snapshot-before-operation", func(x *Input) { x.Accounts[0].Snapshot.At = x.Accounts[0].Opening.At.Add(time.Second) }, "LEDGER_PROJECTION_UNAVAILABLE"},
		{"row-effective-later", func(x *Input) { x.Sources[0].Rows[8].EffectiveAt = x.AsOf.Add(time.Second); rehashSource(x, 0) }, "ADJUDICATION_EVIDENCE_UNAVAILABLE"},
		{"source-published-later", func(x *Input) {
			x.Sources[0].PublishedAt = x.AsOf.Add(time.Second)
			x.Sources[0].RetrievedAt = x.AsOf.Add(2 * time.Second)
			rehashSource(x, 0)
		}, "ADJUDICATION_EVIDENCE_UNAVAILABLE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := fixture()
			tc.mutate(&x)
			r := requireState(t, x, "BLOCKED")
			if !slices.Contains(r.Gaps, tc.gap) {
				t.Fatalf("temporal gate wrong: %v", r.Gaps)
			}
		})
	}
}

func TestCorrectionsMustBeLinkedAndDated(t *testing.T) {
	in := fixture()
	newRow := in.Sources[0].Rows[0]
	newRow.CashKopecks = 110
	newRow.ProviderID = "different-after-correction"
	late := Source{Kind: Broker, PublishedAt: in.AsOf.Add(-time.Hour), RetrievedAt: in.AsOf.Add(2 * time.Hour), Rows: []Row{newRow}, Synthetic: true}
	in.Sources = append(in.Sources, late)
	in.Decisions = append(in.Decisions, Decision{EventRef: "coupon-corrected", Primary: RowRef{hash(late), 0}, Corrects: "coupon", ReviewedAt: in.AsOf.Add(3 * time.Hour)})
	before := requireState(t, in, "RECONCILED_SYNTHETIC")
	if before.Accounts[0].CouponsKopecks != 100 {
		t.Fatal("future correction leaked")
	}
	base := requireState(t, fixture(), "RECONCILED_SYNTHETIC")
	if before.InputSHA256 != base.InputSHA256 || before.ResultSHA256 != base.ResultSHA256 || !reflect.DeepEqual(before, base) {
		t.Fatal("later-retrieved correction changed earlier as-of view")
	}
	in.AsOf = in.AsOf.Add(4 * time.Hour)
	in.Accounts[0].Snapshot.CashKopecks += 10
	in.Accounts[0].Snapshot.At = in.AsOf
	in.Accounts[0].Snapshot.PublishedAt = in.AsOf
	in.Accounts[0].Snapshot.RetrievedAt = in.AsOf
	after := requireState(t, in, "RECONCILED_SYNTHETIC")
	if after.Accounts[0].CouponsKopecks != 110 || after.Accounts[0].CashKopecks != 100591 || len(after.SelectedEventRefs) != 9 {
		t.Fatalf("correction not selected: %+v", after)
	}
	for _, tc := range []struct {
		name   string
		mutate func(*Input)
	}{
		{"orphan", func(x *Input) { x.Decisions[len(x.Decisions)-1].Corrects = "missing" }},
		{"fork", func(x *Input) {
			other := x.Sources[len(x.Sources)-1]
			other.Rows = append([]Row(nil), other.Rows...)
			other.Rows[0].ProviderID = "second-correction-source"
			x.Sources = append(x.Sources, other)
			d := x.Decisions[len(x.Decisions)-1]
			d.EventRef = "fork"
			d.Primary = RowRef{hash(other), 0}
			x.Decisions = append(x.Decisions, d)
		}},
		{"cycle", func(x *Input) { x.Decisions[0].Corrects = "coupon-corrected" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := in
			x.Decisions = append([]Decision(nil), in.Decisions...)
			tc.mutate(&x)
			r := requireState(t, x, "BLOCKED")
			if !slices.Contains(r.Gaps, "CORRECTION_ORPHAN_FORK_OR_CYCLE") {
				t.Fatalf("wrong correction failure: %v", r.Gaps)
			}
		})
	}
}

func TestUnavailableEvidenceCannotChangeAsOfReplay(t *testing.T) {
	base := requireState(t, fixture(), "RECONCILED_SYNTHETIC")
	in := fixture()
	late := Source{Kind: Broker, PublishedAt: in.AsOf.Add(time.Minute), RetrievedAt: in.AsOf.Add(2 * time.Minute), Rows: []Row{{AccountRef: "a", Kind: "malformed", EffectiveAt: in.AsOf.Add(time.Minute)}}, Synthetic: false}
	in.Sources = append(in.Sources, late)
	in.Decisions = append(in.Decisions, Decision{EventRef: in.Decisions[0].EventRef, Primary: RowRef{SourceSHA256: "bad", Ordinal: -1}, ReviewedAt: in.AsOf.Add(time.Minute)})
	got := requireState(t, in, "RECONCILED_SYNTHETIC")
	if !reflect.DeepEqual(got, base) {
		t.Fatal("unavailable malformed source or future duplicate adjudication changed as-of result")
	}
}

func TestCorrectionLineageAndDistinctnessRequireAvailableEvidence(t *testing.T) {
	in := fixture()
	first := in.Sources[0].Rows[0]
	first.CashKopecks = 110
	second := first
	second.CashKopecks = 120
	pub := in.Sources[0].PublishedAt
	retrieved := in.Sources[0].RetrievedAt
	firstSource := Source{Kind: Broker, PublishedAt: pub, RetrievedAt: retrieved, Rows: []Row{first}, Synthetic: true}
	secondSource := Source{Kind: Broker, PublishedAt: pub, RetrievedAt: retrieved, Rows: []Row{second}, Synthetic: true}
	in.Sources = append(in.Sources, firstSource, secondSource)
	in.Decisions = append(in.Decisions,
		Decision{EventRef: "coupon-v2", Primary: RowRef{hash(firstSource), 0}, Corrects: "coupon", ReviewedAt: in.Decisions[0].ReviewedAt.Add(time.Minute)},
		Decision{EventRef: "coupon-v3", Primary: RowRef{hash(secondSource), 0}, Corrects: "coupon-v2", ReviewedAt: in.Decisions[0].ReviewedAt.Add(2 * time.Minute)},
	)
	in.Accounts[0].Snapshot.CashKopecks += 20
	got := requireState(t, in, "RECONCILED_SYNTHETIC")
	if got.Accounts[0].CouponsKopecks != 120 || !slices.Contains(got.SelectedEventRefs, "coupon-v3") {
		t.Fatal("three-version correction chain was not selected")
	}
	bad := fixture()
	bad.Decisions[2].DistinctFrom = []string{"tax"}
	bad.Decisions[3].DistinctFrom = nil
	bad.Decisions[3].ReviewedAt = bad.Decisions[2].ReviewedAt.Add(time.Minute)
	r := requireState(t, bad, "BLOCKED")
	if !slices.Contains(r.Gaps, "DISTINCT_ID_EVIDENCE_UNAVAILABLE") {
		t.Fatalf("later identity evidence accepted: %v", r.Gaps)
	}
}

func TestBoundsAndOverflow(t *testing.T) {
	in := fixture()
	in.Sources[0].Rows[0].CashKopecks = math.MaxInt64
	r := requireState(t, in, "BLOCKED")
	if !slices.Contains(r.Gaps, "ADJUDICATION_EVIDENCE_UNAVAILABLE") {
		t.Fatal("changed source hash accepted")
	}
	in = fixture()
	in.Accounts[0].Opening.CashKopecks = math.MaxInt64
	r = requireState(t, in, "BLOCKED")
	if !slices.Contains(r.Gaps, "LEDGER_PROJECTION_UNAVAILABLE") {
		t.Fatalf("overflow did not block: %v", r.Gaps)
	}
	in = fixture()
	in.Sources = append(in.Sources, in.Sources[0])
	if _, err := Evaluate(in); err == nil {
		t.Fatal("duplicate source accepted")
	}
	in = fixture()
	in.Sources[0].Rows = make([]Row, 257)
	if _, err := Evaluate(in); err == nil {
		t.Fatal("oversized source accepted")
	}
	in = fixture()
	in.Accounts[0].Opening.Lots[0].AcquiredAt = time.Date(-1, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := Evaluate(in); err == nil {
		t.Fatal("unserializable year accepted with a misleading hash")
	}
	in = fixture()
	in.RosterSourceRef = strings.Repeat("x", 4<<20)
	if _, err := Evaluate(in); err == nil {
		t.Fatal("oversized input accepted")
	}
}

func TestCashOnlyProjectionMatchesExistingLedger(t *testing.T) {
	in := fixture()
	in.Sources[0].Rows = append(append([]Row(nil), in.Sources[0].Rows[:6]...), in.Sources[0].Rows[8])
	in.Decisions = append(append([]Decision(nil), in.Decisions[:6]...), in.Decisions[8])
	in.Decisions[6].Primary.Ordinal = 6
	rehashSource(&in, 0)
	in.Accounts[0].Snapshot.Positions[0].Units = 7
	in.Accounts[1].Snapshot.Positions = []Position{}
	r := requireState(t, in, "RECONCILED_SYNTHETIC")
	ordinary := ledger.Input{AsOf: in.AsOf}
	for _, a := range in.Accounts {
		opening := &ledger.Opening{At: a.Opening.At, RetrievedAt: a.Opening.RetrievedAt, Source: a.Opening.SourceRef, Complete: true, CashKopecks: a.Opening.CashKopecks}
		for _, lot := range a.Opening.Lots {
			opening.Lots = append(opening.Lots, ledger.Lot{EventRef: lot.EventRef, InstrumentRef: lot.InstrumentRef, AcquiredAt: lot.AcquiredAt, Units: lot.Units, BasisKopecks: lot.BasisKopecks, PrincipalPerUnitKopecks: lot.PrincipalPerUnitKopecks})
		}
		positions := []ledger.BrokerPosition{}
		for _, p := range a.Snapshot.Positions {
			positions = append(positions, ledger.BrokerPosition{InstrumentRef: p.InstrumentRef, Units: p.Units, BlockedUnits: p.BlockedUnits})
		}
		cash := a.Snapshot.CashKopecks
		ordinary.Accounts = append(ordinary.Accounts, ledger.AccountInput{Ref: a.Ref, Opening: opening, BrokerCash: &cash, BrokerPositions: positions, PendingOrders: []ledger.PendingOrder{}, SnapshotSource: a.Snapshot.SourceRef})
	}
	for i, row := range in.Sources[0].Rows {
		ordinary.Operations = append(ordinary.Operations, ledger.Operation{AccountRef: row.AccountRef, EventRef: in.Decisions[i].EventRef, Version: 1, Kind: ledger.Kind(row.Kind), InstrumentRef: row.InstrumentRef, Units: row.Units, CashKopecks: row.CashKopecks, PrincipalPerUnitKopecks: row.PrincipalPerUnitKopecks, Currency: "RUB", EffectiveAt: row.EffectiveAt, PublishedAt: in.Sources[0].PublishedAt, RetrievedAt: in.Sources[0].RetrievedAt, Source: "synthetic-broker", TransferRef: row.TransferRef})
	}
	legacy, err := ledger.Build(ordinary)
	if err != nil || !legacy.Reconciled {
		t.Fatalf("existing ledger did not reconcile fixture: err=%v report=%+v", err, legacy)
	}
	if *legacy.Consolidated.CashKopecks != *r.ConsolidatedCashKopecks || legacy.Consolidated.ExternalFlowKopecks != *r.ConsolidatedExternalFlowKopecks {
		t.Fatalf("consolidated parity failed: %+v %+v", legacy.Consolidated, r)
	}
	for i, a := range r.Accounts {
		b := legacy.Accounts[i]
		if a.Ref != b.Ref || a.CashKopecks != *b.CashKopecks || a.RealizedGrossKopecks != b.RealizedGrossKopecks || a.CouponsKopecks != b.CouponsKopecks || a.AmortizationKopecks != b.AmortizationKopecks || a.FeesKopecks != b.FeesKopecks || a.TaxesKopecks != b.TaxesKopecks || a.InternalFlowKopecks != b.InternalFlowKopecks || a.ExternalFlowKopecks != b.ExternalFlowKopecks {
			t.Fatalf("account parity failed: observed=%+v existing=%+v", a, b)
		}
	}
}

func TestReusedProviderIDNeverDefinesLogicalIdentity(t *testing.T) {
	in := fixture()
	if in.Sources[0].Rows[2].ProviderID != in.Sources[0].Rows[3].ProviderID {
		t.Fatal("fixture lost reused ID")
	}
	r := requireState(t, in, "RECONCILED_SYNTHETIC")
	if !slices.Contains(r.SelectedEventRefs, "fee") || !slices.Contains(r.SelectedEventRefs, "tax") {
		t.Fatal("same provider ID silently deduplicated")
	}
	in.Decisions[2].DistinctFrom = nil
	in.Decisions[3].DistinctFrom = nil
	r = requireState(t, in, "BLOCKED")
	if !slices.Contains(r.Gaps, "PROVIDER_ID_REUSE_UNRESOLVED") {
		t.Fatalf("unreviewed reuse accepted: %v", r.Gaps)
	}
	in = fixture()
	in.Sources[1].Rows[0] = in.Sources[0].Rows[2]
	rehashSource(&in, 1)
	in.Decisions[0].Equivalent = nil
	in.Decisions = append(in.Decisions, Decision{EventRef: "fee-report", Primary: RowRef{hash(in.Sources[1]), 0}, ReviewedAt: in.AsOf.Add(-time.Hour)})
	r = requireState(t, in, "BLOCKED")
	if !slices.Contains(r.Gaps, "PROVIDER_ID_REUSE_UNRESOLVED") {
		t.Fatalf("ambiguous cross-source mapping accepted: %v", r.Gaps)
	}
}
