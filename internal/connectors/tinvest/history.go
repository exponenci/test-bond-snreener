package tinvest

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"sort"
	"time"
)

const (
	HistoryVersion       = "m1j-history-contract-v1"
	maxHistoryPages      = 128
	maxHistoryPerAccount = 32
	maxHistoryRawBytes   = 16 << 20
	historyPageLimit     = 100
)

// HistorySummary describes bounded token-visible collection, never complete owner history.
type HistorySummary struct {
	Version                 string             `json:"version"`
	Mode                    string             `json:"mode"`
	State                   string             `json:"state"`
	CoverageState           string             `json:"coverage_state"`
	AsOf                    time.Time          `json:"as_of"`
	OpenOrdinaryCount       int                `json:"open_ordinary_count"`
	ClosedOrdinaryCount     int                `json:"closed_ordinary_count"`
	ExcludedOtherCount      int                `json:"excluded_other_count"`
	OperationPageCount      int                `json:"operation_page_count"`
	OperationRowCount       int                `json:"operation_row_count"`
	RepeatedProviderIDCount int                `json:"repeated_provider_id_count"`
	ExecutedCount           int                `json:"executed_count"`
	CanceledCount           int                `json:"canceled_count"`
	ProgressCount           int                `json:"progress_count"`
	MarginCreditRowCount    int                `json:"margin_credit_row_count"`
	ExpectedRosterMatched   bool               `json:"expected_roster_matched"`
	AllOwnerAccountsKnown   bool               `json:"all_owner_accounts_known"`
	HistoryReconciled       bool               `json:"history_reconciled"`
	DecisionReady           bool               `json:"decision_ready"`
	Sources                 []CapabilitySource `json:"sources"`
	Gaps                    []string           `json:"gaps"`
	Digest                  string             `json:"digest"`
}

type historyAccount struct {
	id         string
	status     string
	operations []historyOperation
}

type historyOperation struct {
	accountID  string
	providerID string
	typ        string
	state      string
	effective  time.Time
	payment    Money
	commission *Money
	quantity   *int64 // Instrument pieces, never lots.
	tradeCount int
	pageIndex  int
}

// HistoryCapture retains sensitive raw pages and rows only inside this package.
type HistoryCapture struct {
	summary  HistorySummary
	pages    []RawPage
	accounts []historyAccount
}

func (c HistoryCapture) Summary() HistorySummary {
	s := c.summary
	s.Sources = append([]CapabilitySource(nil), s.Sources...)
	s.Gaps = append([]string(nil), s.Gaps...)
	return s
}
func (HistoryCapture) String() string       { return "HistoryCapture{account_and_operation_data:REDACTED}" }
func (c HistoryCapture) GoString() string   { return c.String() }
func (HistoryCapture) LogValue() slog.Value { return slog.StringValue("HistoryCapture{REDACTED}") }
func (HistoryCapture) MarshalJSON() ([]byte, error) {
	return []byte(`{"state":"REDACTED"}`), nil
}

func historyJSONShape(raw []byte, depth int) error {
	if depth > 8 {
		return ErrUnsafeData
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ErrUnsafeData
	}
	switch trimmed[0] {
	case '{':
		fields, err := objectFields(trimmed)
		if err != nil || len(fields) > 64 {
			return ErrUnsafeData
		}
		for _, value := range fields {
			if historyJSONShape(value, depth+1) != nil {
				return ErrUnsafeData
			}
		}
	case '[':
		var values []json.RawMessage
		if json.Unmarshal(trimmed, &values) != nil || len(values) > 12000 {
			return ErrUnsafeData
		}
		for _, value := range values {
			if historyJSONShape(value, depth+1) != nil {
				return ErrUnsafeData
			}
		}
	default:
		if !json.Valid(trimmed) {
			return ErrUnsafeData
		}
	}
	return nil
}

func historyFieldsOnly(fields map[string]json.RawMessage, allowed ...string) error {
	set := make(map[string]bool, len(allowed))
	for _, key := range allowed {
		set[key] = true
	}
	for key := range fields {
		if !set[key] {
			return ErrUnsafeData
		}
	}
	return nil
}

func historyOperationType(typ string) bool {
	switch typ {
	case "OPERATION_TYPE_INPUT", "OPERATION_TYPE_BOND_TAX", "OPERATION_TYPE_OUTPUT_SECURITIES", "OPERATION_TYPE_OVERNIGHT", "OPERATION_TYPE_TAX", "OPERATION_TYPE_BOND_REPAYMENT_FULL", "OPERATION_TYPE_SELL_CARD", "OPERATION_TYPE_DIVIDEND_TAX", "OPERATION_TYPE_OUTPUT", "OPERATION_TYPE_BOND_REPAYMENT", "OPERATION_TYPE_TAX_CORRECTION", "OPERATION_TYPE_SERVICE_FEE", "OPERATION_TYPE_BENEFIT_TAX", "OPERATION_TYPE_MARGIN_FEE", "OPERATION_TYPE_BUY", "OPERATION_TYPE_BUY_CARD", "OPERATION_TYPE_INPUT_SECURITIES", "OPERATION_TYPE_SELL_MARGIN", "OPERATION_TYPE_BROKER_FEE", "OPERATION_TYPE_BUY_MARGIN", "OPERATION_TYPE_DIVIDEND", "OPERATION_TYPE_SELL", "OPERATION_TYPE_COUPON", "OPERATION_TYPE_SUCCESS_FEE", "OPERATION_TYPE_DIVIDEND_TRANSFER", "OPERATION_TYPE_ACCRUING_VARMARGIN", "OPERATION_TYPE_WRITING_OFF_VARMARGIN", "OPERATION_TYPE_DELIVERY_BUY", "OPERATION_TYPE_DELIVERY_SELL", "OPERATION_TYPE_TRACK_MFEE", "OPERATION_TYPE_TRACK_PFEE", "OPERATION_TYPE_TAX_PROGRESSIVE", "OPERATION_TYPE_BOND_TAX_PROGRESSIVE", "OPERATION_TYPE_DIVIDEND_TAX_PROGRESSIVE", "OPERATION_TYPE_BENEFIT_TAX_PROGRESSIVE", "OPERATION_TYPE_TAX_CORRECTION_PROGRESSIVE", "OPERATION_TYPE_TAX_REPO_PROGRESSIVE", "OPERATION_TYPE_TAX_REPO", "OPERATION_TYPE_TAX_REPO_HOLD", "OPERATION_TYPE_TAX_REPO_REFUND", "OPERATION_TYPE_TAX_REPO_HOLD_PROGRESSIVE", "OPERATION_TYPE_TAX_REPO_REFUND_PROGRESSIVE", "OPERATION_TYPE_DIV_EXT", "OPERATION_TYPE_TAX_CORRECTION_COUPON", "OPERATION_TYPE_CASH_FEE", "OPERATION_TYPE_OUT_FEE", "OPERATION_TYPE_OUT_STAMP_DUTY", "OPERATION_TYPE_OUTPUT_SWIFT", "OPERATION_TYPE_INPUT_SWIFT", "OPERATION_TYPE_OUTPUT_ACQUIRING", "OPERATION_TYPE_INPUT_ACQUIRING", "OPERATION_TYPE_OUTPUT_PENALTY", "OPERATION_TYPE_ADVICE_FEE", "OPERATION_TYPE_TRANS_IIS_BS", "OPERATION_TYPE_TRANS_BS_BS", "OPERATION_TYPE_OUT_MULTI", "OPERATION_TYPE_INP_MULTI", "OPERATION_TYPE_OVER_PLACEMENT", "OPERATION_TYPE_OVER_COM", "OPERATION_TYPE_OVER_INCOME", "OPERATION_TYPE_OPTION_EXPIRATION", "OPERATION_TYPE_FUTURE_EXPIRATION", "OPERATION_TYPE_OTHER_FEE", "OPERATION_TYPE_OTHER", "OPERATION_TYPE_DFA_REDEMPTION", "OPERATION_TYPE_PRIMARY_ORDER", "OPERATION_TYPE_FUNDING":
		return true
	default:
		return false
	}
}

func historyOptionalMoney(fields map[string]json.RawMessage, key string) (*Money, error) {
	if len(fields[key]) == 0 {
		return nil, nil
	}
	m, err := parseMoney(fields[key])
	if err != nil {
		return nil, ErrUnsafeData
	}
	return &m, nil
}

func historyQuotation(raw json.RawMessage) error {
	fields, err := objectFields(raw)
	if err != nil || historyFieldsOnly(fields, "units", "nano") != nil {
		return ErrUnsafeData
	}
	if _, err := parseInt(fields["units"]); err != nil {
		return ErrUnsafeData
	}
	nano, err := parseInt(fields["nano"])
	if err != nil || nano <= -1_000_000_000 || nano >= 1_000_000_000 {
		return ErrUnsafeData
	}
	return nil
}

func historySafeID(id string) bool {
	if len(id) == 0 || len(id) > 256 {
		return false
	}
	for _, c := range id {
		if c <= ' ' || c > '~' {
			return false
		}
	}
	return true
}

func historyPage(raw []byte, accountID string, retrieved time.Time, pageIndex int) ([]historyOperation, bool, string, error) {
	if historyJSONShape(raw, 0) != nil {
		return nil, false, "", ErrUnsafeData
	}
	fields, err := objectFields(raw)
	if err != nil || historyFieldsOnly(fields, "items", "hasNext", "nextCursor") != nil {
		return nil, false, "", ErrUnsafeData
	}
	hasNext, err := requiredBool(fields, "hasNext")
	if err != nil {
		return nil, false, "", ErrUnsafeData
	}
	items, err := requiredArray(fields, "items", historyPageLimit)
	if err != nil || (hasNext && len(items) == 0) {
		return nil, false, "", ErrUnsafeData
	}
	var next string
	if len(fields["nextCursor"]) != 0 {
		if json.Unmarshal(fields["nextCursor"], &next) != nil {
			return nil, false, "", ErrUnsafeData
		}
	}
	if (hasNext && !historySafeID(next)) || (!hasNext && next != "") {
		return nil, false, "", ErrUnsafeData
	}
	out := make([]historyOperation, 0, len(items))
	for _, row := range items {
		fields, err := objectFields(row)
		if err != nil || historyFieldsOnly(fields, "brokerAccountId", "id", "parentOperationId", "cursor", "name", "date", "type", "description", "state", "instrumentUid", "figi", "positionUid", "assetUid", "instrumentType", "instrumentKind", "ticker", "classCode", "currency", "payment", "price", "commission", "yield", "yieldRelative", "quantity", "quantityRest", "quantityDone", "tradesInfo", "childOperations", "accruedInt", "cancelDateTime", "cancelReason") != nil {
			return nil, false, "", ErrUnsafeData
		}
		account, e1 := requiredString(fields, "brokerAccountId")
		id, e2 := requiredString(fields, "id")
		typ, e3 := requiredString(fields, "type")
		state, e4 := requiredString(fields, "state")
		dateText, e5 := requiredString(fields, "date")
		date, e6 := time.Parse(time.RFC3339Nano, dateText)
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil || e6 != nil || account != accountID || !historySafeID(id) || !historyOperationType(typ) || (state != "OPERATION_STATE_EXECUTED" && state != "OPERATION_STATE_CANCELED" && state != "OPERATION_STATE_PROGRESS") || date.After(retrieved) {
			return nil, false, "", ErrUnsafeData
		}
		if len(fields["payment"]) == 0 || bytes.Equal(fields["payment"], []byte("null")) {
			return nil, false, "", ErrUnsafeData
		}
		payment, err := parseMoney(fields["payment"])
		if err != nil {
			return nil, false, "", ErrUnsafeData
		}
		op := historyOperation{accountID: accountID, providerID: id, typ: typ, state: state, effective: date.UTC(), payment: payment, pageIndex: pageIndex}
		for _, name := range []string{"price", "commission", "yield", "accruedInt"} {
			money, err := historyOptionalMoney(fields, name)
			if err != nil {
				return nil, false, "", ErrUnsafeData
			}
			if name == "commission" {
				op.commission = money
			}
		}
		if len(fields["yieldRelative"]) != 0 && historyQuotation(fields["yieldRelative"]) != nil {
			return nil, false, "", ErrUnsafeData
		}
		if len(fields["quantity"]) != 0 {
			quantity, err := parseInt(fields["quantity"])
			if err != nil || quantity < 0 {
				return nil, false, "", ErrUnsafeData
			}
			op.quantity = &quantity
		}
		for _, name := range []string{"quantityRest", "quantityDone"} {
			if len(fields[name]) != 0 {
				quantity, err := parseInt(fields[name])
				if err != nil || quantity < 0 {
					return nil, false, "", ErrUnsafeData
				}
			}
		}
		if len(fields["cancelDateTime"]) != 0 {
			text, err := requiredString(fields, "cancelDateTime")
			if err != nil {
				return nil, false, "", ErrUnsafeData
			}
			cancelled, err := time.Parse(time.RFC3339Nano, text)
			if err != nil || cancelled.After(retrieved) {
				return nil, false, "", ErrUnsafeData
			}
		}
		if typ == "OPERATION_TYPE_BUY" || typ == "OPERATION_TYPE_SELL" {
			uid, err := requiredString(fields, "instrumentUid")
			if err != nil || !historySafeID(uid) || op.quantity == nil {
				return nil, false, "", ErrUnsafeData
			}
		}
		if len(fields["tradesInfo"]) != 0 {
			tradeInfo, err := objectFields(fields["tradesInfo"])
			if err != nil || historyFieldsOnly(tradeInfo, "trades") != nil {
				return nil, false, "", ErrUnsafeData
			}
			trades, err := requiredArray(tradeInfo, "trades", 100)
			if err != nil {
				return nil, false, "", ErrUnsafeData
			}
			for _, trade := range trades {
				tradeFields, err := objectFields(trade)
				if err != nil || historyFieldsOnly(tradeFields, "num", "date", "quantity", "price", "yield", "yieldRelative") != nil {
					return nil, false, "", ErrUnsafeData
				}
				tradeID, e1 := requiredString(tradeFields, "num")
				tradeDate, e2 := requiredString(tradeFields, "date")
				tradeTime, e3 := time.Parse(time.RFC3339Nano, tradeDate)
				pieces, e4 := parseInt(tradeFields["quantity"])
				_, e5 := parseMoney(tradeFields["price"])
				if e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil || !historySafeID(tradeID) || pieces <= 0 || tradeTime.After(retrieved) {
					return nil, false, "", ErrUnsafeData
				}
				if _, err := historyOptionalMoney(tradeFields, "yield"); err != nil {
					return nil, false, "", ErrUnsafeData
				}
				if len(tradeFields["yieldRelative"]) != 0 && historyQuotation(tradeFields["yieldRelative"]) != nil {
					return nil, false, "", ErrUnsafeData
				}
			}
			op.tradeCount = len(trades)
		}
		if len(fields["childOperations"]) != 0 {
			children, err := requiredArray(fields, "childOperations", 100)
			if err != nil {
				return nil, false, "", ErrUnsafeData
			}
			for _, child := range children {
				childFields, err := objectFields(child)
				if err != nil || historyFieldsOnly(childFields, "instrumentUid", "payment") != nil {
					return nil, false, "", ErrUnsafeData
				}
				if _, err := parseMoney(childFields["payment"]); err != nil {
					return nil, false, "", ErrUnsafeData
				}
			}
		}
		out = append(out, op)
	}
	return out, hasNext, next, nil
}

// CollectHistory is a mock-tested transport contract, not broker-report reconciliation.
func (a *ReadOnlyAdapter) CollectHistory(ctx context.Context, roster CapabilityRoster) (HistoryCapture, error) {
	if a == nil || a.probe == nil || a.clock == nil || a.auth == nil {
		return HistoryCapture{}, ErrReadOnlyDisabled
	}
	expected, err := validatedRoster(roster)
	if err != nil {
		return HistoryCapture{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	ctx, err = a.pinCredential(ctx)
	if err != nil {
		return HistoryCapture{}, err
	}
	start := a.clock().UTC()
	rosterPage, err := a.probe.post(ctx, accountsPath, "", "", map[string]string{"status": "ACCOUNT_STATUS_ALL"})
	if err != nil {
		return HistoryCapture{}, sanitizedReadError(err)
	}
	if historyJSONShape(rosterPage.raw, 0) != nil {
		return HistoryCapture{}, ErrReadOnlyUnsafe
	}
	open, closed, excluded, err := capabilityAccounts(rosterPage.raw, expected)
	if err != nil {
		return HistoryCapture{}, ErrReadOnlyUnsafe
	}
	fields, err := objectFields(rosterPage.raw)
	if err != nil || historyFieldsOnly(fields, "accounts") != nil {
		return HistoryCapture{}, ErrReadOnlyUnsafe
	}
	ids := make([]string, 0, len(expected))
	for id := range expected {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	capture := HistoryCapture{pages: []RawPage{rosterPage}, accounts: make([]historyAccount, 0, len(ids))}
	totalBytes := len(rosterPage.raw)
	lastRetrieved := rosterPage.RetrievedAt
	seenIDs := map[string]bool{}
	summary := HistorySummary{Version: HistoryVersion, Mode: ReadOnlyContractMode, State: "BOUNDED_TOKEN_VISIBLE_PAGES_COLLECTED", CoverageState: "COVERAGE_UNKNOWN", OpenOrdinaryCount: open, ClosedOrdinaryCount: closed, ExcludedOtherCount: excluded, ExpectedRosterMatched: true,
		Gaps:    []string{"ALL_OWNER_ACCOUNTS_UNPROVEN_TOKEN_SCOPE", "BROKER_REPORT_AND_OPENING_BALANCE_REQUIRED", "CLOSED_HISTORY_UNVERIFIED", "CORPORATE_ACTION_HISTORY_MAY_BE_INCOMPLETE", "MUTABLE_PROVIDER_IDS_NOT_EVENT_IDENTITY", "NO_SOURCE_PUBLICATION_TIME", "LIVE_RESPONSE_DEFAULTS_UNVERIFIED", "ACCOUNT_NUMBER_BINDING_UNVERIFIED", "OVERNIGHT_FLAG_SEMANTICS_UNVERIFIED", "OPERATION_TYPES_UNNORMALIZED_FOR_LEDGER"},
		Sources: []CapabilitySource{sourceFor(rosterPage)}}
	for _, id := range ids {
		account := historyAccount{id: id, status: expected[id]}
		cursor := ""
		seenCursors := map[string]bool{}
		completed := false
		for pageIndex := 0; pageIndex < maxHistoryPerAccount; pageIndex++ {
			if seenCursors[cursor] || len(capture.pages) >= maxHistoryPages {
				return HistoryCapture{}, ErrReadOnlyUnsafe
			}
			seenCursors[cursor] = true
			body := map[string]any{"accountId": id, "limit": historyPageLimit, "withoutCommissions": false, "withoutTrades": false, "withoutOvernights": false}
			if cursor != "" {
				body["cursor"] = cursor
			}
			page, err := a.probe.post(ctx, operationsPath, id, cursor, body)
			if err != nil {
				return HistoryCapture{}, sanitizedReadError(err)
			}
			if page.RetrievedAt.Before(lastRetrieved) || totalBytes+len(page.raw) > maxHistoryRawBytes {
				return HistoryCapture{}, ErrReadOnlyUnsafe
			}
			lastRetrieved = page.RetrievedAt
			totalBytes += len(page.raw)
			items, hasNext, next, err := historyPage(page.raw, id, page.RetrievedAt, len(capture.pages))
			if err != nil || (hasNext && (seenCursors[next] || next == cursor)) {
				return HistoryCapture{}, ErrReadOnlyUnsafe
			}
			capture.pages = append(capture.pages, page)
			summary.Sources = append(summary.Sources, sourceFor(page))
			summary.OperationPageCount++
			for _, item := range items {
				key := id + "\x00" + item.providerID
				if seenIDs[key] {
					summary.RepeatedProviderIDCount++
				}
				seenIDs[key] = true
				account.operations = append(account.operations, item)
				summary.OperationRowCount++
				if item.typ == "OPERATION_TYPE_BUY_MARGIN" || item.typ == "OPERATION_TYPE_SELL_MARGIN" || item.typ == "OPERATION_TYPE_MARGIN_FEE" || item.typ == "OPERATION_TYPE_ACCRUING_VARMARGIN" || item.typ == "OPERATION_TYPE_WRITING_OFF_VARMARGIN" {
					summary.MarginCreditRowCount++
				}
				switch item.state {
				case "OPERATION_STATE_EXECUTED":
					summary.ExecutedCount++
				case "OPERATION_STATE_CANCELED":
					summary.CanceledCount++
				case "OPERATION_STATE_PROGRESS":
					summary.ProgressCount++
				}
			}
			if !hasNext {
				completed = true
				break
			}
			cursor = next
		}
		if !completed {
			return HistoryCapture{}, ErrReadOnlyUnsafe
		}
		capture.accounts = append(capture.accounts, account)
	}
	if summary.MarginCreditRowCount > 0 {
		summary.Gaps = append(summary.Gaps, "MARGIN_OR_CREDIT_HISTORY_OBSERVED_POLICY_BLOCK")
	}
	summary.AsOf = a.clock().UTC()
	if ctx.Err() != nil {
		return HistoryCapture{}, ErrReadOnlyInterrupted
	}
	if summary.AsOf.Before(start) || summary.AsOf.Sub(start) > 20*time.Second || rosterPage.RetrievedAt.Before(start) || lastRetrieved.After(summary.AsOf) {
		return HistoryCapture{}, ErrReadOnlyUnsafe
	}
	sort.Strings(summary.Gaps)
	canonical, err := json.Marshal(summary)
	if err != nil {
		return HistoryCapture{}, ErrReadOnlyUnsafe
	}
	summary.Digest = digest(canonical)
	capture.summary = summary
	return capture, nil
}

func (s HistorySummary) String() string {
	return "HistorySummary{owner_activity:REDACTED}"
}
func (s HistorySummary) GoString() string     { return s.String() }
func (s HistorySummary) LogValue() slog.Value { return slog.StringValue(s.String()) }
