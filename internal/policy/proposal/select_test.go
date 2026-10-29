package proposal

import "testing"

func TestOneLotEnumerationPrefersPolicyValidNetBenefit(t *testing.T) {
	safe := fixture()
	unsafe := fixture()
	unsafe.Trade.InstrumentRef = "hypothetical-high-gross"
	unsafe.Proposed.Positions[0].InstrumentRef = unsafe.Trade.InstrumentRef
	unsafe.Proposed.Positions[0].FutureReceiptsKopecks = 900000
	unsafe.Gates.EvidenceReviewed = false
	s, err := SelectBestOneLot([]Input{unsafe, safe})
	if err != nil {
		t.Fatal(err)
	}
	if s.NoTradeSelected || s.SelectedInstrumentRef != safe.Trade.InstrumentRef || s.GreedyGrossInstrumentRef != unsafe.Trade.InstrumentRef || s.GreedyGrossPolicyPass || len(s.Compared) != 2 || s.InputSetSHA256 == "" {
		t.Fatalf("unsafe greedy not separated: %+v", s)
	}
	reversed, err := SelectBestOneLot([]Input{safe, unsafe})
	if err != nil {
		t.Fatal(err)
	}
	if reversed.InputSetSHA256 != s.InputSetSHA256 || reversed.SelectedInstrumentRef != s.SelectedInstrumentRef {
		t.Fatal("candidate input order changed selection")
	}
}

func TestOneLotEnumerationAbstainsWhenAllBlocked(t *testing.T) {
	a := fixture()
	a.Gates.Reconciled = false
	s, err := SelectBestOneLot([]Input{a})
	if err != nil {
		t.Fatal(err)
	}
	if !s.NoTradeSelected || s.SelectedInstrumentRef != "" || s.GreedyGrossInstrumentRef == "" {
		t.Fatalf("blocked candidate selected: %+v", s)
	}
}

func TestOneLotEnumerationRejectsMixedSnapshotAndDuplicate(t *testing.T) {
	a := fixture()
	b := fixture()
	if _, err := SelectBestOneLot([]Input{a, b}); err == nil {
		t.Fatal("duplicate instrument accepted")
	}
	b.Trade.InstrumentRef = "other"
	b.Proposed.Positions[0].InstrumentRef = "other"
	b.Current.CashKopecks++
	if _, err := SelectBestOneLot([]Input{a, b}); err == nil {
		t.Fatal("mixed current snapshot accepted")
	}
	b = fixture()
	b.Trade.InstrumentRef = "other"
	b.Proposed.Positions[0].InstrumentRef = "other"
	b.Alternatives[0].Scenario.Positions[0].FutureReceiptsKopecks++
	if _, err := SelectBestOneLot([]Input{a, b}); err == nil {
		t.Fatal("mixed OFZ benchmark accepted")
	}
}

func TestEmptyCandidateSetAbstainsWithoutSnapshot(t *testing.T) {
	s, err := SelectBestOneLot(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !s.NoTradeSelected || s.ProvenanceState != "NO_INPUT_SNAPSHOT" || len(s.ReasonCodes) != 1 || s.ReasonCodes[0] != "NO_CANDIDATES" || s.InputSetSHA256 == "" {
		t.Fatalf("empty set must abstain: %+v", s)
	}
}
