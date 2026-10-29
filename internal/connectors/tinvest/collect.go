package tinvest

import (
	"context"
	"time"
)

// Collect probes a loopback fixture. Its output cannot authorize a recommendation.
func (p *Probe) Collect(ctx context.Context, asOf time.Time, maxAge time.Duration) (Snapshot, error) {
	if p == nil || asOf.IsZero() || maxAge <= 0 {
		return Snapshot{}, ErrUnsafeData
	}
	accountsPage, err := p.post(ctx, accountsPath, "", "", map[string]any{"status": "ACCOUNT_STATUS_OPEN"})
	if err != nil {
		return Snapshot{}, err
	}
	accounts, err := decodeAccounts(accountsPage.raw)
	if err != nil {
		return Snapshot{}, err
	}
	if len(accounts) > 16 {
		return Snapshot{}, ErrUnsafeData
	}
	snapshot := Snapshot{
		SchemaVersion: SchemaVersion, Mode: "OFFLINE_LOOPBACK_CONTRACT_PROBE", AsOf: asOf.UTC(),
		RawPages: []RawPage{accountsPage}, DecisionReady: false,
		Gaps: []string{"NO_LIVE_PROVIDER_VERIFICATION", "NO_ATOMIC_MULTI_ACCOUNT_SNAPSHOT", "NO_LEDGER_RECONCILIATION", "NO_HISTORY_COMPLETENESS_PROOF", "NO_COMMISSION_TAX_AND_CORRECTION_NORMALIZATION", "NO_BOND_TERMS_OR_EVENTS", "NO_MARKET_QUOTES_OR_DEPTH", "NO_ELIGIBILITY_OR_QUALIFICATION", "NO_TAX_BASIS", "NO_SOURCE_PUBLICATION_TIME"},
	}
	snapshot.AccountsLineage = pageLineage(accountsPage)
	totalRaw := len(accountsPage.raw)
	addPage := func(page RawPage) error {
		if len(snapshot.RawPages) >= 256 || totalRaw+len(page.raw) > 64<<20 {
			return ErrUnsafeData
		}
		totalRaw += len(page.raw)
		snapshot.RawPages = append(snapshot.RawPages, page)
		return nil
	}
	for _, account := range accounts {
		state := AccountState{Account: account}
		positionsPage, err := p.post(ctx, positionsPath, account.ID, "", map[string]any{"accountId": account.ID})
		if err != nil {
			return Snapshot{}, err
		}
		if err := addPage(positionsPage); err != nil {
			return Snapshot{}, err
		}
		state.CashAvailable, state.CashBlocked, state.Positions, err = decodePositions(positionsPage.raw, account.ID, positionsPage.ResponseSHA256)
		if err != nil {
			return Snapshot{}, err
		}
		state.CashLineage, state.PositionsLineage = pageLineage(positionsPage), pageLineage(positionsPage)
		for i := range state.Positions {
			state.Positions[i].Lineage = pageLineage(positionsPage)
		}
		ordersPage, err := p.post(ctx, ordersPath, account.ID, "", map[string]any{"accountId": account.ID})
		if err != nil {
			return Snapshot{}, err
		}
		if err := addPage(ordersPage); err != nil {
			return Snapshot{}, err
		}
		state.ActiveOrders, err = decodeOrders(ordersPage.raw, account.ID, ordersPage.ResponseSHA256)
		if err != nil {
			return Snapshot{}, err
		}
		state.OrdersLineage = pageLineage(ordersPage)
		for i := range state.ActiveOrders {
			state.ActiveOrders[i].Lineage = pageLineage(ordersPage)
		}
		seenCursors := map[string]bool{}
		cursor := ""
		for pageIndex := 0; pageIndex < maxOperationPages; pageIndex++ {
			if seenCursors[cursor] {
				return Snapshot{}, ErrUnsafeData
			}
			seenCursors[cursor] = true
			request := map[string]any{"accountId": account.ID, "limit": 1000, "withoutCommissions": false, "withoutTrades": false}
			if cursor != "" {
				request["cursor"] = cursor
			}
			page, err := p.post(ctx, operationsPath, account.ID, cursor, request)
			if err != nil {
				return Snapshot{}, err
			}
			if err := addPage(page); err != nil {
				return Snapshot{}, err
			}
			items, hasNext, next, err := decodeOperations(page.raw, account.ID, page.ResponseSHA256)
			if err != nil {
				return Snapshot{}, err
			}
			for i := range items {
				items[i].Lineage = pageLineage(page)
				items[i].Lineage.EffectiveAt = &items[i].EffectiveAt
				items[i].Lineage.TimeQuality = "PROVIDER_EVENT_TIME_NO_PUBLICATION"
			}
			state.Operations = append(state.Operations, items...)
			if !hasNext {
				break
			}
			cursor = next
			if pageIndex == maxOperationPages-1 {
				return Snapshot{}, ErrUnsafeData
			}
		}
		snapshot.Accounts = append(snapshot.Accounts, state)
	}
	for _, page := range snapshot.RawPages {
		if page.RetrievedAt.After(snapshot.AsOf) || snapshot.AsOf.Sub(page.RetrievedAt) > maxAge {
			return Snapshot{}, ErrUnsafeData
		}
		if page.RetrievedAt.After(snapshot.ObservedAt) {
			snapshot.ObservedAt = page.RetrievedAt
		}
	}
	for _, state := range snapshot.Accounts {
		for _, op := range state.Operations {
			if op.EffectiveAt.After(snapshot.AsOf) {
				return Snapshot{}, ErrUnsafeData
			}
		}
	}
	snapshot.seal = snapshotSeal(snapshot)
	return snapshot, nil
}
