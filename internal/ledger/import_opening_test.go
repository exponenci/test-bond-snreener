package ledger

import (
	"strings"
	"testing"
	"time"
)

func TestImportOpeningCSVCompleteness(t *testing.T) {
	header := strings.Join(openingCSVHeader, ",") + "\n"
	row := "A,2026-10-28T12:00:00Z,10000,true,bond,old-buy,2026-09-01T10:00:00Z,2,20000,100000\n"
	openings, hash, err := ImportOpeningCSV(strings.NewReader(header+row), testAsOf)
	if err != nil {
		t.Fatal(err)
	}
	if len(openings) != 1 || !openings[0].Opening.Complete || openings[0].Opening.RawSHA256 != hash || len(openings[0].Opening.Lots) != 1 {
		t.Fatalf("opening provenance missing: %+v", openings)
	}
	a := account("A", 0, 10000, []BrokerPosition{{InstrumentRef: "bond", Units: 2}}, []PendingOrder{})
	a.Opening = &openings[0].Opening
	r, err := Build(Input{AsOf: testAsOf, Accounts: []AccountInput{a}})
	if err != nil {
		t.Fatal(err)
	}
	if !r.Reconciled || *r.Accounts[0].CashKopecks != 10000 {
		t.Fatalf("sourced opening did not reconcile: %+v", r)
	}

	incomplete := strings.Replace(row, ",true,", ",false,", 1)
	openings, _, err = ImportOpeningCSV(strings.NewReader(header+incomplete), testAsOf)
	if err != nil {
		t.Fatal(err)
	}
	a.Opening = &openings[0].Opening
	r, err = Build(Input{AsOf: testAsOf, Accounts: []AccountInput{a}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Reconciled || r.Accounts[0].CashKopecks != nil {
		t.Fatalf("incomplete opening was treated as complete: %+v", r)
	}
	if r.Incidents[0].Code != MissingOpening {
		t.Fatalf("missing completeness incident: %+v", r.Incidents)
	}

	openings, _, err = ImportOpeningCSV(strings.NewReader(header+row), testAsOf.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	a.Opening = &openings[0].Opening
	r, err = Build(Input{AsOf: testAsOf, Accounts: []AccountInput{a}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Reconciled || r.Accounts[0].CashKopecks != nil {
		t.Fatalf("future retrieval leaked into replay: %+v", r)
	}
}

func TestImportOpeningCSVRejectsMissingAssertionAndConflicts(t *testing.T) {
	header := strings.Join(openingCSVHeader, ",") + "\n"
	row := "A,2026-10-28T12:00:00Z,10000,true,,,,,,\n"
	for _, body := range []string{
		header,
		header + strings.Replace(row, ",true,", ",,", 1),
		header + row + strings.Replace(row, ",10000,", ",10001,", 1),
		header + strings.Replace(row, ",true,", ",TRUE,", 1),
	} {
		if _, _, err := ImportOpeningCSV(strings.NewReader(body), testAsOf); err == nil {
			t.Fatalf("invalid opening accepted: %q", body)
		}
	}
}
