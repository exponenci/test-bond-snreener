// Package ownerprofile separates owner-declared scope from verified account evidence.
package ownerprofile

import (
	"slices"
)

const Version = "owner-profile-v1"

const (
	NonQualified = "NON_QUALIFIED"
	Ordinary     = "ORDINARY"
)

type Account struct {
	Ref                   string
	Type                  string
	SameTaxPersonVerified bool
	HistoryComplete       bool
	OpeningBasisVerified  bool
}

type Input struct {
	InvestorClass       string
	AccountType         string
	OneTaxPerson        bool
	RosterVerified      bool
	ExpectedAccountRefs []string
	Accounts            []Account
	Synthetic           bool
}

type Result struct {
	Version       string   `json:"version"`
	InvestorClass string   `json:"investor_class"`
	AccountType   string   `json:"account_type"`
	OneTaxPerson  bool     `json:"one_tax_person"`
	AccountCount  int      `json:"account_count"`
	Synthetic     bool     `json:"synthetic"`
	OwnerReady    bool     `json:"owner_ready"`
	Reasons       []string `json:"reasons"`
}

// Assess does not treat an owner's scope declaration as broker or history verification.
func Assess(in Input) Result {
	r := Result{Version: Version, InvestorClass: in.InvestorClass, AccountType: in.AccountType, OneTaxPerson: in.OneTaxPerson, AccountCount: len(in.Accounts), Synthetic: in.Synthetic, Reasons: []string{}}
	add := func(code string) {
		if !slices.Contains(r.Reasons, code) {
			r.Reasons = append(r.Reasons, code)
		}
	}
	if in.InvestorClass != NonQualified || in.AccountType != Ordinary || !in.OneTaxPerson {
		add("OWNER_SCOPE_UNCONFIRMED")
	}
	if !in.RosterVerified || len(in.ExpectedAccountRefs) == 0 || len(in.Accounts) == 0 {
		add("ACCOUNT_ROSTER_UNVERIFIED")
	}
	seen := make(map[string]bool, len(in.Accounts))
	for _, a := range in.Accounts {
		if a.Ref == "" || seen[a.Ref] {
			add("ACCOUNT_ROSTER_CONFLICT")
		}
		seen[a.Ref] = true
		if a.Type != Ordinary {
			add("ACCOUNT_TYPE_UNVERIFIED_OR_OUT_OF_SCOPE")
		}
		if !a.SameTaxPersonVerified {
			add("ACCOUNT_TAX_PERSON_UNVERIFIED")
		}
		if !a.HistoryComplete {
			add("ACCOUNT_HISTORY_INCOMPLETE")
		}
		if !a.OpeningBasisVerified {
			add("OPENING_BASIS_UNVERIFIED")
		}
	}
	if in.RosterVerified {
		expected := make(map[string]bool, len(in.ExpectedAccountRefs))
		for _, ref := range in.ExpectedAccountRefs {
			if ref == "" || expected[ref] {
				add("ACCOUNT_ROSTER_CONFLICT")
			}
			expected[ref] = true
		}
		if len(expected) != len(seen) {
			add("ACCOUNT_ROSTER_CONFLICT")
		}
		for ref := range expected {
			if !seen[ref] {
				add("ACCOUNT_ROSTER_CONFLICT")
			}
		}
	}
	if in.Synthetic {
		add("SYNTHETIC_OWNER_EVIDENCE")
	}
	slices.Sort(r.Reasons)
	r.OwnerReady = len(r.Reasons) == 0
	return r
}
