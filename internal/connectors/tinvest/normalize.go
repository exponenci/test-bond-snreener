package tinvest

import (
	"encoding/json"
	"math/big"
	"strconv"
	"strings"
	"time"
)

type Money struct {
	Currency string `json:"currency"`
	Kopecks  int64  `json:"kopecks"`
}

type Lineage struct {
	ResponseSHA256 string     `json:"response_sha256"`
	RetrievedAt    time.Time  `json:"retrieved_at"`
	PublishedAt    *time.Time `json:"published_at,omitempty"`
	EffectiveAt    *time.Time `json:"effective_at,omitempty"`
	TimeQuality    string     `json:"time_quality"`
}

func pageLineage(page RawPage) Lineage {
	return Lineage{ResponseSHA256: page.ResponseSHA256, RetrievedAt: page.RetrievedAt, TimeQuality: "RETRIEVED_ONLY"}
}

type Account struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Status      string `json:"status"`
	AccessLevel string `json:"access_level"`
}

type Position struct {
	InstrumentUID   string  `json:"instrument_uid"`
	AvailablePieces int64   `json:"available_pieces"`
	BlockedPieces   int64   `json:"blocked_pieces"`
	ExchangeBlocked bool    `json:"exchange_blocked"`
	InstrumentType  string  `json:"instrument_type"`
	SourceSHA256    string  `json:"source_sha256"`
	Lineage         Lineage `json:"lineage"`
}

type Operation struct {
	ID             string    `json:"mutable_provider_id"`
	Type           string    `json:"type"`
	State          string    `json:"state"`
	EffectiveAt    time.Time `json:"effective_at"`
	InstrumentUID  string    `json:"instrument_uid,omitempty"`
	Payment        *Money    `json:"payment,omitempty"`
	QuantityPieces *int64    `json:"quantity_pieces,omitempty"`
	SourceSHA256   string    `json:"source_sha256"`
	Lineage        Lineage   `json:"lineage"`
}

type Order struct {
	ID            string  `json:"provider_order_id"`
	InstrumentUID string  `json:"instrument_uid"`
	Status        string  `json:"status"`
	LotsRequested int64   `json:"lots_requested"`
	LotsExecuted  int64   `json:"lots_executed"`
	SourceSHA256  string  `json:"source_sha256"`
	Lineage       Lineage `json:"lineage"`
}

type AccountState struct {
	Account          Account     `json:"account"`
	CashLineage      Lineage     `json:"cash_lineage"`
	PositionsLineage Lineage     `json:"positions_lineage"`
	OrdersLineage    Lineage     `json:"orders_lineage"`
	CashAvailable    []Money     `json:"cash_available"`
	CashBlocked      []Money     `json:"cash_blocked"`
	Positions        []Position  `json:"positions"`
	Operations       []Operation `json:"operations"`
	ActiveOrders     []Order     `json:"active_orders"`
}

type Snapshot struct {
	SchemaVersion   int            `json:"schema_version"`
	Mode            string         `json:"mode"`
	AsOf            time.Time      `json:"as_of"`
	ObservedAt      time.Time      `json:"observed_at"`
	AccountsLineage Lineage        `json:"accounts_lineage"`
	Accounts        []AccountState `json:"accounts"`
	RawPages        []RawPage      `json:"raw_pages"`
	DecisionReady   bool           `json:"decision_ready"`
	Gaps            []string       `json:"gaps"`
	seal            string
}

func parseInt(raw json.RawMessage) (int64, error) {
	if len(raw) == 0 {
		return 0, ErrUnsafeData
	}
	s := string(raw)
	if strings.HasPrefix(s, "\"") {
		var err error
		s, err = strconv.Unquote(s)
		if err != nil {
			return 0, ErrUnsafeData
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, ErrUnsafeData
	}
	return n, nil
}

func parseMoney(raw json.RawMessage) (Money, error) {
	var v struct {
		Currency string          `json:"currency"`
		Units    json.RawMessage `json:"units"`
		Nano     json.RawMessage `json:"nano"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil || len(v.Currency) != 3 {
		return Money{}, ErrUnsafeData
	}
	units, err := parseInt(v.Units)
	if err != nil {
		return Money{}, err
	}
	nano, err := parseInt(v.Nano)
	if err != nil || nano <= -1_000_000_000 || nano >= 1_000_000_000 || nano%10_000_000 != 0 {
		return Money{}, ErrUnsafeData
	}
	if (units > 0 && nano < 0) || (units < 0 && nano > 0) {
		return Money{}, ErrUnsafeData
	}
	amount := new(big.Int).Mul(big.NewInt(units), big.NewInt(100))
	amount.Add(amount, big.NewInt(nano/10_000_000))
	if !amount.IsInt64() {
		return Money{}, ErrUnsafeData
	}
	return Money{Currency: v.Currency, Kopecks: amount.Int64()}, nil
}

func parseMoneyList(raw []json.RawMessage) ([]Money, error) {
	out := make([]Money, 0, len(raw))
	seen := map[string]bool{}
	for _, item := range raw {
		m, err := parseMoney(item)
		if err != nil || seen[m.Currency] {
			return nil, ErrUnsafeData
		}
		seen[m.Currency] = true
		out = append(out, m)
	}
	return out, nil
}

func decodeAccounts(raw []byte) ([]Account, error) {
	var v struct {
		Accounts []struct {
			ID          string `json:"id"`
			Type        string `json:"type"`
			Status      string `json:"status"`
			AccessLevel string `json:"accessLevel"`
		} `json:"accounts"`
	}
	if json.Unmarshal(raw, &v) != nil || len(v.Accounts) == 0 {
		return nil, ErrUnsafeData
	}
	seen := map[string]bool{}
	var out []Account
	for _, a := range v.Accounts {
		if a.ID == "" || seen[a.ID] || a.Type == "" || a.Status == "" || a.AccessLevel == "" {
			return nil, ErrUnsafeData
		}
		seen[a.ID] = true
		if a.Type == "ACCOUNT_TYPE_TINKOFF" {
			if a.Status != "ACCOUNT_STATUS_OPEN" || (a.AccessLevel != "ACCOUNT_ACCESS_LEVEL_READ_ONLY" && a.AccessLevel != "ACCOUNT_ACCESS_LEVEL_FULL_ACCESS") {
				return nil, ErrUnsafeData
			}
			out = append(out, Account{ID: a.ID, Type: a.Type, Status: a.Status, AccessLevel: a.AccessLevel})
		} else if a.Type != "ACCOUNT_TYPE_TINKOFF_IIS" && a.Type != "ACCOUNT_TYPE_INVEST_BOX" && a.Type != "ACCOUNT_TYPE_INVEST_FUND" && a.Type != "ACCOUNT_TYPE_DEBIT" && a.Type != "ACCOUNT_TYPE_SAVING" && a.Type != "ACCOUNT_TYPE_DFA" && a.Type != "ACCOUNT_TYPE_SHARED_SAVING" && a.Type != "ACCOUNT_TYPE_DEPOSIT" && a.Type != "ACCOUNT_TYPE_OMS" && a.Type != "ACCOUNT_TYPE_OFP_DEPOSIT" {
			return nil, ErrUnsafeData
		}
	}
	if len(out) == 0 {
		return nil, ErrUnsafeData
	}
	return out, nil
}

func decodePositions(raw []byte, accountID, hash string) ([]Money, []Money, []Position, error) {
	var v struct {
		AccountID               string            `json:"accountId"`
		LimitsLoadingInProgress *bool             `json:"limitsLoadingInProgress"`
		Money                   []json.RawMessage `json:"money"`
		Blocked                 []json.RawMessage `json:"blocked"`
		Futures                 []json.RawMessage `json:"futures"`
		Options                 []json.RawMessage `json:"options"`
		Securities              []struct {
			InstrumentUID   string          `json:"instrumentUid"`
			Balance         json.RawMessage `json:"balance"`
			Blocked         json.RawMessage `json:"blocked"`
			ExchangeBlocked *bool           `json:"exchangeBlocked"`
			InstrumentType  string          `json:"instrumentType"`
		} `json:"securities"`
	}
	if json.Unmarshal(raw, &v) != nil || v.AccountID != accountID || v.LimitsLoadingInProgress == nil || *v.LimitsLoadingInProgress || v.Money == nil || v.Blocked == nil || v.Securities == nil || len(v.Futures) != 0 || len(v.Options) != 0 {
		return nil, nil, nil, ErrUnsafeData
	}
	available, err := parseMoneyList(v.Money)
	if err != nil {
		return nil, nil, nil, err
	}
	blocked, err := parseMoneyList(v.Blocked)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, m := range available {
		if m.Kopecks < 0 {
			return nil, nil, nil, ErrUnsafeData
		}
	}
	for _, m := range blocked {
		if m.Kopecks < 0 {
			return nil, nil, nil, ErrUnsafeData
		}
	}
	positions := make([]Position, 0, len(v.Securities))
	seen := map[string]bool{}
	for _, s := range v.Securities {
		balance, err1 := parseInt(s.Balance)
		blockedCount, err2 := parseInt(s.Blocked)
		if err1 != nil || err2 != nil || s.InstrumentUID == "" || seen[s.InstrumentUID] || s.ExchangeBlocked == nil || balance < 0 || blockedCount < 0 {
			return nil, nil, nil, ErrUnsafeData
		}
		seen[s.InstrumentUID] = true
		positions = append(positions, Position{InstrumentUID: s.InstrumentUID, AvailablePieces: balance, BlockedPieces: blockedCount, ExchangeBlocked: *s.ExchangeBlocked, InstrumentType: s.InstrumentType, SourceSHA256: hash})
	}
	return available, blocked, positions, nil
}

func decodeOperations(raw []byte, accountID, hash string) ([]Operation, bool, string, error) {
	var v struct {
		HasNext    *bool  `json:"hasNext"`
		NextCursor string `json:"nextCursor"`
		Items      []struct {
			BrokerAccountID string          `json:"brokerAccountId"`
			ID              string          `json:"id"`
			Date            string          `json:"date"`
			Type            string          `json:"type"`
			State           string          `json:"state"`
			InstrumentUID   string          `json:"instrumentUid"`
			Payment         json.RawMessage `json:"payment"`
			Quantity        json.RawMessage `json:"quantity"`
		} `json:"items"`
	}
	if json.Unmarshal(raw, &v) != nil || v.HasNext == nil || v.Items == nil || (*v.HasNext && v.NextCursor == "") || (!*v.HasNext && v.NextCursor != "") || len(v.Items) > 1000 {
		return nil, false, "", ErrUnsafeData
	}
	out := make([]Operation, 0, len(v.Items))
	for _, item := range v.Items {
		date, err := time.Parse(time.RFC3339Nano, item.Date)
		if err != nil || item.BrokerAccountID != accountID || item.ID == "" || item.Type == "" || item.State == "" {
			return nil, false, "", ErrUnsafeData
		}
		if item.Type == "OPERATION_TYPE_BUY_MARGIN" || item.Type == "OPERATION_TYPE_SELL_MARGIN" || item.Type == "OPERATION_TYPE_MARGIN_FEE" {
			return nil, false, "", ErrUnsafeData
		}
		op := Operation{ID: item.ID, Type: item.Type, State: item.State, EffectiveAt: date.UTC(), InstrumentUID: item.InstrumentUID, SourceSHA256: hash}
		if len(item.Payment) != 0 {
			m, err := parseMoney(item.Payment)
			if err != nil {
				return nil, false, "", err
			}
			op.Payment = &m
		}
		if len(item.Quantity) != 0 {
			q, err := parseInt(item.Quantity)
			if err != nil || q < 0 {
				return nil, false, "", ErrUnsafeData
			}
			op.QuantityPieces = &q
		}
		out = append(out, op)
	}
	return out, *v.HasNext, v.NextCursor, nil
}

func decodeOrders(raw []byte, accountID, hash string) ([]Order, error) {
	var v struct {
		Orders []struct {
			AccountID     string          `json:"accountId"`
			OrderID       string          `json:"orderId"`
			InstrumentUID string          `json:"instrumentUid"`
			Status        string          `json:"executionReportStatus"`
			LotsRequested json.RawMessage `json:"lotsRequested"`
			LotsExecuted  json.RawMessage `json:"lotsExecuted"`
		} `json:"orders"`
	}
	if json.Unmarshal(raw, &v) != nil || v.Orders == nil {
		return nil, ErrUnsafeData
	}
	out := make([]Order, 0, len(v.Orders))
	seen := map[string]bool{}
	for _, item := range v.Orders {
		req, err1 := parseInt(item.LotsRequested)
		exec, err2 := parseInt(item.LotsExecuted)
		if err1 != nil || err2 != nil || (item.AccountID != "" && item.AccountID != accountID) || item.OrderID == "" || seen[item.OrderID] || item.InstrumentUID == "" || item.Status == "" || req < 0 || exec < 0 || exec > req {
			return nil, ErrUnsafeData
		}
		seen[item.OrderID] = true
		out = append(out, Order{ID: item.OrderID, InstrumentUID: item.InstrumentUID, Status: item.Status, LotsRequested: req, LotsExecuted: exec, SourceSHA256: hash})
	}
	return out, nil
}
