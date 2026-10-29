package bridge

import (
	"fmt"
	"sort"
	"time"

	"github.com/sigaziev/bond-screener/internal/connectors/reference"
	"github.com/sigaziev/bond-screener/internal/connectors/tinvest"
)

// Build accepts already collected offline fixtures only. It does not call a provider.
func Build(accounts tinvest.Snapshot, bond tinvest.BondMarketSnapshot, listing reference.MOEXSnapshot, curve reference.CurveSeries) (Bundle, error) {
	if !accounts.IntegrityOK() || !bond.IntegrityOK() || !listing.IntegrityOK() || !curve.IntegrityOK() ||
		accounts.SchemaVersion != tinvest.SchemaVersion || bond.SchemaVersion != tinvest.BondMarketSchemaVersion || listing.SchemaVersion != reference.SchemaVersion || curve.SchemaVersion != reference.SchemaVersion ||
		accounts.Mode != "OFFLINE_LOOPBACK_CONTRACT_PROBE" || bond.Mode != "OFFLINE_LOOPBACK_BOND_MARKET_PROBE" || listing.Mode != "OFFLINE_MOEX_ISS_FIXTURE_PROBE" || curve.Mode != "OFFLINE_CBR_TABLE_TRANSCRIPTION" ||
		accounts.DecisionReady || bond.DecisionReady || listing.DecisionReady || curve.DecisionReady || accounts.AsOf.IsZero() || !accounts.AsOf.Equal(bond.AsOf) || !accounts.AsOf.Equal(listing.AsOf) || len(accounts.Accounts) != 2 || len(curve.Observations) != 1 || bond.SelectedUID == "" || bond.SelectedUID != bond.Bond.UID {
		return Bundle{}, ErrUnsafe
	}
	w := builder{asOf: accounts.AsOf.UTC(), gaps: map[string]bool{}}
	for _, gap := range []string{"SYNTHETIC_ONLY", "PUBLICATION_TIME_UNKNOWN", "RETRIEVAL_ONLY_NOT_HISTORICAL_BACKTEST", "RECONCILIATION_UNPROVEN", "NO_OPENING_HISTORY", "NO_STABLE_OPERATION_CORRECTION_ID", "NO_VERIFIED_PRINCIPAL_AND_COUPON_HISTORY", "NO_OWNER_ELIGIBILITY_OR_SOURCE_RIGHTS", "NO_ATOMIC_MULTI_ACCOUNT_SNAPSHOT"} {
		w.gap(gap)
	}
	for _, gap := range accounts.Gaps {
		w.gap(gap)
	}
	for _, gap := range bond.Gaps {
		w.gap(gap)
	}
	for _, gap := range listing.Gaps {
		w.gap(gap)
	}
	for _, gap := range curve.Gaps {
		w.gap(gap)
	}
	states := append([]tinvest.AccountState(nil), accounts.Accounts...)
	sort.Slice(states, func(i, j int) bool { return states[i].Account.ID < states[j].Account.ID })
	scopes := make(map[string]string, 2)
	for i, state := range states {
		if state.Account.ID == "" || state.Account.Type != "ACCOUNT_TYPE_TINKOFF" || state.Account.Status != "ACCOUNT_STATUS_OPEN" || (state.Account.AccessLevel != "ACCOUNT_ACCESS_LEVEL_READ_ONLY" && state.Account.AccessLevel != "ACCOUNT_ACCESS_LEVEL_FULL_ACCESS") {
			return Bundle{}, ErrUnsafe
		}
		if _, exists := scopes[state.Account.ID]; exists {
			return Bundle{}, ErrUnsafe
		}
		scopes[state.Account.ID] = fmt.Sprintf("account-%d", i+1)
	}
	for _, page := range accounts.RawPages {
		scope := scopes[page.AccountID]
		if page.AccountID != "" && scope == "" {
			return Bundle{}, ErrUnsafe
		}
		if err := w.rawPage("TINVEST", page.Method, scope, page.RequestSHA256, page.ResponseSHA256, page.RetrievedAt, page.RawCopy()); err != nil {
			return Bundle{}, err
		}
	}
	for _, page := range bond.RawPages {
		if page.AccountID != "" {
			return Bundle{}, ErrUnsafe
		}
		if err := w.rawPage("TINVEST", page.Method, "", page.RequestSHA256, page.ResponseSHA256, page.RetrievedAt, page.RawCopy()); err != nil {
			return Bundle{}, err
		}
	}
	for _, page := range listing.RawPages {
		if err := w.rawPage("MOEX", page.Source, "", page.RequestSHA256, page.ResponseSHA256, page.RetrievedAt, page.RawCopy()); err != nil {
			return Bundle{}, err
		}
	}
	for _, row := range curve.Observations {
		if row.PublicationTimeKnown || row.SourceKind != "SYNTHETIC_MANUAL_TABLE_TRANSCRIPTION_NOT_CBR_RESPONSE" {
			return Bundle{}, ErrUnsafe
		}
		marketDate, err := time.Parse("2006-01-02", row.EffectiveMarketDate)
		if err != nil || marketDate.After(time.Date(w.asOf.Year(), w.asOf.Month(), w.asOf.Day(), 0, 0, 0, 0, time.UTC)) {
			return Bundle{}, ErrUnsafe
		}
		if err := w.rawPage("CBR", row.SourceKind, "", hash([]byte("manual-transcription")), row.SourceExcerptSHA256, row.RetrievedAt, row.RawCopy()); err != nil {
			return Bundle{}, err
		}
	}
	if err := w.accounts(states, scopes, accounts.AccountsLineage, bond.Bond.UID, bond.Bond.Lot); err != nil {
		return Bundle{}, err
	}
	if err := w.bond(bond); err != nil {
		return Bundle{}, err
	}
	if err := w.reference(listing, curve, bond.Bond.ISIN); err != nil {
		return Bundle{}, err
	}
	return w.finish()
}

func (w *builder) accounts(states []tinvest.AccountState, scopes map[string]string, roster tinvest.Lineage, selectedUID string, lot int64) error {
	if lot <= 0 {
		return ErrUnsafe
	}
	for _, state := range states {
		scope := scopes[state.Account.ID]
		if err := w.fact("account", scope, "TINVEST", "accounts", "", []string{roster.ResponseSHA256}, roster.RetrievedAt, nil, map[string]any{"scope": scope, "ordinary": true, "status": state.Account.Status, "access_level": state.Account.AccessLevel}); err != nil {
			return err
		}
		available := make(map[string]int64)
		blocked := make(map[string]int64)
		for _, cash := range state.CashAvailable {
			available[cash.Currency] = cash.Kopecks
		}
		for _, cash := range state.CashBlocked {
			blocked[cash.Currency] = cash.Kopecks
		}
		currencySet := map[string]bool{}
		for currency := range available {
			currencySet[currency] = true
		}
		for currency := range blocked {
			currencySet[currency] = true
		}
		currencies := make([]string, 0, len(currencySet))
		for currency := range currencySet {
			currencies = append(currencies, currency)
		}
		sort.Strings(currencies)
		for _, currency := range currencies {
			data := map[string]any{"currency": currency, "available_kopecks": nil, "blocked_kopecks": nil}
			if n, ok := available[currency]; ok {
				data["available_kopecks"] = n
			} else {
				w.gap("CASH_AVAILABLE_CURRENCY_MISSING")
			}
			if n, ok := blocked[currency]; ok {
				data["blocked_kopecks"] = n
			} else {
				w.gap("CASH_BLOCKED_CURRENCY_MISSING")
			}
			if err := w.fact("cash", currency, "TINVEST", "positions", scope, []string{state.CashLineage.ResponseSHA256}, state.CashLineage.RetrievedAt, nil, data); err != nil {
				return err
			}
		}
		if len(currencySet) == 0 {
			w.gap("CASH_SNAPSHOT_EMPTY")
		}
		for _, position := range state.Positions {
			if position.Lineage.ResponseSHA256 != position.SourceSHA256 {
				return ErrUnsafe
			}
			data := map[string]any{"instrument_uid": position.InstrumentUID, "available_pieces": position.AvailablePieces, "blocked_pieces": position.BlockedPieces, "exchange_blocked": position.ExchangeBlocked, "instrument_type": position.InstrumentType, "lots": nil}
			if position.InstrumentUID == selectedUID {
				if position.AvailablePieces%lot == 0 && position.BlockedPieces%lot == 0 {
					data["lots"] = map[string]int64{"available": position.AvailablePieces / lot, "blocked": position.BlockedPieces / lot}
				} else {
					w.gap("NON_DIVISIBLE_POSITION_PIECES")
				}
			} else {
				w.gap("POSITION_LOT_SIZE_UNVERIFIED")
			}
			if err := w.fact("position", position.InstrumentUID, "TINVEST", "positions", scope, []string{position.SourceSHA256}, position.Lineage.RetrievedAt, nil, data); err != nil {
				return err
			}
		}
		for _, order := range state.ActiveOrders {
			if order.Lineage.ResponseSHA256 != order.SourceSHA256 {
				return ErrUnsafe
			}
			remaining := order.LotsRequested - order.LotsExecuted
			data := map[string]any{"instrument_uid": order.InstrumentUID, "status": order.Status, "requested_lots": order.LotsRequested, "executed_lots": order.LotsExecuted, "remaining_lots": remaining, "remaining_pieces": nil, "side": "UNKNOWN"}
			if order.InstrumentUID == selectedUID {
				pieces, ok := mulExact(remaining, lot)
				if !ok {
					return ErrUnsafe
				}
				data["remaining_pieces"] = pieces
			} else {
				w.gap("PENDING_ORDER_LOT_SIZE_UNVERIFIED")
			}
			w.gap("PENDING_ORDER_SIDE_UNKNOWN")
			if err := w.fact("pending_order", hash([]byte(order.ID)), "TINVEST", "orders", scope, []string{order.SourceSHA256}, order.Lineage.RetrievedAt, nil, data); err != nil {
				return err
			}
		}
		for _, op := range state.Operations {
			if op.Lineage.ResponseSHA256 != op.SourceSHA256 || op.Lineage.EffectiveAt == nil || !op.Lineage.EffectiveAt.Equal(op.EffectiveAt) || op.EffectiveAt.After(op.Lineage.RetrievedAt) {
				return ErrUnsafe
			}
			data := map[string]any{"mutable_provider_id_sha256": hash([]byte(op.ID)), "type": op.Type, "state": op.State, "instrument_uid": op.InstrumentUID, "payment": op.Payment, "quantity_pieces": op.QuantityPieces, "accounting_status": "UNRECONCILED_NOT_LEDGER_INPUT"}
			if err := w.fact("operation", hash([]byte(op.ID)), "TINVEST", "operations", scope, []string{op.SourceSHA256}, op.Lineage.RetrievedAt, &op.EffectiveAt, data); err != nil {
				return err
			}
		}
		reconciliationHashes := []string{state.PositionsLineage.ResponseSHA256, state.OrdersLineage.ResponseSHA256}
		reconciliationAt := state.PositionsLineage.RetrievedAt
		if state.OrdersLineage.RetrievedAt.After(reconciliationAt) {
			reconciliationAt = state.OrdersLineage.RetrievedAt
		}
		for _, raw := range w.raw {
			if raw.Provider == "TINVEST" && raw.AccountScope == scope && sourceMatches("TINVEST", "operations", raw.Resource) {
				reconciliationHashes = append(reconciliationHashes, raw.ResponseSHA256)
				if raw.RetrievedAt.After(reconciliationAt) {
					reconciliationAt = raw.RetrievedAt
				}
			}
		}
		status := map[string]any{"scope": scope, "state": "UNPROVEN_NO_OPENING_OR_COMPLETE_OPERATION_HISTORY", "cash_snapshot_observed": len(currencySet) > 0, "position_snapshot_observed": true, "pending_order_snapshot_observed": !state.OrdersLineage.RetrievedAt.IsZero(), "position_count": len(state.Positions), "operation_count": len(state.Operations), "pending_order_count": len(state.ActiveOrders), "cash_reconciled": false, "positions_reconciled": false}
		if err := w.fact("account_reconciliation", scope, "TINVEST", "reconciliation", scope, reconciliationHashes, reconciliationAt, nil, status); err != nil {
			return err
		}
		if len(state.ActiveOrders) == 0 {
			w.gap("NO_ACTIVE_ORDERS_NOT_HISTORY_PROOF")
		}
	}
	return nil
}

func (w *builder) bond(s tinvest.BondMarketSnapshot) error {
	b := s.Bond
	if b.Lineage.ResponseSHA256 == "" || b.UID == "" || b.ISIN == "" || b.Lot <= 0 {
		return ErrUnsafe
	}
	terms := map[string]any{"uid": b.UID, "figi": b.FIGI, "isin": b.ISIN, "pieces_per_lot": b.Lot, "settlement_currency": b.SettlementCurrency, "current_nominal": b.CurrentNominal, "initial_nominal": b.InitialNominal, "accrued_coupon": b.AccruedCoupon, "maturity_date": b.MaturityDate, "amortization": b.Amortization, "floating_coupon": b.FloatingCoupon, "perpetual": b.Perpetual, "qualified_only": b.QualifiedOnly, "required_tests": b.RequiredTests, "status": b.TradingStatus, "terms_status": "UNVERIFIED_PRINCIPAL_AND_COUPON_HISTORY"}
	if b.CurrentNominal == nil || b.InitialNominal == nil {
		w.gap("MISSING_PRINCIPAL")
	}
	if b.FloatingCoupon == nil || b.Amortization == nil || b.Perpetual == nil || *b.FloatingCoupon || *b.Amortization || *b.Perpetual {
		w.gap("FIXED_RATE_TERMS_UNVERIFIED_OR_UNSUPPORTED")
	}
	if b.AccruedCoupon == nil {
		w.gap("MISSING_ACCRUED_COUPON")
	}
	if err := w.fact("bond_terms", b.UID, "TINVEST", "bond_by", "", []string{b.Lineage.ResponseSHA256}, b.Lineage.RetrievedAt, nil, terms); err != nil {
		return err
	}
	for _, coupon := range s.Coupons {
		data := map[string]any{"figi": coupon.FIGI, "number": coupon.Number, "scheduled_date": coupon.Date, "type": coupon.Type, "pay_one_bond": coupon.PayOneBond, "state": "SCHEDULED_NOT_CONFIRMED_PAID"}
		if err := w.fact("scheduled_coupon", fmt.Sprintf("%s/%d/%s", coupon.FIGI, coupon.Number, coupon.Date.Format(time.RFC3339Nano)), "TINVEST", "coupons", "", []string{coupon.Lineage.ResponseSHA256}, coupon.Lineage.RetrievedAt, &coupon.Date, data); err != nil {
			return err
		}
	}
	for _, event := range s.Events {
		data := map[string]any{"number": event.Number, "type": event.Type, "operation_type": event.OperationType, "event_date": event.EventDate, "scheduled_pay_date": event.PayDate, "real_pay_date": event.RealPayDate, "default_date": event.DefaultDate, "execution": event.Execution, "pay_one_bond": event.PayOneBond, "state": "PROVIDER_EVENT_NOT_SETTLED_LEDGER_CASH"}
		if err := w.fact("bond_event", fmt.Sprintf("%s/%d/%s", b.UID, event.Number, event.Type), "TINVEST", "bond_events", "", []string{event.Lineage.ResponseSHA256}, event.Lineage.RetrievedAt, &event.EventDate, data); err != nil {
			return err
		}
	}
	for _, accrual := range s.Accrued {
		data := map[string]any{"date": accrual.Date, "value_nanos": accrual.ValueNanos, "nominal_nanos": accrual.NominalNanos, "currency_inferred_from_bondby": b.SettlementCurrency}
		if err := w.fact("accrued_observation", fmt.Sprintf("%s/%s", b.UID, accrual.Date.Format(time.RFC3339Nano)), "TINVEST", "accrued", "", []string{accrual.Lineage.ResponseSHA256}, accrual.Lineage.RetrievedAt, &accrual.Date, data); err != nil {
			return err
		}
	}
	book := s.Book
	if book.ExchangeAt.After(book.Lineage.RetrievedAt) {
		return ErrUnsafe
	}
	if err := w.fact("order_book", b.UID, "TINVEST", "order_book", "", []string{book.Lineage.ResponseSHA256}, book.Lineage.RetrievedAt, &book.ExchangeAt, map[string]any{"uid": book.UID, "exchange_at": book.ExchangeAt, "price_currency": book.PriceCurrency, "bids": book.Bids, "asks": book.Asks, "quantity_unit": "lots", "quote_unit": "percent_current_nominal_per_piece"}); err != nil {
		return err
	}
	if s.Indicative == nil {
		w.gap("INDICATIVE_PRICE_UNAVAILABLE")
		return nil
	}
	if b.CurrentNominal == nil || b.AccruedCoupon == nil || b.CurrentNominal.Currency != "RUB" {
		return ErrUnsafe
	}
	// The indicative display depends on the entire selected-bond probe, not just the quote.
	priceAt := s.RetrievedAt
	hashes := make([]string, 0, len(s.RawPages))
	for _, page := range s.RawPages {
		hashes = append(hashes, page.ResponseSHA256)
	}
	for _, side := range []struct {
		name  string
		value tinvest.IndicativeSide
	}{{"bid", s.Indicative.Bid}, {"ask", s.Indicative.Ask}} {
		if side.value.DirtyKopecks != side.value.CleanKopecks+side.value.AccruedKopecks || side.value.Currency != "RUB" {
			return ErrUnsafe
		}
		oneLot, ok := mulExact(side.value.DirtyKopecks, b.Lot)
		if !ok {
			return ErrUnsafe
		}
		feeNum, ok := feeNumerator(side.value.DirtyKopecks, b.Lot)
		if !ok {
			return ErrUnsafe
		}
		if feeNum%2500 != 0 {
			w.gap("PROVISIONAL_FEE_ROUNDING_UNVERIFIED")
		}
		data := map[string]any{"side": side.name, "clean_kopecks_per_piece": side.value.CleanKopecks, "accrued_kopecks_per_piece": side.value.AccruedKopecks, "dirty_kopecks_per_piece": side.value.DirtyKopecks, "depth_lots": side.value.DepthLots, "dirty_kopecks_per_lot": oneLot, "provisional_four_bp_fee_kopecks_numerator": feeNum, "provisional_fee_denominator": 2500, "fee_rounding": "UNVERIFIED", "state": "INDICATIVE_NOT_EXECUTABLE"}
		if err := w.fact("indicative_price", b.UID+"/"+side.name, "TINVEST", "derived_price", "", hashes, priceAt, &book.ExchangeAt, data); err != nil {
			return err
		}
	}
	return nil
}

func (w *builder) reference(listing reference.MOEXSnapshot, curve reference.CurveSeries, isin string) error {
	match := listing.MatchISIN(isin, "")
	if match.State != "EXACT_REFERENCE_MATCH_NOT_ELIGIBILITY" {
		w.gap("MOEX_ISIN_MAPPING_CONFLICT_OR_MISSING")
	}
	for _, row := range listing.Rows {
		if row.ISIN != isin {
			continue
		}
		var retrieved time.Time
		for _, page := range listing.RawPages {
			if page.ResponseSHA256 == row.SourcePageSHA256 {
				retrieved = page.RetrievedAt
				break
			}
		}
		if retrieved.IsZero() {
			return ErrUnsafe
		}
		data := map[string]any{"boardid": row.BOARDID, "secid": row.SECID, "isin": row.ISIN, "status": row.Status, "mapping_state": match.State, "source_rights": "UNVERIFIED", "bond_classification": "UNVERIFIED", "temporal_role": "NEXT_TRADING_DAY_SPECIFICATION_NOT_CURRENT_EFFECTIVE_FACT"}
		compositeKey := fmt.Sprintf("%d:%s%d:%s", len(row.BOARDID), row.BOARDID, len(row.SECID), row.SECID)
		if err := w.fact("moex_reference", compositeKey, "MOEX", "listing", "", []string{row.SourcePageSHA256}, retrieved, nil, data); err != nil {
			return err
		}
	}
	if len(match.Boards) != 1 {
		w.gap("MOEX_BOARD_MAPPING_NOT_UNIQUE")
	}
	for _, row := range curve.Observations {
		data := map[string]any{"market_date": row.EffectiveMarketDate, "date_granularity": "MARKET_DATE_ONLY_NO_EFFECTIVE_INSTANT", "points_bps": row.Points, "source_kind": row.SourceKind, "state": "REFERENCE_ONLY_NOT_INVESTABLE_OFZ_CURVE"}
		if err := w.fact("cbr_curve_reference", row.EffectiveMarketDate, "CBR", row.SourceKind, "", []string{row.SourceExcerptSHA256}, row.RetrievedAt, nil, data); err != nil {
			return err
		}
	}
	return nil
}
