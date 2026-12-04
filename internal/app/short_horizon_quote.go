package app

import (
	"errors"
	"time"

	"github.com/sigaziev/bond-screener/internal/connectors/tinvest"
)

// CapturedBondQuote is a research-only projection of a bounded order-book
// snapshot. It does not assert owner eligibility or that the displayed depth
// will still be executable when an order arrives.
type CapturedBondQuote struct {
	InstrumentUID string
	ISIN          string
	BidKopecks    int64
	AskKopecks    int64
	BidDepthLots  int64
	AskDepthLots  int64
	ExchangeAt    time.Time
	RetrievedAt   time.Time
	SourceRef     string
}

// ProjectTInvestBookQuote retains exchange and retrieval times separately.
// T-Invest's bounded snapshot has no verified publication timestamp, so the
// caller must populate quote_retrieved_at, not quote_published_at.
func ProjectTInvestBookQuote(s tinvest.BondMarketSnapshot, asOf time.Time) (CapturedBondQuote, error) {
	if !s.IntegrityOK() || s.DecisionReady || asOf.IsZero() || s.AsOf.IsZero() || s.AsOf.After(asOf) || s.RetrievedAt.After(asOf) || s.SelectedUID == "" || s.SelectedUID != s.Bond.UID || s.SelectedUID != s.Book.UID || s.Bond.ISIN == "" || s.Indicative == nil || s.Indicative.Quality != "INDICATIVE_EXACT_ARITHMETIC_NOT_EXECUTABLE_OR_DECISION_READY" || s.Book.PriceCurrency != "RUB" || s.Indicative.Bid.Currency != "RUB" || s.Indicative.Ask.Currency != "RUB" || s.Indicative.Bid.DirtyKopecks <= 0 || s.Indicative.Ask.DirtyKopecks < s.Indicative.Bid.DirtyKopecks || s.Indicative.Bid.DepthLots <= 0 || s.Indicative.Ask.DepthLots <= 0 || s.Book.ExchangeAt.IsZero() || s.Book.ExchangeAt.After(asOf) || s.Book.Lineage.ResponseSHA256 == "" || s.Book.Lineage.RetrievedAt.Before(s.Book.ExchangeAt) || s.Book.Lineage.RetrievedAt.After(asOf) {
		return CapturedBondQuote{}, errors.New("unverified captured bond quote")
	}
	return CapturedBondQuote{
		InstrumentUID: s.SelectedUID,
		ISIN:          s.Bond.ISIN,
		BidKopecks:    s.Indicative.Bid.DirtyKopecks,
		AskKopecks:    s.Indicative.Ask.DirtyKopecks,
		BidDepthLots:  s.Indicative.Bid.DepthLots,
		AskDepthLots:  s.Indicative.Ask.DepthLots,
		ExchangeAt:    s.Book.ExchangeAt,
		RetrievedAt:   s.Book.Lineage.RetrievedAt,
		SourceRef:     "tinvest-orderbook:" + s.Book.Lineage.ResponseSHA256,
	}, nil
}
