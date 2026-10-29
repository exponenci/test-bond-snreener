package tinvest

import (
	"encoding/json"
	"math/big"
	"time"
)

const BondMarketSchemaVersion = 1

type BondFact struct {
	UID                string     `json:"uid"`
	FIGI               string     `json:"figi"`
	ISIN               string     `json:"isin"`
	Ticker             string     `json:"ticker"`
	ClassCode          string     `json:"class_code"`
	Lot                int64      `json:"pieces_per_lot"`
	SettlementCurrency string     `json:"settlement_currency"`
	CurrentNominal     *Money     `json:"current_nominal,omitempty"`
	InitialNominal     *Money     `json:"initial_nominal,omitempty"`
	AccruedCoupon      *Money     `json:"accrued_coupon,omitempty"`
	MaturityDate       *time.Time `json:"maturity_date,omitempty"`
	CallDate           *time.Time `json:"call_date,omitempty"`
	Amortization       *bool      `json:"amortization,omitempty"`
	FloatingCoupon     *bool      `json:"floating_coupon,omitempty"`
	Perpetual          *bool      `json:"perpetual,omitempty"`
	QualifiedOnly      *bool      `json:"qualified_only,omitempty"`
	APITradeAvailable  *bool      `json:"api_trade_available,omitempty"`
	BuyAvailable       *bool      `json:"buy_available,omitempty"`
	SellAvailable      *bool      `json:"sell_available,omitempty"`
	RequiredTests      []string   `json:"required_tests,omitempty"`
	TradingStatus      string     `json:"trading_status"`
	Lineage            Lineage    `json:"lineage"`
}

type CouponFact struct {
	FIGI        string     `json:"figi"`
	Number      int64      `json:"number"`
	Date        time.Time  `json:"scheduled_date"`
	Type        string     `json:"type"`
	PayOneBond  *Money     `json:"scheduled_pay_one_bond,omitempty"`
	FixDate     *time.Time `json:"fix_date,omitempty"`
	PeriodStart *time.Time `json:"period_start,omitempty"`
	PeriodEnd   *time.Time `json:"period_end,omitempty"`
	Lineage     Lineage    `json:"lineage"`
}

type BondEventFact struct {
	InstrumentID  string     `json:"instrument_id"`
	Number        int64      `json:"number"`
	Type          string     `json:"type"`
	OperationType string     `json:"operation_type"`
	EventDate     time.Time  `json:"event_date"`
	PayDate       *time.Time `json:"scheduled_pay_date,omitempty"`
	RealPayDate   *time.Time `json:"real_pay_date,omitempty"`
	DefaultDate   *time.Time `json:"default_date,omitempty"`
	Execution     string     `json:"provider_execution_code,omitempty"`
	PayOneBond    *Money     `json:"pay_one_bond,omitempty"`
	ValueNanos    *int64     `json:"value_nanos,omitempty"`
	Lineage       Lineage    `json:"lineage"`
}

type AccruedFact struct {
	Date         time.Time `json:"date"`
	ValueNanos   int64     `json:"value_nanos"`
	NominalNanos int64     `json:"nominal_nanos"`
	Lineage      Lineage   `json:"lineage"`
}

type QuoteLevel struct {
	PercentNanos int64 `json:"percent_nanos"`
	DepthLots    int64 `json:"depth_lots"`
}

type BookFact struct {
	UID            string       `json:"uid"`
	ExchangeAt     time.Time    `json:"exchange_at"`
	PriceCurrency  string       `json:"price_currency"`
	RequestedDepth int64        `json:"requested_depth"`
	Bids           []QuoteLevel `json:"bids"`
	Asks           []QuoteLevel `json:"asks"`
	Lineage        Lineage      `json:"lineage"`
}

type TradingFact struct {
	UID                 string  `json:"uid"`
	Status              string  `json:"status"`
	APITradeAvailable   *bool   `json:"api_trade_available,omitempty"`
	LimitOrderAvailable *bool   `json:"limit_order_available,omitempty"`
	Lineage             Lineage `json:"lineage"`
}

type IndicativeSide struct {
	Currency       string `json:"currency"`
	CleanKopecks   int64  `json:"clean_kopecks_per_piece"`
	AccruedKopecks int64  `json:"accrued_kopecks_per_piece"`
	DirtyKopecks   int64  `json:"dirty_kopecks_per_piece"`
	DepthLots      int64  `json:"depth_lots"`
}

type IndicativePrices struct {
	Bid     IndicativeSide `json:"bid"`
	Ask     IndicativeSide `json:"ask"`
	Quality string         `json:"quality"`
}

type BondMarketSnapshot struct {
	SchemaVersion int               `json:"schema_version"`
	Mode          string            `json:"mode"`
	SelectedUID   string            `json:"selected_uid"`
	AsOf          time.Time         `json:"as_of"`
	RetrievedAt   time.Time         `json:"retrieved_at"`
	WindowFrom    time.Time         `json:"window_from"`
	WindowTo      time.Time         `json:"window_to"`
	InBase        bool              `json:"in_base_list"`
	InAll         bool              `json:"in_all_list"`
	BaseCount     int               `json:"base_fixture_count"`
	AllCount      int               `json:"all_fixture_count"`
	BaseUIDs      []string          `json:"base_fixture_uids"`
	AllUIDs       []string          `json:"all_fixture_uids"`
	Bond          BondFact          `json:"bond"`
	Coupons       []CouponFact      `json:"coupons"`
	Events        []BondEventFact   `json:"bond_events"`
	Accrued       []AccruedFact     `json:"accrued_observations"`
	Book          BookFact          `json:"order_book"`
	Trading       TradingFact       `json:"trading"`
	Indicative    *IndicativePrices `json:"indicative_prices,omitempty"`
	RawPages      []RawPage         `json:"raw_pages"`
	DecisionReady bool              `json:"decision_ready"`
	Gaps          []string          `json:"gaps"`
	seal          string
}

func parseQuote(raw json.RawMessage) (int64, error) {
	var v struct {
		Units json.RawMessage `json:"units"`
		Nano  json.RawMessage `json:"nano"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil {
		return 0, ErrUnsafeData
	}
	units, err := parseInt(v.Units)
	if err != nil {
		return 0, err
	}
	nano, err := parseInt(v.Nano)
	if err != nil || nano <= -1_000_000_000 || nano >= 1_000_000_000 || (units > 0 && nano < 0) || (units < 0 && nano > 0) {
		return 0, ErrUnsafeData
	}
	n := new(big.Int).Mul(big.NewInt(units), big.NewInt(1_000_000_000))
	n.Add(n, big.NewInt(nano))
	if !n.IsInt64() {
		return 0, ErrUnsafeData
	}
	return n.Int64(), nil
}

func optionalDate(s string) (*time.Time, error) {
	if s == "" {
		return nil, nil
	}
	d, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return nil, ErrUnsafeData
	}
	d = d.UTC()
	return &d, nil
}

func parseBond(raw []byte, uid string, page RawPage) (BondFact, error) {
	var v struct {
		Instrument struct {
			UID            string          `json:"uid"`
			FIGI           string          `json:"figi"`
			ISIN           string          `json:"isin"`
			Ticker         string          `json:"ticker"`
			ClassCode      string          `json:"classCode"`
			Lot            json.RawMessage `json:"lot"`
			Currency       string          `json:"currency"`
			Nominal        json.RawMessage `json:"nominal"`
			InitialNominal json.RawMessage `json:"initialNominal"`
			ACI            json.RawMessage `json:"aciValue"`
			Maturity       string          `json:"maturityDate"`
			Call           string          `json:"callDate"`
			Amortization   *bool           `json:"amortizationFlag"`
			Floating       *bool           `json:"floatingCouponFlag"`
			Perpetual      *bool           `json:"perpetualFlag"`
			Qualified      *bool           `json:"forQualInvestorFlag"`
			APITrade       *bool           `json:"apiTradeAvailableFlag"`
			Buy            *bool           `json:"buyAvailableFlag"`
			Sell           *bool           `json:"sellAvailableFlag"`
			RequiredTests  []string        `json:"requiredTests"`
			TradingStatus  string          `json:"tradingStatus"`
		} `json:"instrument"`
	}
	if json.Unmarshal(raw, &v) != nil || v.Instrument.UID != uid || v.Instrument.FIGI == "" || v.Instrument.ISIN == "" {
		return BondFact{}, ErrUnsafeData
	}
	b := v.Instrument
	lot, err := parseInt(b.Lot)
	if err != nil || lot <= 0 || b.Currency == "" {
		return BondFact{}, ErrUnsafeData
	}
	maturity, err := optionalDate(b.Maturity)
	if err != nil {
		return BondFact{}, err
	}
	call, err := optionalDate(b.Call)
	if err != nil {
		return BondFact{}, err
	}
	out := BondFact{UID: uid, FIGI: b.FIGI, ISIN: b.ISIN, Ticker: b.Ticker, ClassCode: b.ClassCode, Lot: lot, SettlementCurrency: b.Currency, MaturityDate: maturity, CallDate: call, Amortization: b.Amortization, FloatingCoupon: b.Floating, Perpetual: b.Perpetual, QualifiedOnly: b.Qualified, APITradeAvailable: b.APITrade, BuyAvailable: b.Buy, SellAvailable: b.Sell, RequiredTests: b.RequiredTests, TradingStatus: b.TradingStatus, Lineage: pageLineage(page)}
	if len(b.Nominal) != 0 {
		m, err := parseMoney(b.Nominal)
		if err != nil {
			return BondFact{}, err
		}
		out.CurrentNominal = &m
	}
	if len(b.InitialNominal) != 0 {
		m, err := parseMoney(b.InitialNominal)
		if err != nil {
			return BondFact{}, err
		}
		out.InitialNominal = &m
	}
	if len(b.ACI) != 0 {
		m, err := parseMoney(b.ACI)
		if err != nil {
			return BondFact{}, err
		}
		out.AccruedCoupon = &m
	}
	return out, nil
}

func parseBondList(raw []byte) (map[string]bool, error) {
	var v struct {
		Instruments []struct {
			UID string `json:"uid"`
		} `json:"instruments"`
		NextCursor string `json:"nextCursor"`
		HasNext    *bool  `json:"hasNext"`
	}
	if json.Unmarshal(raw, &v) != nil || v.Instruments == nil || v.NextCursor != "" || v.HasNext != nil || len(v.Instruments) > 10000 {
		return nil, ErrUnsafeData
	}
	out := make(map[string]bool, len(v.Instruments))
	for _, item := range v.Instruments {
		if item.UID == "" || out[item.UID] {
			return nil, ErrUnsafeData
		}
		out[item.UID] = true
	}
	return out, nil
}

func exactCleanKopecks(percentNanos, nominalKopecks int64) (int64, error) {
	if percentNanos <= 0 || nominalKopecks <= 0 {
		return 0, ErrUnsafeData
	}
	n := new(big.Int).Mul(big.NewInt(percentNanos), big.NewInt(nominalKopecks))
	q, rem := new(big.Int).QuoRem(n, big.NewInt(100_000_000_000), new(big.Int))
	if rem.Sign() != 0 || !q.IsInt64() {
		return 0, ErrUnsafeData
	}
	return q.Int64(), nil
}
