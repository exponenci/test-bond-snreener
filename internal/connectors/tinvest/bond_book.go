package tinvest

import (
	"encoding/json"
)

func parseLevels(items []struct {
	Price    json.RawMessage `json:"price"`
	Quantity json.RawMessage `json:"quantity"`
}) ([]QuoteLevel, error) {
	out := make([]QuoteLevel, 0, len(items))
	for _, item := range items {
		price, err := parseQuote(item.Price)
		if err != nil || price <= 0 {
			return nil, ErrUnsafeData
		}
		qty, err := parseInt(item.Quantity)
		if err != nil || qty <= 0 {
			return nil, ErrUnsafeData
		}
		out = append(out, QuoteLevel{PercentNanos: price, DepthLots: qty})
	}
	return out, nil
}

func parseBook(raw []byte, uid string, requestedDepth int64, page RawPage) (BookFact, error) {
	var v struct {
		UID           string          `json:"instrumentUid"`
		Depth         json.RawMessage `json:"depth"`
		At            string          `json:"orderbookTs"`
		PriceCurrency string          `json:"priceCurrency"`
		Bids          []struct {
			Price    json.RawMessage `json:"price"`
			Quantity json.RawMessage `json:"quantity"`
		} `json:"bids"`
		Asks []struct {
			Price    json.RawMessage `json:"price"`
			Quantity json.RawMessage `json:"quantity"`
		} `json:"asks"`
	}
	if json.Unmarshal(raw, &v) != nil || v.UID != uid || v.Bids == nil || v.Asks == nil || v.PriceCurrency == "" {
		return BookFact{}, ErrUnsafeData
	}
	depth, err := parseInt(v.Depth)
	if err != nil || depth != requestedDepth {
		return BookFact{}, ErrUnsafeData
	}
	at, err := requiredDate(v.At)
	if err != nil {
		return BookFact{}, err
	}
	bids, err := parseLevels(v.Bids)
	if err != nil {
		return BookFact{}, err
	}
	asks, err := parseLevels(v.Asks)
	if err != nil {
		return BookFact{}, err
	}
	if int64(len(bids)) > depth || int64(len(asks)) > depth {
		return BookFact{}, ErrUnsafeData
	}
	for i := 1; i < len(bids); i++ {
		if bids[i].PercentNanos > bids[i-1].PercentNanos {
			return BookFact{}, ErrUnsafeData
		}
	}
	for i := 1; i < len(asks); i++ {
		if asks[i].PercentNanos < asks[i-1].PercentNanos {
			return BookFact{}, ErrUnsafeData
		}
	}
	book := BookFact{UID: uid, ExchangeAt: at, PriceCurrency: v.PriceCurrency, RequestedDepth: depth, Bids: bids, Asks: asks, Lineage: pageLineage(page)}
	book.Lineage.EffectiveAt = &book.ExchangeAt
	book.Lineage.TimeQuality = "EXCHANGE_BOOK_TIME_NO_PUBLICATION"
	return book, nil
}

func parseTrading(raw []byte, uid string, page RawPage) (TradingFact, error) {
	var v struct {
		UID    string `json:"instrumentUid"`
		Status string `json:"tradingStatus"`
		API    *bool  `json:"apiTradeAvailableFlag"`
		Limit  *bool  `json:"limitOrderAvailableFlag"`
	}
	if json.Unmarshal(raw, &v) != nil || v.UID != uid || v.Status == "" {
		return TradingFact{}, ErrUnsafeData
	}
	return TradingFact{UID: uid, Status: v.Status, APITradeAvailable: v.API, LimitOrderAvailable: v.Limit, Lineage: pageLineage(page)}, nil
}
