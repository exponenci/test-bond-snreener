package ledger

import (
	"strings"
	"testing"
	"time"
)

var testAsOf = time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)

func event(account, id string, kind Kind, cash, units int64) Operation {
	return Operation{AccountRef: account, EventRef: id, Version: 1, Kind: kind, CashKopecks: cash, Units: units,
		InstrumentRef: "bond", Currency: "RUB", EffectiveAt: testAsOf.Add(-2 * time.Hour),
		PublishedAt: testAsOf.Add(-time.Hour), RetrievedAt: testAsOf, Source: "synthetic-test"}
}

func account(ref string, opening int64, broker int64, positions []BrokerPosition, pending []PendingOrder) AccountInput {
	return AccountInput{Ref: ref, Opening: &Opening{At: testAsOf.Add(-24 * time.Hour), RetrievedAt: testAsOf, CashKopecks: opening, Source: "synthetic-test", Complete: true},
		BrokerCash: ptr(broker), BrokerPositions: positions, PendingOrders: pending, SnapshotSource: "synthetic-test"}
}

func TestSyntheticTwoAccountReconciliation(t *testing.T) {
	buy := event("A", "buy", Buy, -400000, 4)
	buy.EffectiveAt = testAsOf.Add(-9 * time.Hour)
	buy.PrincipalPerUnitKopecks = 100000
	coupon := event("A", "coupon", Coupon, 7000, 0)
	coupon.EffectiveAt = testAsOf.Add(-8 * time.Hour)
	amort := event("A", "amort", Amortize, 5000, 0)
	amort.EffectiveAt = testAsOf.Add(-7 * time.Hour)
	amort.PrincipalPerUnitKopecks = 1250
	fee := event("A", "fee", Fee, -100, 0)
	tax := event("A", "tax", Tax, -270, 0)
	transferIn := event("A", "transfer-in", TransferIn, 40080, 0)
	transferIn.TransferRef = "owned-1"
	withdrawal := event("A", "withdrawal", Withdrawal, -89080, 0)
	deposit := event("B", "deposit", Deposit, 50000, 0)
	transferOut := event("B", "transfer-out", TransferOut, -40080, 0)
	transferOut.TransferRef = "owned-1"
	in := Input{AsOf: testAsOf, Accounts: []AccountInput{
		account("A", 1000000, 562630, []BrokerPosition{{InstrumentRef: "bond", Units: 4, BlockedUnits: 1}}, []PendingOrder{{OrderRef: "pending-1", InstrumentRef: "bond", Side: Sell, Remaining: 1}}),
		account("B", 0, 9920, []BrokerPosition{}, []PendingOrder{}),
	}, Operations: []Operation{buy, coupon, amort, fee, tax, transferIn, withdrawal, deposit, transferOut}}
	r, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Reconciled || len(r.Incidents) != 0 {
		t.Fatalf("expected clean reconciliation: %+v", r.Incidents)
	}
	if got := *r.Accounts[0].CashKopecks; got != 562630 {
		t.Fatalf("A cash = %d", got)
	}
	if got := *r.Accounts[1].CashKopecks; got != 9920 {
		t.Fatalf("B cash = %d", got)
	}
	if got := *r.Consolidated.CashKopecks; got != 572550 {
		t.Fatalf("consolidated cash = %d", got)
	}
	if got := r.Consolidated.ExternalFlowKopecks; got != -39080 {
		t.Fatalf("external flow = %d", got)
	}
	if got := r.Accounts[0].Positions[0].CostBasisKopecks; got == nil || *got != 395000 {
		t.Fatalf("basis after amortization = %d", got)
	}
	if got := r.Accounts[0].Positions[0].AvailableUnits; got == nil || *got != 3 {
		t.Fatalf("available units = %d", got)
	}
	if r.Consolidated.FeesKopecks != 100 || r.Consolidated.TaxesKopecks != 270 {
		t.Fatalf("actual expenses lost: %+v", r.Consolidated)
	}
}

func TestPartialSaleFIFOAndVersionedCorrection(t *testing.T) {
	buy := event("A", "buy", Buy, -50000, 5)
	buy.EffectiveAt = testAsOf.Add(-9 * time.Hour)
	sale := event("A", "sell", Sell, 21000, 2)
	corrected := sale
	corrected.Version = 2
	corrected.CashKopecks = 22000
	late := event("A", "late", Deposit, 99999, 0)
	late.PublishedAt = testAsOf.Add(time.Hour)
	late.RetrievedAt = late.PublishedAt
	in := Input{AsOf: testAsOf, Accounts: []AccountInput{account("A", 50000, 22000, []BrokerPosition{{InstrumentRef: "bond", Units: 3}}, []PendingOrder{})},
		Operations: []Operation{buy, buy, sale, corrected, late}}
	r, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Reconciled || r.OperationCount != 2 {
		t.Fatalf("correction or dedupe failed: %+v", r)
	}
	if r.Accounts[0].RealizedGrossKopecks != 2000 {
		t.Fatalf("realized P&L = %d", r.Accounts[0].RealizedGrossKopecks)
	}
	if p := r.Accounts[0].Positions[0]; p.Units == nil || *p.Units != 3 || p.CostBasisKopecks == nil || *p.CostBasisKopecks != 30000 {
		t.Fatalf("remaining lot: %+v", p)
	}
}

func TestMissingHistoryAndUnpairedTransferStayVisible(t *testing.T) {
	transfer := event("A", "transfer", TransferOut, -100, 0)
	transfer.TransferRef = "missing-pair"
	in := Input{AsOf: testAsOf, Accounts: []AccountInput{{Ref: "A", BrokerCash: ptr(100), BrokerPositions: []BrokerPosition{}, PendingOrders: []PendingOrder{}, SnapshotSource: "synthetic-test"}}, Operations: []Operation{transfer}}
	r, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	if r.Reconciled || r.Accounts[0].CashKopecks != nil || r.Consolidated.CashKopecks != nil {
		t.Fatalf("unknown opening treated as known: %+v", r)
	}
	seen := map[IncidentCode]bool{}
	for _, i := range r.Incidents {
		seen[i.Code] = true
	}
	if !seen[MissingOpening] || !seen[UnpairedTransfer] {
		t.Fatalf("missing incidents: %+v", r.Incidents)
	}
}

func TestBrokerHoldingWithMissingOpeningHasUnknownCalculatedBasisAndUnits(t *testing.T) {
	partialBuy := event("A", "partial-buy", Buy, -10000, 1)
	a := AccountInput{Ref: "A", BrokerCash: ptr(5000), BrokerPositions: []BrokerPosition{{InstrumentRef: "bond", Units: 3}}, PendingOrders: []PendingOrder{}, SnapshotSource: "synthetic-test"}
	r, err := Build(Input{AsOf: testAsOf, Accounts: []AccountInput{a}, Operations: []Operation{partialBuy}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Reconciled || r.Accounts[0].HistoryComplete || r.Consolidated.HistoryComplete {
		t.Fatalf("partial history marked complete: %+v", r)
	}
	p := r.Accounts[0].Positions[0]
	if p.Units != nil || p.CostBasisKopecks != nil || p.AvailableUnits != nil || p.Lots != nil {
		t.Fatalf("partial operation history presented as complete: %+v", p)
	}
	if p.BrokerUnits == nil || *p.BrokerUnits != 3 {
		t.Fatalf("broker holding disappeared: %+v", p)
	}
	cp := r.Consolidated.Positions[0]
	if cp.Units != nil || cp.CostBasisKopecks != nil || cp.BrokerUnits == nil || *cp.BrokerUnits != 3 {
		t.Fatalf("consolidated unknown/observed distinction lost: %+v", cp)
	}
}

func TestImpossibleSaleDoesNotPresentPartialHoldingsAsKnown(t *testing.T) {
	a := account("A", 1000, 3000, []BrokerPosition{}, []PendingOrder{})
	a.Opening.Lots = []Lot{{EventRef: "opening-buy", InstrumentRef: "bond", AcquiredAt: a.Opening.At.Add(-time.Hour), Units: 1, BasisKopecks: 1000}}
	sale := event("A", "sell-too-many", Sell, 2000, 2)
	r, err := Build(Input{AsOf: testAsOf, Accounts: []AccountInput{a}, Operations: []Operation{sale}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Reconciled || r.Accounts[0].HistoryComplete || r.Accounts[0].Positions[0].Units != nil || r.Accounts[0].Positions[0].CostBasisKopecks != nil {
		t.Fatalf("failed sale left apparently known holdings: %+v", r)
	}
	if r.Accounts[0].CashKopecks == nil || *r.Accounts[0].CashKopecks != 3000 {
		t.Fatalf("known signed cash was lost: %+v", r)
	}
}

func TestTaxWithholdingAndRefundUseActualSignedCash(t *testing.T) {
	for _, tc := range []struct {
		name     string
		cash     []int64
		wantCash int64
		wantTax  int64
	}{
		{name: "partial refund", cash: []int64{-150, 50}, wantCash: 900, wantTax: 100},
		{name: "refund exceeds withholding", cash: []int64{-150, 200}, wantCash: 1050, wantTax: -50},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ops []Operation
			for i, cash := range tc.cash {
				id := "tax-withheld"
				if i == 1 {
					id = "tax-refund"
				}
				ops = append(ops, event("A", id, Tax, cash, 0))
			}
			r, err := Build(Input{AsOf: testAsOf, Accounts: []AccountInput{account("A", 1000, tc.wantCash, []BrokerPosition{}, []PendingOrder{})}, Operations: ops})
			if err != nil {
				t.Fatal(err)
			}
			if !r.Reconciled || *r.Accounts[0].CashKopecks != tc.wantCash || r.Accounts[0].TaxesKopecks != tc.wantTax || r.Consolidated.TaxesKopecks != tc.wantTax {
				t.Fatalf("signed tax treatment: %+v", r)
			}
		})
	}
}

func TestConflictingEventVersionIsExcluded(t *testing.T) {
	a := event("A", "deposit", Deposit, 10, 0)
	b := a
	b.CashKopecks = 11
	r, err := Build(Input{AsOf: testAsOf, Accounts: []AccountInput{account("A", 0, 0, []BrokerPosition{}, []PendingOrder{})}, Operations: []Operation{a, b}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Reconciled || r.Accounts[0].CashKopecks != nil || r.OperationCount != 0 {
		t.Fatalf("ambiguous event applied: %+v", r)
	}
}

func TestCorrectionChainAndPointInTime(t *testing.T) {
	a := event("A", "original", Deposit, 10, 0)
	b := event("A", "correction-1", Deposit, 20, 0)
	b.Supersedes = "original"
	c := event("A", "correction-2", Deposit, 30, 0)
	c.Supersedes = "correction-1"
	r, err := Build(Input{AsOf: testAsOf, Accounts: []AccountInput{account("A", 0, 30, []BrokerPosition{}, []PendingOrder{})}, Operations: []Operation{a, b, c}})
	if err != nil {
		t.Fatal(err)
	}
	if !r.Reconciled || r.OperationCount != 1 || *r.Accounts[0].CashKopecks != 30 {
		t.Fatalf("correction chain: %+v", r)
	}
	c.PublishedAt = testAsOf.Add(time.Hour)
	c.RetrievedAt = c.PublishedAt
	r, err = Build(Input{AsOf: testAsOf, Accounts: []AccountInput{account("A", 0, 20, []BrokerPosition{}, []PendingOrder{})}, Operations: []Operation{a, b, c}})
	if err != nil {
		t.Fatal(err)
	}
	if !r.Reconciled || *r.Accounts[0].CashKopecks != 20 {
		t.Fatalf("future correction leaked into snapshot: %+v", r)
	}
}

func TestImportReportCSV(t *testing.T) {
	line := strings.Join(reportCSVHeader, ",") + "\nA,e1,1,,DEPOSIT,,0,123,,RUB,2026-10-28T10:00:00Z,2026-10-28T11:00:00Z,\n"
	ops, hash, err := ImportReportCSV(strings.NewReader(line), testAsOf)
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) != 1 || ops[0].CashKopecks != 123 || ops[0].RawSHA256 != hash || len(hash) != 64 {
		t.Fatalf("bad import: %+v %s", ops, hash)
	}
	if _, _, err := ImportReportCSV(strings.NewReader(strings.Replace(line, "123", "1.23", 1)), testAsOf); err == nil {
		t.Fatal("decimal cash accepted")
	}
	quoted := strings.Replace(line, "A,e1", "\"A, quoted\",e1", 1)
	ops, _, err = ImportReportCSV(strings.NewReader(quoted), testAsOf)
	if err != nil || ops[0].AccountRef != "A, quoted" {
		t.Fatalf("quoted CSV field: %+v %v", ops, err)
	}
}
