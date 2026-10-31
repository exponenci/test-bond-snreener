package ownerprofile

import (
	"slices"
	"testing"
)

func completeInput() Input {
	return Input{InvestorClass: NonQualified, AccountType: Ordinary, OneTaxPerson: true, RosterVerified: true, ExpectedAccountRefs: []string{"a", "b"}, Accounts: []Account{{Ref: "a", Type: Ordinary, SameTaxPersonVerified: true, HistoryComplete: true, OpeningBasisVerified: true}, {Ref: "b", Type: Ordinary, SameTaxPersonVerified: true, HistoryComplete: true, OpeningBasisVerified: true}}}
}

func TestOwnerReadiness(t *testing.T) {
	cases := []struct {
		name   string
		change func(*Input)
		ready  bool
		reason string
	}{
		{"ordinary same-person accounts with complete evidence", func(*Input) {}, true, ""},
		{"synthetic never owner-ready", func(in *Input) { in.Synthetic = true }, false, "SYNTHETIC_OWNER_EVIDENCE"},
		{"unknown roster", func(in *Input) { in.RosterVerified = false; in.ExpectedAccountRefs = nil }, false, "ACCOUNT_ROSTER_UNVERIFIED"},
		{"partial history", func(in *Input) { in.Accounts[1].HistoryComplete = false }, false, "ACCOUNT_HISTORY_INCOMPLETE"},
		{"opening basis missing", func(in *Input) { in.Accounts[0].OpeningBasisVerified = false }, false, "OPENING_BASIS_UNVERIFIED"},
		{"different tax person", func(in *Input) { in.Accounts[1].SameTaxPersonVerified = false }, false, "ACCOUNT_TAX_PERSON_UNVERIFIED"},
		{"IIS excluded", func(in *Input) { in.Accounts[1].Type = "IIS" }, false, "ACCOUNT_TYPE_UNVERIFIED_OR_OUT_OF_SCOPE"},
		{"missing closed account", func(in *Input) { in.Accounts = in.Accounts[:1] }, false, "ACCOUNT_ROSTER_CONFLICT"},
		{"duplicate account", func(in *Input) { in.Accounts[1].Ref = "a" }, false, "ACCOUNT_ROSTER_CONFLICT"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := completeInput()
			tc.change(&in)
			got := Assess(in)
			if got.Version != Version || got.OwnerReady != tc.ready || tc.reason != "" && !slices.Contains(got.Reasons, tc.reason) {
				t.Fatalf("readiness %+v", got)
			}
			if got.AccountCount != len(in.Accounts) || got.InvestorClass != NonQualified || got.AccountType != Ordinary || !got.OneTaxPerson {
				t.Fatalf("declaration lost %+v", got)
			}
		})
	}
}
