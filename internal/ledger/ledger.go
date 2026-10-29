// Package ledger reconstructs a RUB portfolio from dated, sourced operations.
package ledger

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"sort"
	"time"
)

type Kind string

const (
	Buy         Kind = "BUY"
	Sell        Kind = "SELL"
	Coupon      Kind = "COUPON"
	Amortize    Kind = "AMORTIZATION"
	Fee         Kind = "FEE"
	Tax         Kind = "TAX"
	Deposit     Kind = "DEPOSIT"
	Withdrawal  Kind = "WITHDRAWAL"
	TransferIn  Kind = "TRANSFER_IN"
	TransferOut Kind = "TRANSFER_OUT"
)

type IncidentCode string

const (
	MissingOpening       IncidentCode = "MISSING_OPENING_HISTORY"
	MissingSnapshot      IncidentCode = "MISSING_BROKER_SNAPSHOT"
	MissingPending       IncidentCode = "MISSING_PENDING_ORDERS"
	CashMismatch         IncidentCode = "CASH_MISMATCH"
	PositionMismatch     IncidentCode = "POSITION_MISMATCH"
	BlockedMismatch      IncidentCode = "BLOCKED_MISMATCH"
	UnpairedTransfer     IncidentCode = "UNPAIRED_TRANSFER"
	ConflictingOperation IncidentCode = "CONFLICTING_OPERATION"
	InvalidOperation     IncidentCode = "INVALID_OPERATION"
	UnknownCostBasis     IncidentCode = "UNKNOWN_COST_BASIS"
	UnsupportedCurrency  IncidentCode = "UNSUPPORTED_CURRENCY"
)

type Incident struct {
	Code          IncidentCode `json:"code"`
	AccountRef    string       `json:"account_ref,omitempty"`
	InstrumentRef string       `json:"instrument_ref,omitempty"`
	EventRef      string       `json:"event_ref,omitempty"`
	Expected      *int64       `json:"expected_kopecks,omitempty"`
	Observed      *int64       `json:"observed_kopecks,omitempty"`
	Detail        string       `json:"detail,omitempty"`
}

// Lot basis includes purchase consideration; separately posted fees remain expenses.
type Lot struct {
	AcquiredAt              time.Time `json:"acquired_at"`
	EventRef                string    `json:"event_ref"`
	InstrumentRef           string    `json:"instrument_ref"`
	Units                   int64     `json:"units"`
	BasisKopecks            int64     `json:"basis_kopecks"`
	PrincipalPerUnitKopecks int64     `json:"principal_per_unit_kopecks,omitempty"`
}

type Opening struct {
	At          time.Time `json:"at"`
	RetrievedAt time.Time `json:"retrieved_at"`
	CashKopecks int64     `json:"cash_kopecks"`
	Lots        []Lot     `json:"lots,omitempty"`
	Source      string    `json:"source"`
	RawSHA256   string    `json:"raw_sha256,omitempty"`
	Complete    bool      `json:"complete"` // Source asserts all earlier operations are reflected.
}

type BrokerPosition struct {
	InstrumentRef string `json:"instrument_ref"`
	Units         int64  `json:"units"`
	BlockedUnits  int64  `json:"blocked_units"`
}

type PendingOrder struct {
	OrderRef      string `json:"order_ref"`
	InstrumentRef string `json:"instrument_ref"`
	Side          Kind   `json:"side"`
	Remaining     int64  `json:"remaining_units"`
}

type AccountInput struct {
	Ref             string           `json:"ref"`
	Opening         *Opening         `json:"opening,omitempty"`
	BrokerCash      *int64           `json:"broker_cash_kopecks,omitempty"`
	BrokerPositions []BrokerPosition `json:"broker_positions"` // nil means not retrieved.
	PendingOrders   []PendingOrder   `json:"pending_orders"`   // nil means not retrieved.
	SnapshotSource  string           `json:"snapshot_source"`
}

type Operation struct {
	AccountRef              string    `json:"account_ref"`
	EventRef                string    `json:"event_ref"`
	Version                 int       `json:"version"`
	Supersedes              string    `json:"supersedes,omitempty"`
	Kind                    Kind      `json:"kind"`
	InstrumentRef           string    `json:"instrument_ref,omitempty"`
	Units                   int64     `json:"units,omitempty"` // Positive for buys and sells.
	CashKopecks             int64     `json:"cash_kopecks"`    // Signed actual cash movement.
	PrincipalPerUnitKopecks int64     `json:"principal_per_unit_kopecks,omitempty"`
	Currency                string    `json:"currency"`
	EffectiveAt             time.Time `json:"effective_at"`
	PublishedAt             time.Time `json:"published_at"`
	RetrievedAt             time.Time `json:"retrieved_at"`
	Source                  string    `json:"source"`
	RawSHA256               string    `json:"raw_sha256,omitempty"`
	TransferRef             string    `json:"transfer_ref,omitempty"`
}

type Input struct {
	AsOf       time.Time      `json:"as_of"`
	Accounts   []AccountInput `json:"accounts"`
	Operations []Operation    `json:"operations"`
}

type Position struct {
	InstrumentRef      string `json:"instrument_ref"`
	Units              *int64 `json:"units"`
	BlockedUnits       *int64 `json:"blocked_units"`
	AvailableUnits     *int64 `json:"available_units"`
	CostBasisKopecks   *int64 `json:"cost_basis_kopecks"`
	BrokerUnits        *int64 `json:"broker_units,omitempty"`
	BrokerBlockedUnits *int64 `json:"broker_blocked_units,omitempty"`
	Lots               []Lot  `json:"lots"`
}

type AccountReport struct {
	Ref                  string         `json:"ref"`
	HistoryComplete      bool           `json:"history_complete"`
	SnapshotComplete     bool           `json:"snapshot_complete"`
	PendingComplete      bool           `json:"pending_complete"`
	CashKopecks          *int64         `json:"cash_kopecks,omitempty"`
	BrokerCashKopecks    *int64         `json:"broker_cash_kopecks,omitempty"`
	Positions            []Position     `json:"positions"`
	RealizedGrossKopecks int64          `json:"realized_gross_kopecks"`
	CouponsKopecks       int64          `json:"coupons_kopecks"`
	AmortizationKopecks  int64          `json:"amortization_kopecks"`
	FeesKopecks          int64          `json:"fees_kopecks"`
	TaxesKopecks         int64          `json:"taxes_kopecks"` // Net withheld; negative means a net refund.
	ExternalFlowKopecks  int64          `json:"external_flow_kopecks"`
	InternalFlowKopecks  int64          `json:"internal_flow_kopecks"`
	PendingOrders        []PendingOrder `json:"pending_orders"`
	Incidents            []Incident     `json:"incidents"`
	Reconciled           bool           `json:"reconciled"`
}

type Consolidated struct {
	HistoryComplete      bool       `json:"history_complete"`
	CashKopecks          *int64     `json:"cash_kopecks,omitempty"`
	BrokerCashKopecks    *int64     `json:"broker_cash_kopecks,omitempty"`
	Positions            []Position `json:"positions"`
	RealizedGrossKopecks int64      `json:"realized_gross_kopecks"`
	CouponsKopecks       int64      `json:"coupons_kopecks"`
	AmortizationKopecks  int64      `json:"amortization_kopecks"`
	FeesKopecks          int64      `json:"fees_kopecks"`
	TaxesKopecks         int64      `json:"taxes_kopecks"` // Net withheld across accounts.
	ExternalFlowKopecks  int64      `json:"external_flow_kopecks"`
}

type Report struct {
	AsOf           time.Time       `json:"as_of"`
	Accounts       []AccountReport `json:"accounts"`
	Consolidated   Consolidated    `json:"consolidated"`
	Incidents      []Incident      `json:"incidents"`
	Reconciled     bool            `json:"reconciled"`
	OperationCount int             `json:"operation_count"`
}

func ptr(n int64) *int64 { return &n }

func add(a, b int64) (int64, error) {
	if b > 0 && a > math.MaxInt64-b || b < 0 && a < math.MinInt64-b {
		return 0, errors.New("kopeck arithmetic overflow")
	}
	return a + b, nil
}

func prorate(total, part, whole int64) (int64, error) {
	if whole <= 0 || part < 0 || part > whole {
		return 0, errors.New("invalid lot allocation")
	}
	n := new(big.Int).Mul(big.NewInt(total), big.NewInt(part))
	n.Quo(n, big.NewInt(whole))
	if !n.IsInt64() {
		return 0, errors.New("lot allocation overflow")
	}
	return n.Int64(), nil
}

func multiply(a, b int64) (int64, error) {
	n := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	if !n.IsInt64() {
		return 0, errors.New("kopeck arithmetic overflow")
	}
	return n.Int64(), nil
}

func opIdentity(op Operation) string { return op.AccountRef + "\x00" + op.EventRef }

func sameOperation(a, b Operation) bool {
	// Retrieval may repeat an identical provider event in later pages.
	a.RetrievedAt, b.RetrievedAt = time.Time{}, time.Time{}
	return reflect.DeepEqual(a, b)
}

func prepare(in Input) ([]Operation, []Incident, error) {
	if in.AsOf.IsZero() || len(in.Accounts) == 0 {
		return nil, nil, errors.New("as-of time and accounts required")
	}
	accounts := map[string]bool{}
	for _, a := range in.Accounts {
		if a.Ref == "" || accounts[a.Ref] {
			return nil, nil, errors.New("duplicate or empty account reference")
		}
		accounts[a.Ref] = true
	}
	byVersion := map[string]Operation{}
	conflicted := map[string]bool{}
	conflictedIdentity := map[string]bool{}
	var incidents []Incident
	for _, op := range in.Operations {
		if !accounts[op.AccountRef] {
			return nil, nil, fmt.Errorf("operation belongs to unknown account")
		}
		if op.PublishedAt.IsZero() || op.EffectiveAt.IsZero() || op.RetrievedAt.IsZero() || op.PublishedAt.After(op.RetrievedAt) || op.EventRef == "" || op.Version < 1 {
			incidents = append(incidents, Incident{Code: InvalidOperation, AccountRef: op.AccountRef, EventRef: op.EventRef, Detail: "missing identity or temporal provenance"})
			continue
		}
		if op.PublishedAt.After(in.AsOf) || op.EffectiveAt.After(in.AsOf) || op.RetrievedAt.After(in.AsOf) {
			continue
		}
		key := opIdentity(op) + fmt.Sprintf("\x00%d", op.Version)
		if prior, ok := byVersion[key]; ok {
			if !sameOperation(prior, op) {
				conflicted[key] = true
				conflictedIdentity[opIdentity(op)] = true
				incidents = append(incidents, Incident{Code: ConflictingOperation, AccountRef: op.AccountRef, EventRef: op.EventRef, Detail: "same event version has different contents"})
			}
			continue
		}
		byVersion[key] = op
	}
	latest := map[string]Operation{}
	for key, op := range byVersion {
		if conflicted[key] || conflictedIdentity[opIdentity(op)] {
			continue
		}
		key := opIdentity(op)
		if old, ok := latest[key]; !ok || old.Version < op.Version {
			latest[key] = op
		}
	}
	superseded := map[string]bool{}
	for _, op := range latest {
		if op.Supersedes == "" {
			continue
		}
		key := op.AccountRef + "\x00" + op.Supersedes
		if key == opIdentity(op) {
			continue
		}
		if _, ok := latest[key]; !ok {
			incidents = append(incidents, Incident{Code: ConflictingOperation, AccountRef: op.AccountRef, EventRef: op.EventRef, Detail: "correction target absent"})
			continue
		}
		superseded[key] = true
	}
	for key := range superseded {
		delete(latest, key)
	}
	operations := make([]Operation, 0, len(latest))
	for _, op := range latest {
		operations = append(operations, op)
	}
	sort.Slice(operations, func(i, j int) bool {
		a, b := operations[i], operations[j]
		if !a.EffectiveAt.Equal(b.EffectiveAt) {
			return a.EffectiveAt.Before(b.EffectiveAt)
		}
		if a.AccountRef != b.AccountRef {
			return a.AccountRef < b.AccountRef
		}
		return a.EventRef < b.EventRef
	})
	return operations, incidents, nil
}

func (r *AccountReport) incident(i Incident) { r.Incidents = append(r.Incidents, i) }

func consume(lots []Lot, units int64) ([]Lot, int64, error) {
	if units <= 0 {
		return nil, 0, errors.New("sale units must be positive")
	}
	remaining, basis := units, int64(0)
	for i := range lots {
		if remaining == 0 {
			break
		}
		take := min(remaining, lots[i].Units)
		allocated, err := prorate(lots[i].BasisKopecks, take, lots[i].Units)
		if err != nil {
			return nil, 0, err
		}
		basis, err = add(basis, allocated)
		if err != nil {
			return nil, 0, err
		}
		lots[i].Units -= take
		lots[i].BasisKopecks -= allocated
		remaining -= take
	}
	if remaining != 0 {
		return nil, 0, errors.New("sale exceeds known lots")
	}
	out := make([]Lot, 0, len(lots))
	for _, l := range lots {
		if l.Units > 0 {
			out = append(out, l)
		}
	}
	return out, basis, nil
}

func validOperation(op Operation) bool {
	if op.Currency != "RUB" || op.Source == "" {
		return false
	}
	switch op.Kind {
	case Buy:
		return op.InstrumentRef != "" && op.Units > 0 && op.CashKopecks < 0 && op.PrincipalPerUnitKopecks >= 0
	case Sell:
		return op.InstrumentRef != "" && op.Units > 0 && op.CashKopecks > 0
	case Coupon:
		return op.InstrumentRef != "" && op.CashKopecks > 0
	case Amortize:
		return op.InstrumentRef != "" && op.CashKopecks > 0 && op.PrincipalPerUnitKopecks > 0
	case Fee:
		return op.CashKopecks < 0
	case Tax:
		return op.CashKopecks != 0
	case Deposit, TransferIn:
		return op.CashKopecks > 0
	case Withdrawal, TransferOut:
		return op.CashKopecks < 0
	}
	return false
}

// Build is deterministic for a fixed input and never guesses missing opening balances.
func Build(in Input) (Report, error) {
	operations, issues, err := prepare(in)
	if err != nil {
		return Report{}, err
	}
	report := Report{AsOf: in.AsOf.UTC(), OperationCount: len(operations)}
	byAccount := map[string][]Operation{}
	transfers := map[string][]Operation{}
	for _, op := range operations {
		byAccount[op.AccountRef] = append(byAccount[op.AccountRef], op)
		if op.Kind == TransferIn || op.Kind == TransferOut {
			transfers[op.TransferRef] = append(transfers[op.TransferRef], op)
		}
	}
	for _, a := range in.Accounts {
		r := AccountReport{Ref: a.Ref, BrokerCashKopecks: a.BrokerCash, PendingOrders: a.PendingOrders}
		lots := map[string][]Lot{}
		var cash int64
		openingValid := a.Opening != nil && a.Opening.Complete && a.Opening.Source != "" &&
			!a.Opening.At.IsZero() && !a.Opening.RetrievedAt.IsZero() &&
			!a.Opening.At.After(a.Opening.RetrievedAt) && !a.Opening.RetrievedAt.After(in.AsOf)
		knownCash := openingValid
		r.HistoryComplete = knownCash
		if openingValid {
			cash = a.Opening.CashKopecks
			for _, lot := range a.Opening.Lots {
				if lot.InstrumentRef == "" || lot.Units <= 0 || lot.BasisKopecks < 0 || lot.EventRef == "" || lot.AcquiredAt.After(a.Opening.At) {
					return Report{}, errors.New("invalid opening lot")
				}
				lots[lot.InstrumentRef] = append(lots[lot.InstrumentRef], lot)
			}
		} else {
			r.incident(Incident{Code: MissingOpening, AccountRef: a.Ref, Detail: "complete sourced opening balance and lots required"})
		}
		for _, issue := range issues {
			if issue.AccountRef == a.Ref && (issue.Code == InvalidOperation || issue.Code == ConflictingOperation) {
				knownCash = false
				r.HistoryComplete = false
			}
		}
		for _, op := range byAccount[a.Ref] {
			if openingValid && !op.EffectiveAt.After(a.Opening.At) {
				continue
			}
			if !validOperation(op) {
				knownCash = false
				r.HistoryComplete = false
				code := InvalidOperation
				if op.Currency != "RUB" {
					code = UnsupportedCurrency
				}
				r.incident(Incident{Code: code, AccountRef: a.Ref, EventRef: op.EventRef, Detail: "invalid or unsupported cash movement"})
				continue
			}
			if knownCash {
				cash, err = add(cash, op.CashKopecks)
				if err != nil {
					return Report{}, err
				}
			}
			switch op.Kind {
			case Buy:
				if op.CashKopecks == math.MinInt64 {
					return Report{}, errors.New("purchase overflow")
				}
				lots[op.InstrumentRef] = append(lots[op.InstrumentRef], Lot{AcquiredAt: op.EffectiveAt.UTC(), EventRef: op.EventRef, InstrumentRef: op.InstrumentRef, Units: op.Units, BasisKopecks: -op.CashKopecks, PrincipalPerUnitKopecks: op.PrincipalPerUnitKopecks})
			case Sell:
				var basis int64
				lots[op.InstrumentRef], basis, err = consume(lots[op.InstrumentRef], op.Units)
				if err != nil {
					r.HistoryComplete = false
					r.incident(Incident{Code: UnknownCostBasis, AccountRef: a.Ref, InstrumentRef: op.InstrumentRef, EventRef: op.EventRef, Detail: err.Error()})
					continue
				}
				gain, e := add(op.CashKopecks, -basis)
				if e != nil {
					return Report{}, e
				}
				r.RealizedGrossKopecks, err = add(r.RealizedGrossKopecks, gain)
			case Coupon:
				r.CouponsKopecks, err = add(r.CouponsKopecks, op.CashKopecks)
			case Amortize:
				r.AmortizationKopecks, err = add(r.AmortizationKopecks, op.CashKopecks)
				if err == nil {
					err = applyAmortization(lots[op.InstrumentRef], op.PrincipalPerUnitKopecks, op.CashKopecks, &r)
					if len(r.Incidents) > 0 {
						r.HistoryComplete = false
					}
				}
			case Fee:
				if op.CashKopecks == math.MinInt64 {
					return Report{}, errors.New("fee overflow")
				}
				r.FeesKopecks, err = add(r.FeesKopecks, -op.CashKopecks)
			case Tax:
				if op.CashKopecks == math.MinInt64 {
					return Report{}, errors.New("tax overflow")
				}
				r.TaxesKopecks, err = add(r.TaxesKopecks, -op.CashKopecks)
			case Deposit, Withdrawal:
				r.ExternalFlowKopecks, err = add(r.ExternalFlowKopecks, op.CashKopecks)
			case TransferIn, TransferOut:
				r.InternalFlowKopecks, err = add(r.InternalFlowKopecks, op.CashKopecks)
			}
			if err != nil {
				return Report{}, err
			}
		}
		if knownCash {
			r.CashKopecks = ptr(cash)
		}
		r.SnapshotComplete = a.BrokerCash != nil && a.BrokerPositions != nil && a.SnapshotSource != ""
		if !r.SnapshotComplete {
			r.incident(Incident{Code: MissingSnapshot, AccountRef: a.Ref, Detail: "cash and position snapshot with source required"})
		} else if r.CashKopecks != nil && *r.CashKopecks != *a.BrokerCash {
			r.incident(Incident{Code: CashMismatch, AccountRef: a.Ref, Expected: ptr(*r.CashKopecks), Observed: ptr(*a.BrokerCash)})
		}
		r.PendingComplete = a.PendingOrders != nil
		if !r.PendingComplete {
			r.incident(Incident{Code: MissingPending, AccountRef: a.Ref})
		}
		positions, pIssues, err := reconcilePositions(a, lots, r.HistoryComplete)
		if err != nil {
			return Report{}, err
		}
		r.Positions = positions
		r.Incidents = append(r.Incidents, pIssues...)
		report.Accounts = append(report.Accounts, r)
	}
	for ref, ops := range transfers {
		if ref != "" && len(ops) == 2 && ops[0].AccountRef != ops[1].AccountRef && ops[0].Currency == ops[1].Currency && ops[0].CashKopecks == -ops[1].CashKopecks && ops[0].Kind != ops[1].Kind {
			continue
		}
		for _, op := range ops {
			issues = append(issues, Incident{Code: UnpairedTransfer, AccountRef: op.AccountRef, EventRef: op.EventRef, Detail: "owned-account transfer pair absent or unequal"})
		}
	}
	for _, i := range issues {
		for j := range report.Accounts {
			if report.Accounts[j].Ref == i.AccountRef {
				report.Accounts[j].incident(i)
			}
		}
	}
	for i := range report.Accounts {
		report.Accounts[i].Reconciled = len(report.Accounts[i].Incidents) == 0
		report.Incidents = append(report.Incidents, report.Accounts[i].Incidents...)
	}
	sort.Slice(report.Incidents, func(i, j int) bool {
		a, b := report.Incidents[i], report.Incidents[j]
		if a.AccountRef != b.AccountRef {
			return a.AccountRef < b.AccountRef
		}
		if a.InstrumentRef != b.InstrumentRef {
			return a.InstrumentRef < b.InstrumentRef
		}
		if a.EventRef != b.EventRef {
			return a.EventRef < b.EventRef
		}
		if a.Code != b.Code {
			return a.Code < b.Code
		}
		return a.Detail < b.Detail
	})
	if err := consolidate(&report); err != nil {
		return Report{}, err
	}
	report.Reconciled = len(report.Incidents) == 0
	return report, nil
}

func applyAmortization(lots []Lot, principal, cash int64, r *AccountReport) error {
	if len(lots) == 0 {
		r.incident(Incident{Code: UnknownCostBasis, AccountRef: r.Ref, Detail: "amortization without known lots"})
		return nil
	}
	var expected int64
	for i := range lots {
		if lots[i].PrincipalPerUnitKopecks < principal {
			r.incident(Incident{Code: UnknownCostBasis, AccountRef: r.Ref, InstrumentRef: lots[i].InstrumentRef, Detail: "principal balance unavailable or below amortization"})
			return nil
		}
		component, err := multiply(principal, lots[i].Units)
		if err != nil {
			return err
		}
		expected, err = add(expected, component)
		if err != nil {
			return err
		}
	}
	if expected != cash {
		r.incident(Incident{Code: InvalidOperation, AccountRef: r.Ref, Detail: "amortization cash differs from principal times held units"})
		return nil
	}
	for i := range lots {
		basis, err := prorate(lots[i].BasisKopecks, principal, lots[i].PrincipalPerUnitKopecks)
		if err != nil {
			return err
		}
		lots[i].BasisKopecks -= basis
		lots[i].PrincipalPerUnitKopecks -= principal
		proceeds, err := multiply(principal, lots[i].Units)
		if err != nil {
			return err
		}
		r.RealizedGrossKopecks, err = add(r.RealizedGrossKopecks, proceeds-basis)
		if err != nil {
			return err
		}
	}
	return nil
}

func reconcilePositions(a AccountInput, lots map[string][]Lot, historyComplete bool) ([]Position, []Incident, error) {
	broker := map[string]BrokerPosition{}
	var incidents []Incident
	for _, p := range a.BrokerPositions {
		if p.InstrumentRef == "" || p.Units < 0 || p.BlockedUnits < 0 || p.BlockedUnits > p.Units || broker[p.InstrumentRef].InstrumentRef != "" {
			return nil, nil, errors.New("invalid broker position")
		}
		broker[p.InstrumentRef] = p
	}
	blocked := map[string]int64{}
	for _, p := range a.PendingOrders {
		if p.OrderRef == "" || p.InstrumentRef == "" || p.Remaining <= 0 || p.Side != Buy && p.Side != Sell {
			return nil, nil, errors.New("invalid pending order")
		}
		if p.Side == Sell {
			var err error
			blocked[p.InstrumentRef], err = add(blocked[p.InstrumentRef], p.Remaining)
			if err != nil {
				return nil, nil, err
			}
		}
	}
	keys := map[string]bool{}
	for k := range lots {
		keys[k] = true
	}
	for k := range broker {
		keys[k] = true
	}
	for k := range blocked {
		keys[k] = true
	}
	var positions []Position
	for k := range keys {
		p := Position{InstrumentRef: k}
		if historyComplete {
			p.Lots = lots[k]
			var units, basis int64
			for _, lot := range p.Lots {
				var err error
				units, err = add(units, lot.Units)
				if err != nil {
					return nil, nil, err
				}
				basis, err = add(basis, lot.BasisKopecks)
				if err != nil {
					return nil, nil, err
				}
			}
			p.Units, p.CostBasisKopecks = ptr(units), ptr(basis)
		}
		if a.PendingOrders != nil {
			p.BlockedUnits = ptr(blocked[k])
			if p.Units != nil {
				available, err := add(*p.Units, -blocked[k])
				if err != nil {
					return nil, nil, err
				}
				p.AvailableUnits = ptr(available)
				if available < 0 {
					incidents = append(incidents, Incident{Code: BlockedMismatch, AccountRef: a.Ref, InstrumentRef: k, Detail: "pending sell quantity exceeds holdings"})
				}
			}
		}
		if b, ok := broker[k]; ok {
			p.BrokerUnits, p.BrokerBlockedUnits = ptr(b.Units), ptr(b.BlockedUnits)
			if p.Units != nil && *p.Units != b.Units {
				incidents = append(incidents, Incident{Code: PositionMismatch, AccountRef: a.Ref, InstrumentRef: k, Expected: p.Units, Observed: ptr(b.Units)})
			}
			if p.BlockedUnits != nil && *p.BlockedUnits != b.BlockedUnits {
				incidents = append(incidents, Incident{Code: BlockedMismatch, AccountRef: a.Ref, InstrumentRef: k, Expected: p.BlockedUnits, Observed: ptr(b.BlockedUnits)})
			}
		} else if a.BrokerPositions != nil {
			p.BrokerUnits, p.BrokerBlockedUnits = ptr(0), ptr(0)
			if p.Units != nil && *p.Units != 0 {
				incidents = append(incidents, Incident{Code: PositionMismatch, AccountRef: a.Ref, InstrumentRef: k, Expected: p.Units, Observed: ptr(0)})
			}
		}
		positions = append(positions, p)
	}
	sort.Slice(positions, func(i, j int) bool { return positions[i].InstrumentRef < positions[j].InstrumentRef })
	return positions, incidents, nil
}

func sumOptional(dst **int64, src *int64) error {
	if src == nil {
		return nil
	}
	if *dst == nil {
		*dst = ptr(0)
	}
	n, err := add(**dst, *src)
	if err != nil {
		return err
	}
	*dst = ptr(n)
	return nil
}

func consolidate(report *Report) error {
	c := &report.Consolidated
	knownCash, knownBroker, knownPending := true, true, true
	c.HistoryComplete = true
	positions := map[string]*Position{}
	var cash, brokerCash int64
	for _, a := range report.Accounts {
		if !a.HistoryComplete {
			c.HistoryComplete = false
		}
		if !a.SnapshotComplete {
			knownBroker = false
		}
		if !a.PendingComplete {
			knownPending = false
		}
		if a.CashKopecks == nil {
			knownCash = false
		} else {
			var err error
			cash, err = add(cash, *a.CashKopecks)
			if err != nil {
				return err
			}
		}
		if a.BrokerCashKopecks == nil {
			knownBroker = false
		} else {
			var err error
			brokerCash, err = add(brokerCash, *a.BrokerCashKopecks)
			if err != nil {
				return err
			}
		}
		var err error
		c.RealizedGrossKopecks, err = add(c.RealizedGrossKopecks, a.RealizedGrossKopecks)
		if err != nil {
			return err
		}
		c.CouponsKopecks, err = add(c.CouponsKopecks, a.CouponsKopecks)
		if err != nil {
			return err
		}
		c.AmortizationKopecks, err = add(c.AmortizationKopecks, a.AmortizationKopecks)
		if err != nil {
			return err
		}
		c.FeesKopecks, err = add(c.FeesKopecks, a.FeesKopecks)
		if err != nil {
			return err
		}
		c.TaxesKopecks, err = add(c.TaxesKopecks, a.TaxesKopecks)
		if err != nil {
			return err
		}
		c.ExternalFlowKopecks, err = add(c.ExternalFlowKopecks, a.ExternalFlowKopecks)
		if err != nil {
			return err
		}
		for _, p := range a.Positions {
			q := positions[p.InstrumentRef]
			if q == nil {
				q = &Position{InstrumentRef: p.InstrumentRef}
				positions[p.InstrumentRef] = q
			}
			if err = sumOptional(&q.Units, p.Units); err != nil {
				return err
			}
			if err = sumOptional(&q.BlockedUnits, p.BlockedUnits); err != nil {
				return err
			}
			if err = sumOptional(&q.AvailableUnits, p.AvailableUnits); err != nil {
				return err
			}
			if err = sumOptional(&q.CostBasisKopecks, p.CostBasisKopecks); err != nil {
				return err
			}
			q.Lots = append(q.Lots, p.Lots...)
			if err = sumOptional(&q.BrokerUnits, p.BrokerUnits); err != nil {
				return err
			}
			if err = sumOptional(&q.BrokerBlockedUnits, p.BrokerBlockedUnits); err != nil {
				return err
			}
		}
	}
	if knownCash {
		c.CashKopecks = ptr(cash)
	}
	if knownBroker {
		c.BrokerCashKopecks = ptr(brokerCash)
	}
	for _, p := range positions {
		if !c.HistoryComplete {
			p.Units, p.CostBasisKopecks, p.AvailableUnits, p.Lots = nil, nil, nil, nil
		}
		if !knownPending {
			p.BlockedUnits, p.AvailableUnits = nil, nil
		}
		if !knownBroker {
			p.BrokerUnits, p.BrokerBlockedUnits = nil, nil
		}
		c.Positions = append(c.Positions, *p)
	}
	sort.Slice(c.Positions, func(i, j int) bool { return c.Positions[i].InstrumentRef < c.Positions[j].InstrumentRef })
	return nil
}
