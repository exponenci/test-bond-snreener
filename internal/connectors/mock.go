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
		{Resource: Instruments}:                                 page(fact(Instruments, "bond-1", issued, map[string]any{"instrument_ref": "bond-1", "kind": "BOND", "currency": "RUB", "synthetic": true})),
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
	return &SyntheticClient{pages: pages}
}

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
