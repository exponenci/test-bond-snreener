package observed

import (
	"errors"
	"math"
	"sort"

	"github.com/sigaziev/bond-screener/internal/ledger"
)

type accountState struct {
	result AccountResult
	lots   map[string][]Lot
}

func takeFIFO(lots []Lot, units int64) ([]Lot, []Lot, error) {
	if units <= 0 {
		return nil, nil, errors.New("invalid transfer quantity")
	}
	remaining := units
	var moved []Lot
	for i := range lots {
		if remaining == 0 {
			break
		}
		take := min(remaining, lots[i].Units)
		basis, err := prorate(lots[i].BasisKopecks, take, lots[i].Units)
		if err != nil {
			return nil, nil, err
		}
		part := lots[i]
		part.Units = take
		part.BasisKopecks = basis
		moved = append(moved, part)
		lots[i].Units -= take
		lots[i].BasisKopecks -= basis
		remaining -= take
	}
	if remaining != 0 {
		return nil, nil, errors.New("quantity exceeds known lots")
	}
	kept := make([]Lot, 0, len(lots))
	for _, lot := range lots {
		if lot.Units > 0 {
			kept = append(kept, lot)
		}
	}
	return kept, moved, nil
}

func sumBasis(lots []Lot) (int64, error) {
	var total int64
	for _, lot := range lots {
		var err error
		total, err = add(total, lot.BasisKopecks)
		if err != nil {
			return 0, err
		}
	}
	return total, nil
}

func project(in Input, accounts map[string]Account, chosen []selected) ([]AccountResult, error) {
	states := map[string]*accountState{}
	for id, a := range accounts {
		s := &accountState{result: AccountResult{Ref: id, CashKopecks: a.Opening.CashKopecks}, lots: map[string][]Lot{}}
		for _, lot := range a.Opening.Lots {
			s.lots[lot.InstrumentRef] = append(s.lots[lot.InstrumentRef], lot)
		}
		for instrument := range s.lots {
			sort.SliceStable(s.lots[instrument], func(i, j int) bool {
				a, b := s.lots[instrument][i], s.lots[instrument][j]
				if !a.AcquiredAt.Equal(b.AcquiredAt) {
					return a.AcquiredAt.Before(b.AcquiredAt)
				}
				return a.EventRef < b.EventRef
			})
		}
		states[id] = s
	}
	transfers := map[string][]selected{}
	for _, e := range chosen {
		if e.row.Kind == string(SecurityIn) || e.row.Kind == string(SecurityOut) {
			transfers[e.row.TransferRef] = append(transfers[e.row.TransferRef], e)
		}
	}
	processed := map[string]bool{}
	for _, e := range chosen {
		row := e.row
		if !row.EffectiveAt.After(accounts[row.AccountRef].Opening.At) {
			return nil, errors.New("operation precedes opening")
		}
		if row.EffectiveAt.After(accounts[row.AccountRef].Snapshot.At) {
			return nil, errors.New("operation after broker snapshot")
		}
		if row.Kind == string(SecurityIn) || row.Kind == string(SecurityOut) {
			if processed[row.TransferRef] {
				continue
			}
			pair := transfers[row.TransferRef]
			if len(pair) != 2 {
				return nil, errors.New("unpaired security transfer")
			}
			out, inbound := pair[0].row, pair[1].row
			if out.Kind == string(SecurityIn) {
				out, inbound = inbound, out
			}
			if !out.EffectiveAt.After(accounts[inbound.AccountRef].Opening.At) {
				return nil, errors.New("transfer precedes destination opening")
			}
			if out.EffectiveAt.After(accounts[inbound.AccountRef].Snapshot.At) {
				return nil, errors.New("transfer after destination snapshot")
			}
			from, to := states[out.AccountRef], states[inbound.AccountRef]
			kept, moved, err := takeFIFO(from.lots[out.InstrumentRef], out.Units)
			if err != nil {
				return nil, err
			}
			for _, lot := range moved {
				if lot.PrincipalPerUnitKopecks != out.PrincipalPerUnitKopecks {
					return nil, errors.New("transfer principal differs from carried lots")
				}
			}
			from.lots[out.InstrumentRef] = kept
			to.lots[out.InstrumentRef] = append(to.lots[out.InstrumentRef], moved...)
			sort.SliceStable(to.lots[out.InstrumentRef], func(i, j int) bool {
				a, b := to.lots[out.InstrumentRef][i], to.lots[out.InstrumentRef][j]
				if !a.AcquiredAt.Equal(b.AcquiredAt) {
					return a.AcquiredAt.Before(b.AcquiredAt)
				}
				return a.EventRef < b.EventRef
			})
			processed[row.TransferRef] = true
			continue
		}
		s := states[row.AccountRef]
		var err error
		s.result.CashKopecks, err = add(s.result.CashKopecks, row.CashKopecks)
		if err != nil {
			return nil, err
		}
		if s.result.CashKopecks < 0 {
			return nil, errors.New("negative settled cash")
		}
		switch row.Kind {
		case string(ledger.Buy):
			if row.CashKopecks == math.MinInt64 {
				return nil, errors.New("purchase overflow")
			}
			s.lots[row.InstrumentRef] = append(s.lots[row.InstrumentRef], Lot{EventRef: e.id, InstrumentRef: row.InstrumentRef, AcquiredAt: row.EffectiveAt, Units: row.Units, BasisKopecks: -row.CashKopecks, BasisKnown: true, PrincipalPerUnitKopecks: row.PrincipalPerUnitKopecks})
		case string(ledger.Sell):
			var moved []Lot
			s.lots[row.InstrumentRef], moved, err = takeFIFO(s.lots[row.InstrumentRef], row.Units)
			if err != nil {
				return nil, err
			}
			basis, err := sumBasis(moved)
			if err != nil {
				return nil, err
			}
			gain, err := add(row.CashKopecks, -basis)
			if err != nil {
				return nil, err
			}
			s.result.RealizedGrossKopecks, err = add(s.result.RealizedGrossKopecks, gain)
		case string(ledger.Coupon):
			s.result.CouponsKopecks, err = add(s.result.CouponsKopecks, row.CashKopecks)
		case string(ledger.Amortize):
			lots := s.lots[row.InstrumentRef]
			if len(lots) == 0 {
				return nil, errors.New("amortization lacks lots")
			}
			var expected int64
			for _, lot := range lots {
				if lot.PrincipalPerUnitKopecks < row.PrincipalPerUnitKopecks {
					return nil, errors.New("amortization exceeds principal")
				}
				component, e := multiply(lot.Units, row.PrincipalPerUnitKopecks)
				if e != nil {
					return nil, e
				}
				expected, e = add(expected, component)
				if e != nil {
					return nil, e
				}
			}
			if expected != row.CashKopecks {
				return nil, errors.New("amortization cash mismatch")
			}
			for i := range lots {
				basis, e := prorate(lots[i].BasisKopecks, row.PrincipalPerUnitKopecks, lots[i].PrincipalPerUnitKopecks)
				if e != nil {
					return nil, e
				}
				lots[i].BasisKopecks -= basis
				lots[i].PrincipalPerUnitKopecks -= row.PrincipalPerUnitKopecks
				proceeds, e := multiply(row.PrincipalPerUnitKopecks, lots[i].Units)
				if e != nil {
					return nil, e
				}
				gain, e := add(proceeds, -basis)
				if e != nil {
					return nil, e
				}
				s.result.RealizedGrossKopecks, e = add(s.result.RealizedGrossKopecks, gain)
				if e != nil {
					return nil, e
				}
			}
			s.lots[row.InstrumentRef] = lots
			s.result.AmortizationKopecks, err = add(s.result.AmortizationKopecks, row.CashKopecks)
		case string(ledger.Fee):
			if row.CashKopecks == math.MinInt64 {
				return nil, errors.New("fee overflow")
			}
			s.result.FeesKopecks, err = add(s.result.FeesKopecks, -row.CashKopecks)
		case string(ledger.Tax):
			if row.CashKopecks == math.MinInt64 {
				return nil, errors.New("tax overflow")
			}
			s.result.TaxesKopecks, err = add(s.result.TaxesKopecks, -row.CashKopecks)
		case string(ledger.Deposit), string(ledger.Withdrawal):
			s.result.ExternalFlowKopecks, err = add(s.result.ExternalFlowKopecks, row.CashKopecks)
		case string(ledger.TransferIn), string(ledger.TransferOut):
			s.result.InternalFlowKopecks, err = add(s.result.InternalFlowKopecks, row.CashKopecks)
		default:
			return nil, errors.New("unsupported operation")
		}
		if err != nil {
			return nil, err
		}
	}
	out := make([]AccountResult, 0, len(states))
	for id, s := range states {
		snapshot := accounts[id].Snapshot
		if snapshot.CashKopecks != s.result.CashKopecks {
			return nil, errors.New("broker cash mismatch")
		}
		actual := map[string]int64{}
		for instrument, lots := range s.lots {
			for _, lot := range lots {
				var err error
				actual[instrument], err = add(actual[instrument], lot.Units)
				if err != nil {
					return nil, err
				}
			}
			s.result.Lots = append(s.result.Lots, lots...)
		}
		sort.SliceStable(s.result.Lots, func(i, j int) bool {
			a, b := s.result.Lots[i], s.result.Lots[j]
			if a.InstrumentRef != b.InstrumentRef {
				return a.InstrumentRef < b.InstrumentRef
			}
			if !a.AcquiredAt.Equal(b.AcquiredAt) {
				return a.AcquiredAt.Before(b.AcquiredAt)
			}
			return a.EventRef < b.EventRef
		})
		seen := map[string]bool{}
		for _, p := range snapshot.Positions {
			if p.InstrumentRef == "" || seen[p.InstrumentRef] || p.Units < 0 || p.BlockedUnits != 0 || actual[p.InstrumentRef] != p.Units {
				return nil, errors.New("broker position mismatch")
			}
			seen[p.InstrumentRef] = true
		}
		for instrument, units := range actual {
			if units != 0 && !seen[instrument] {
				return nil, errors.New("broker position absent")
			}
		}
		out = append(out, s.result)
	}
	return out, nil
}
