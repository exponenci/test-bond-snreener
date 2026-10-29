package tinvest

import (
	"context"
	"math"
	"sort"
	"time"
)

// CollectBondMarket probes one synthetic UID; it never produces an owner decision.
func (p *Probe) CollectBondMarket(ctx context.Context, uid string, asOf, from, to time.Time, maxAge time.Duration) (BondMarketSnapshot, error) {
	if p == nil || uid == "" || len(uid) > 128 || asOf.IsZero() || from.IsZero() || to.IsZero() || from.After(asOf) || to.Before(asOf) || !from.Before(to) || to.Sub(from) > 3*366*24*time.Hour || maxAge <= 0 {
		return BondMarketSnapshot{}, ErrUnsafeData
	}
	s := BondMarketSnapshot{SchemaVersion: BondMarketSchemaVersion, Mode: "OFFLINE_LOOPBACK_BOND_MARKET_PROBE", SelectedUID: uid, AsOf: asOf.UTC(), WindowFrom: from.UTC(), WindowTo: to.UTC(), DecisionReady: false,
		Gaps: []string{"ONE_SELECTED_UID_NOT_FULL_UNIVERSE", "NO_LIVE_PROVIDER_VERIFICATION", "NO_OWNER_ACCOUNT_ELIGIBILITY", "NO_VERIFIED_PRINCIPAL_AND_COUPON_HISTORY", "NOMINAL_INDEXATION_UNVERIFIED", "NO_ISSUER_CREDIT_EVIDENCE", "NO_PROVIDER_PUBLICATION_TIMES", "NO_ORDERBOOK_CONSISTENCY_PROOF", "NO_SYNCHRONIZED_ACI_AND_ORDERBOOK", "NO_FX_OR_RUB_DECISION_PRICE"}}
	totalRaw := 0
	fetch := func(path string, body any) (RawPage, error) {
		page, err := p.post(ctx, path, "", "", body)
		if err != nil {
			return RawPage{}, err
		}
		if len(s.RawPages) >= 12 || totalRaw+len(page.raw) > 64<<20 {
			return RawPage{}, ErrUnsafeData
		}
		if page.RetrievedAt.After(s.AsOf) || s.AsOf.Sub(page.RetrievedAt) > maxAge {
			return RawPage{}, ErrUnsafeData
		}
		totalRaw += len(page.raw)
		s.RawPages = append(s.RawPages, page)
		if page.RetrievedAt.After(s.RetrievedAt) {
			s.RetrievedAt = page.RetrievedAt
		}
		return page, nil
	}
	basePage, err := fetch(bondsPath, map[string]any{"instrumentStatus": "INSTRUMENT_STATUS_BASE"})
	if err != nil {
		return BondMarketSnapshot{}, err
	}
	base, err := parseBondList(basePage.raw)
	if err != nil {
		return BondMarketSnapshot{}, err
	}
	allPage, err := fetch(bondsPath, map[string]any{"instrumentStatus": "INSTRUMENT_STATUS_ALL"})
	if err != nil {
		return BondMarketSnapshot{}, err
	}
	all, err := parseBondList(allPage.raw)
	if err != nil {
		return BondMarketSnapshot{}, err
	}
	for id := range base {
		if !all[id] {
			return BondMarketSnapshot{}, ErrUnsafeData
		}
	}
	if !all[uid] {
		return BondMarketSnapshot{}, ErrUnsafeData
	}
	s.InBase, s.InAll, s.BaseCount, s.AllCount = base[uid], true, len(base), len(all)
	for id := range base {
		s.BaseUIDs = append(s.BaseUIDs, id)
	}
	for id := range all {
		s.AllUIDs = append(s.AllUIDs, id)
	}
	sort.Strings(s.BaseUIDs)
	sort.Strings(s.AllUIDs)
	if !s.InBase {
		s.Gaps = append(s.Gaps, "SELECTED_BOND_OUTSIDE_BASE")
	}
	bondPage, err := fetch(bondByPath, map[string]any{"idType": "INSTRUMENT_ID_TYPE_UID", "id": uid})
	if err != nil {
		return BondMarketSnapshot{}, err
	}
	s.Bond, err = parseBond(bondPage.raw, uid, bondPage)
	if err != nil {
		return BondMarketSnapshot{}, err
	}
	if s.Bond.QualifiedOnly == nil || s.Bond.RequiredTests == nil {
		s.Gaps = append(s.Gaps, "QUALIFICATION_OR_TEST_FIELDS_MISSING")
	}
	if s.Bond.QualifiedOnly != nil && *s.Bond.QualifiedOnly || len(s.Bond.RequiredTests) != 0 {
		s.Gaps = append(s.Gaps, "QUALIFIED_OR_TEST_RESTRICTED")
	}
	window := map[string]any{"instrumentId": uid, "from": from.UTC().Format(time.RFC3339Nano), "to": to.UTC().Format(time.RFC3339Nano)}
	couponPage, err := fetch(couponsPath, window)
	if err != nil {
		return BondMarketSnapshot{}, err
	}
	s.Coupons, err = parseCoupons(couponPage.raw, s.Bond.FIGI, couponPage)
	if err != nil {
		return BondMarketSnapshot{}, err
	}
	eventPage, err := fetch(eventsPath, window)
	if err != nil {
		return BondMarketSnapshot{}, err
	}
	s.Events, err = parseEvents(eventPage.raw, uid, s.Bond.FIGI, eventPage)
	if err != nil {
		return BondMarketSnapshot{}, err
	}
	accruedPage, err := fetch(accruedPath, window)
	if err != nil {
		return BondMarketSnapshot{}, err
	}
	s.Accrued, err = parseAccrued(accruedPage.raw, accruedPage)
	if err != nil {
		return BondMarketSnapshot{}, err
	}
	bookPage, err := fetch(bookPath, map[string]any{"instrumentId": uid, "depth": 10})
	if err != nil {
		return BondMarketSnapshot{}, err
	}
	s.Book, err = parseBook(bookPage.raw, uid, 10, bookPage)
	if err != nil {
		return BondMarketSnapshot{}, err
	}
	tradingPage, err := fetch(tradingPath, map[string]any{"instrumentId": uid})
	if err != nil {
		return BondMarketSnapshot{}, err
	}
	s.Trading, err = parseTrading(tradingPage.raw, uid, tradingPage)
	if err != nil {
		return BondMarketSnapshot{}, err
	}
	s.priceIndicative(maxAge)
	s.seal = snapshotSeal(s)
	return s, nil
}

func (s *BondMarketSnapshot) priceIndicative(maxAge time.Duration) {
	gap := func(code string) { s.Gaps = append(s.Gaps, code) }
	b := s.Bond
	if !s.InBase || b.Amortization == nil || b.FloatingCoupon == nil || b.Perpetual == nil || *b.Amortization || *b.FloatingCoupon || *b.Perpetual || b.CallDate != nil || b.MaturityDate == nil || !b.MaturityDate.After(s.AsOf) || b.InitialNominal == nil || b.CurrentNominal == nil || b.InitialNominal.Currency != b.CurrentNominal.Currency || b.InitialNominal.Kopecks != b.CurrentNominal.Kopecks {
		gap("UNSUPPORTED_OR_UNVERIFIED_BOND_TERMS")
		return
	}
	for _, e := range s.Events {
		if e.DefaultDate != nil || (e.Execution != "" && e.Execution != "E") {
			gap("ADVERSE_OR_UNKNOWN_BOND_EXECUTION")
			return
		}
		if e.Type == "EVENT_TYPE_CALL" || e.Type == "EVENT_TYPE_CONV" || (e.Type == "EVENT_TYPE_MTY" && e.OperationType != "CM" && e.OperationType != "OM") {
			gap("UNVERIFIED_OFFER_OR_AMORTIZATION")
			return
		}
	}
	if b.AccruedCoupon == nil || b.CurrentNominal.Kopecks <= 0 || b.AccruedCoupon.Kopecks < 0 || b.AccruedCoupon.Currency != b.CurrentNominal.Currency || b.SettlementCurrency != b.CurrentNominal.Currency || s.Book.PriceCurrency != b.CurrentNominal.Currency {
		gap("MISSING_OR_INCONSISTENT_NOMINAL_ACCRUED_CURRENCY")
		return
	}
	if b.CurrentNominal.Currency != "RUB" {
		gap("NON_RUB_WITHOUT_FX")
		return
	}
	// A dated accrual observation is only a consistency check, not a synchronized market timestamp.
	accrualMatches := 0
	for _, a := range s.Accrued {
		if !a.Date.After(s.AsOf) && a.Date.UTC().Format("2006-01-02") == s.AsOf.UTC().Format("2006-01-02") && a.ValueNanos%10_000_000 == 0 && a.NominalNanos%10_000_000 == 0 && a.ValueNanos/10_000_000 == b.AccruedCoupon.Kopecks && a.NominalNanos/10_000_000 == b.CurrentNominal.Kopecks {
			accrualMatches++
		}
	}
	if accrualMatches != 1 {
		gap("MISSING_OR_STALE_ACCRUAL_OBSERVATION")
		return
	}
	if s.Book.ExchangeAt.After(s.AsOf) || s.AsOf.Sub(s.Book.ExchangeAt) > maxAge {
		gap("STALE_OR_FUTURE_ORDERBOOK")
		return
	}
	if b.TradingStatus != "SECURITY_TRADING_STATUS_NORMAL_TRADING" || s.Trading.Status != "SECURITY_TRADING_STATUS_NORMAL_TRADING" || s.Trading.APITradeAvailable == nil || !*s.Trading.APITradeAvailable || s.Trading.LimitOrderAvailable == nil || !*s.Trading.LimitOrderAvailable || b.APITradeAvailable == nil || !*b.APITradeAvailable || b.BuyAvailable == nil || !*b.BuyAvailable || b.SellAvailable == nil || !*b.SellAvailable {
		gap("TRADING_STATUS_NOT_CONFIRMED")
		return
	}
	if len(s.Book.Bids) == 0 || len(s.Book.Asks) == 0 {
		gap("MISSING_BID_OR_ASK_DEPTH")
		return
	}
	bestBid, bestAsk := s.Book.Bids[0], s.Book.Asks[0]
	if bestBid.PercentNanos > bestAsk.PercentNanos {
		gap("CROSSED_ORDERBOOK")
		return
	}
	bc, errBid := exactCleanKopecks(bestBid.PercentNanos, b.CurrentNominal.Kopecks)
	ac, errAsk := exactCleanKopecks(bestAsk.PercentNanos, b.CurrentNominal.Kopecks)
	if errBid != nil || errAsk != nil || bc > math.MaxInt64-b.AccruedCoupon.Kopecks || ac > math.MaxInt64-b.AccruedCoupon.Kopecks {
		gap("FRACTIONAL_OR_OVERFLOWING_CASH_PRICE")
		return
	}
	s.Indicative = &IndicativePrices{
		Bid:     IndicativeSide{Currency: "RUB", CleanKopecks: bc, AccruedKopecks: b.AccruedCoupon.Kopecks, DirtyKopecks: bc + b.AccruedCoupon.Kopecks, DepthLots: bestBid.DepthLots},
		Ask:     IndicativeSide{Currency: "RUB", CleanKopecks: ac, AccruedKopecks: b.AccruedCoupon.Kopecks, DirtyKopecks: ac + b.AccruedCoupon.Kopecks, DepthLots: bestAsk.DepthLots},
		Quality: "INDICATIVE_EXACT_ARITHMETIC_NOT_EXECUTABLE_OR_DECISION_READY",
	}
}
