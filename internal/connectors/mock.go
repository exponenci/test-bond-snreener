package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

const SyntheticSource = "synthetic-v1"

type SyntheticClient struct {
	pages map[Request]Page
}

func NewSyntheticClient() *SyntheticClient {
	observed := time.Date(2026, 10, 28, 10, 0, 0, 0, time.UTC)
	retrieved := observed.Add(time.Minute)
	issued := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	farFuture := time.Date(2027, 12, 31, 0, 0, 0, 0, time.UTC)
	fact := func(kind Resource, key string, effective time.Time, payload any) Fact {
		body, err := json.Marshal(payload)
		if err != nil {
			panic(err)
		}
		published := observed
		return Fact{Kind: kind, Key: key, Version: 1, ObservedAt: observed, EffectiveFrom: effective, PublishedAt: &published, Payload: body}
	}
	page := func(facts ...Fact) Page {
		body, err := json.Marshal(Envelope{Fixture: SyntheticSource, Facts: facts})
		if err != nil {
			panic(err)
		}
		return Page{Raw: body, Source: SyntheticSource, Retrieved: retrieved}
	}
	a := "synthetic-account-a"
	b := "synthetic-account-b"
	isin := "SYNTHETIC0001"
	pages := map[Request]Page{
		{Resource: Accounts}: page(
			fact(Accounts, a, observed, map[string]any{"account_ref": a, "type": "ORDINARY", "synthetic": true}),
			fact(Accounts, b, observed, map[string]any{"account_ref": b, "type": "ORDINARY", "synthetic": true}),
		),
		{Resource: Cash, AccountRef: a}:      page(fact(Cash, a+":RUB", observed, map[string]any{"account_ref": a, "currency": "RUB", "amount_kopecks": "12000000", "synthetic": true})),
		{Resource: Positions, AccountRef: a}: page(fact(Positions, a+":bond-1", observed, map[string]any{"account_ref": a, "instrument_ref": "bond-1", "quantity_lots": "2", "blocked_lots": "0", "synthetic": true})),
		{Resource: Operations, AccountRef: a}: func() Page {
			p := page(fact(Operations, a+":op-1", issued, map[string]any{"account_ref": a, "event_ref": "op-1", "kind": "BUY", "instrument_ref": "bond-1", "lots": "2", "cash_kopecks": "-190000", "currency": "RUB", "synthetic": true}))
			p.NextCursor = "page-2"
			return p
		}(),
		{Resource: Operations, AccountRef: a, Cursor: "page-2"}: page(fact(Operations, a+":op-2", issued.Add(time.Hour), map[string]any{"account_ref": a, "event_ref": "op-2", "kind": "FEE", "cash_kopecks": "-76", "currency": "RUB", "synthetic": true})),
		{Resource: PendingOrders, AccountRef: a}:                page(),
		{Resource: Cash, AccountRef: b}:                         page(fact(Cash, b+":RUB", observed, map[string]any{"account_ref": b, "currency": "RUB", "amount_kopecks": "8000000", "synthetic": true})),
		{Resource: Positions, AccountRef: b}:                    page(),
		{Resource: Operations, AccountRef: b}:                   page(fact(Operations, b+":op-1", issued, map[string]any{"account_ref": b, "event_ref": "op-1", "kind": "DEPOSIT", "cash_kopecks": "8000000", "currency": "RUB", "synthetic": true})),
		{Resource: PendingOrders, AccountRef: b}:                page(),
		{Resource: Instruments}:                                 page(fact(Instruments, "bond-1", issued, map[string]any{"instrument_ref": "bond-1", "issuer_ref": "issuer-1", "kind": "BOND", "currency": "RUB", "synthetic": true})),
		{Resource: Identifiers}: page(func() Fact {
			f := fact(Identifiers, "bond-1:isin", issued, map[string]any{"instrument_ref": "bond-1", "scheme": "ISIN", "value": isin, "valid_from": issued.Format(time.RFC3339), "valid_to": farFuture.Format(time.RFC3339), "synthetic": true})
			f.EffectiveTo = &farFuture
			return f
		}()),
		{Resource: BondTerms}:    page(fact(BondTerms, "bond-1:terms", issued, map[string]any{"instrument_ref": "bond-1", "face_kopecks": "100000", "currency": "RUB", "coupon_type": "FIXED", "synthetic": true})),
		{Resource: BondEvents}:   page(fact(BondEvents, "bond-1:coupon-1", issued, map[string]any{"instrument_ref": "bond-1", "event_ref": "coupon-1", "component": "COUPON", "payment_date": "2027-04-01", "amount_kopecks": "6000", "synthetic": true})),
		{Resource: Issuers}:      page(fact(Issuers, "issuer-1", issued, map[string]any{"issuer_ref": "issuer-1", "display_name": "Synthetic Issuer", "synthetic": true})),
		{Resource: IssuerGroups}: page(fact(IssuerGroups, "issuer-1:group", issued, map[string]any{"issuer_ref": "issuer-1", "group_ref": "group-1", "review_state": "SYNTHETIC", "synthetic": true})),
		{Resource: Prices}:       page(fact(Prices, "bond-1:ask", observed, map[string]any{"instrument_ref": "bond-1", "side": "ASK", "price_kopecks": "98500", "currency": "RUB", "clean_dirty": "CLEAN", "quantity_lots": "10", "synthetic": true})),
		{Resource: Calendars}:    page(fact(Calendars, "MOEX:2026-10-28", observed, map[string]any{"venue": "MOEX", "date": "2026-10-28", "business_day": true, "timezone": "Europe/Moscow", "synthetic": true})),
	}
	add := func(resource Resource, facts ...Fact) {
		key := Request{Resource: resource}
		prior := pages[key]
		if len(prior.Raw) != 0 {
			old, err := Decode(prior.Raw)
			if err != nil {
				panic(err)
			}
			facts = append(old, facts...)
		}
		pages[key] = page(facts...)
	}
	marketBonds := []struct {
		ref, syntheticISIN, couponType, qualification, status, issuer, group string
		rateBPS, ask, bid, turnover                                          int
		accounts                                                             []string
		buy, sell, api                                                       *bool
		tests                                                                []string
	}{
		{"bond-ofz-1", "SYNTHOFZ0001", "FIXED", "NONE", "TRADING", "issuer-ofz-1", "group-sovereign-rf", 800, 99600, 99100, 1800, []string{a, b}, boolPtr(true), boolPtr(true), boolPtr(false), []string{}},
		{"bond-corp-1", "SYNTHCORP001", "FIXED", "NONE", "TRADING", "issuer-corp-1", "group-corp-1", 1200, 99000, 98200, 320, []string{a, b}, boolPtr(true), boolPtr(true), boolPtr(false), []string{"BOND_RISK"}},
		{"bond-qualified-1", "SYNTHQUAL001", "FIXED", "QUALIFIED", "TRADING", "issuer-qualified-1", "group-qualified-1", 1400, 96500, 94800, 80, []string{a}, boolPtr(true), boolPtr(true), boolPtr(false), []string{"QUALIFIED_INVESTOR"}},
		{"bond-floater-1", "SYNTHFLOAT01", "FLOATING", "NONE", "TRADING", "issuer-floater-1", "group-floater-1", 0, 100500, 99200, 125, []string{a, b}, boolPtr(true), boolPtr(true), boolPtr(false), []string{"BOND_RISK"}},
		{"bond-stale-1", "SYNTHSTALE01", "FIXED", "NONE", "TRADING", "issuer-stale-1", "group-stale-1", 1000, 0, 0, 1, []string{a, b}, boolPtr(true), boolPtr(true), boolPtr(false), []string{"BOND_RISK"}},
	}
	add(BondUniverse, fact(BondUniverse, "bond-1", issued, map[string]any{
		"instrument_ref": "bond-1", "accessible_account_refs": []string{a, b}, "required_qualification": "NONE",
		"trading_status": "TRADING", "venue": "MOEX", "buy_available": true, "sell_available": true,
		"api_trade_available": false, "required_tests": []string{"BOND_RISK"}, "synthetic": true,
	}))
	for _, item := range marketBonds {
		add(Instruments, fact(Instruments, item.ref, issued, map[string]any{
			"instrument_ref": item.ref, "issuer_ref": item.issuer, "kind": "BOND", "currency": "RUB", "synthetic": true,
		}))
		add(Issuers, fact(Issuers, item.issuer, issued, map[string]any{
			"issuer_ref": item.issuer, "display_name": "Synthetic " + item.issuer, "synthetic": true,
		}))
		add(IssuerGroups, fact(IssuerGroups, item.issuer+":group", issued, map[string]any{
			"issuer_ref": item.issuer, "group_ref": item.group, "review_state": "SYNTHETIC", "synthetic": true,
		}))
		idFact := fact(Identifiers, item.ref+":isin", issued, map[string]any{
			"instrument_ref": item.ref, "scheme": "ISIN", "value": item.syntheticISIN,
			"valid_from": issued.Format(time.RFC3339), "valid_to": farFuture.Format(time.RFC3339), "synthetic": true,
		})
		idFact.EffectiveTo = &farFuture
		add(Identifiers, idFact)
		add(BondUniverse, fact(BondUniverse, item.ref, issued, map[string]any{
			"instrument_ref": item.ref, "accessible_account_refs": item.accounts,
			"required_qualification": item.qualification, "trading_status": item.status, "venue": "MOEX",
			"buy_available": item.buy, "sell_available": item.sell, "api_trade_available": item.api,
			"required_tests": item.tests, "synthetic": true,
		}))
		if item.couponType == "FIXED" {
			add(BondTerms, fact(BondTerms, item.ref+":terms", issued, map[string]any{
				"instrument_ref": item.ref, "face_kopecks": "100000", "currency": "RUB", "coupon_type": "FIXED",
				"coupon_rate_bps": fmt.Sprint(item.rateBPS), "issue_date": "2026-10-01", "maturity_date": "2027-10-01",
				"coupon_dates": []string{"2027-04-01", "2027-10-01"}, "day_count": "ACT/365F",
				"business_day_convention": "UNADJUSTED", "ex_coupon_business_days": 0,
				"settlement_lag_business_days": 0, "synthetic": true,
			}))
			coupon1 := (int64(item.rateBPS)*100000*182 + 1825000) / 3650000
			coupon2 := (int64(item.rateBPS)*100000*183 + 1825000) / 3650000
			add(BondEvents,
				fact(BondEvents, item.ref+":coupon-1", issued, map[string]any{
					"instrument_ref": item.ref, "event_ref": "coupon-1", "component": "COUPON",
					"payment_date": "2027-04-01", "amount_kopecks": fmt.Sprint(coupon1), "synthetic": true,
				}),
				fact(BondEvents, item.ref+":coupon-2", issued, map[string]any{
					"instrument_ref": item.ref, "event_ref": "coupon-2", "component": "COUPON",
					"payment_date": "2027-10-01", "amount_kopecks": fmt.Sprint(coupon2), "synthetic": true,
				}),
				fact(BondEvents, item.ref+":redemption", issued, map[string]any{
					"instrument_ref": item.ref, "event_ref": "redemption", "component": "PRINCIPAL",
					"payment_date": "2027-10-01", "amount_kopecks": "100000", "synthetic": true,
				}),
			)
		} else {
			add(BondTerms, fact(BondTerms, item.ref+":terms", issued, map[string]any{
				"instrument_ref": item.ref, "face_kopecks": "100000", "currency": "RUB", "coupon_type": "FLOATING", "synthetic": true,
			}))
		}
		if item.ask > 0 {
			add(Prices, fact(Prices, item.ref+":ask", observed, map[string]any{
				"instrument_ref": item.ref, "side": "ASK", "price_kopecks": fmt.Sprint(item.ask),
				"currency": "RUB", "clean_dirty": "CLEAN", "quantity_lots": "10", "synthetic": true,
			}))
		}
		book := map[string]any{
			"instrument_ref": item.ref, "currency": "RUB", "lot_size": 1,
			"price_unit": "KOPECKS_PER_BOND", "quote_convention": "CLEAN", "is_consistent": true, "synthetic": true,
		}
		if item.ref == "bond-ofz-1" {
			book["lot_size"] = 2
		}
		if item.ask > 0 {
			book["bid_price_kopecks"] = fmt.Sprint(item.bid)
			book["bid_depth_lots"] = "20"
			book["ask_price_kopecks"] = fmt.Sprint(item.ask)
			book["ask_depth_lots"] = "10"
		}
		bookFact := fact(OrderBooks, item.ref, observed, book)
		if item.ref == "bond-stale-1" {
			stale := time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC)
			bookFact.ObservedAt = stale
			bookFact.PublishedAt = &stale
			bookFact.EffectiveFrom = stale
		}
		add(OrderBooks, bookFact)
		tradedDays, zeroDays := 18, 2
		if item.ref == "bond-stale-1" {
			tradedDays, zeroDays = 1, 19
		}
		add(Liquidity, fact(Liquidity, item.ref, observed, map[string]any{
			"instrument_ref": item.ref, "window_days": 20, "traded_days": tradedDays,
			"zero_trade_days": zeroDays, "turnover_lots": fmt.Sprint(item.turnover),
			"observed_through": "2026-10-28", "synthetic": true,
		}))
	}
	add(OrderBooks, fact(OrderBooks, "bond-1", observed, map[string]any{
		"instrument_ref": "bond-1", "currency": "RUB", "lot_size": 1,
		"bid_price_kopecks": "98000", "bid_depth_lots": "10", "ask_price_kopecks": "98500",
		"ask_depth_lots": "10", "price_unit": "KOPECKS_PER_BOND", "quote_convention": "CLEAN", "is_consistent": true, "synthetic": true,
	}))
	add(Liquidity, fact(Liquidity, "bond-1", observed, map[string]any{
		"instrument_ref": "bond-1", "window_days": 20, "traded_days": 12,
		"zero_trade_days": 8, "turnover_lots": "90", "observed_through": "2026-10-28", "synthetic": true,
	}))
	for _, tenor := range []struct{ days, yieldBPS int }{{180, 750}, {365, 800}, {730, 850}} {
		add(BenchmarkCurve, fact(BenchmarkCurve, fmt.Sprintf("CBR_SYNTHETIC_OFZ:%d", tenor.days), observed, map[string]any{
			"curve_ref": "CBR_SYNTHETIC_OFZ", "tenor_days": tenor.days, "yield_bps": tenor.yieldBPS,
			"method": "SYNTHETIC_FIXTURE", "synthetic": true,
		}))
	}
	add(SourceCoverage, fact(SourceCoverage, "MOEX_BONDS", observed, map[string]any{
		"scope": "MOEX_BONDS", "coverage_state": "SYNTHETIC_PARTIAL", "accessible_count": 6,
		"total_count_known": false, "source_limitations": []string{
			"fixture contains only six hypothetical bonds", "live T-Invest account eligibility unverified",
			"live MOEX universe completeness unverified",
		}, "synthetic": true,
	}))
	return &SyntheticClient{pages: pages}
}

func boolPtr(v bool) *bool { return &v }

func (*SyntheticClient) Accounts(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return []string{"synthetic-account-a", "synthetic-account-b"}, nil
}

func (c *SyntheticClient) Fetch(ctx context.Context, request Request) (Page, error) {
	if err := ctx.Err(); err != nil {
		return Page{}, err
	}
	if request.Provider != "" && request.Provider != SyntheticSource {
		return Page{}, ErrCapabilityUnavailable
	}
	request.Provider = ""
	page, ok := c.pages[request]
	if !ok {
		return Page{}, fmt.Errorf("%w: %s", ErrCapabilityUnavailable, request.Resource)
	}
	copyPage := page
	copyPage.Raw = append([]byte(nil), page.Raw...)
	return copyPage, nil
}

var ErrCapabilityUnavailable = errors.New("provider capability unavailable")
