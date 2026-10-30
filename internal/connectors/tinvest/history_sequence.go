package tinvest

import (
	"context"
	"encoding/json"
	"log/slog"
	"sort"
	"sync"
	"time"
)

const HistorySequenceVersion = "m1l-synthetic-history-sequence-v1"

// historySequence is an in-process fixture seam; it never publishes owner history.
type historySequence struct {
	mu             sync.Mutex
	adapter        *ReadOnlyAdapter
	fixtureVersion string
	expected       map[string]string
	ids            []string
	token          string
	startedAt      time.Time
	wallDeadline   time.Time
	lastRetrieved  time.Time
	rosterHash     string
	state          string
	needsRecheck   bool
	responses      int
	rawBytes       int
	accountIndex   int
	accountPages   int
	operationPages int
	cursor         string
	seenCursors    map[string]bool
	current        historyAccount
	open           int
	closed         int
	excluded       int
	capture        HistoryCapture
	pageSeals      []string
}

func (*historySequence) String() string               { return "historySequence{owner_activity:REDACTED}" }
func (s *historySequence) GoString() string           { return s.String() }
func (s *historySequence) LogValue() slog.Value       { return slog.StringValue(s.String()) }
func (*historySequence) MarshalJSON() ([]byte, error) { return []byte(`{"state":"REDACTED"}`), nil }

func newHistorySequence(ctx context.Context, adapter *ReadOnlyAdapter, roster CapabilityRoster, fixtureVersion string) (*historySequence, error) {
	if adapter == nil || !adapter.fixtureInjected || adapter.probe == nil || adapter.auth == nil || adapter.clock == nil || fixtureVersion != HistorySequenceVersion {
		return nil, ErrReadOnlyDisabled
	}
	expected, err := validatedRoster(roster)
	if err != nil {
		return nil, err
	}
	pinned, err := adapter.pinCredential(ctx)
	if err != nil {
		return nil, err
	}
	credential := pinned.Value(pinnedCredentialKey{}).(pinnedCredential)
	ids := make([]string, 0, len(expected))
	for id := range expected {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return &historySequence{adapter: adapter, fixtureVersion: fixtureVersion, expected: expected, ids: ids, token: credential.token, startedAt: adapter.clock().UTC(), wallDeadline: time.Now().Add(20 * time.Second), state: "BUILDING", seenCursors: make(map[string]bool)}, nil
}

func (s *historySequence) fail() error {
	s.state = "FAILED"
	s.token = ""
	s.capture = HistoryCapture{}
	s.pageSeals = nil
	s.current = historyAccount{}
	return ErrReadOnlyUnsafe
}

func (s *historySequence) interrupted() error {
	if s.rosterHash != "" {
		s.needsRecheck = true
	}
	return ErrReadOnlyInterrupted
}

func (s *historySequence) validCheckpoint() bool {
	if len(s.pageSeals) != len(s.capture.pages) || s.fixtureVersion != HistorySequenceVersion {
		return false
	}
	for i, page := range s.capture.pages {
		if page.ResponseSHA256 != digest(page.raw) || page.RetrievedAt.Before(s.startedAt) || page.RetrievedAt.After(s.lastRetrieved) || s.pageSeals[i] != sequencePageSeal(page) {
			return false
		}
	}
	return true
}

func sequencePageSeal(page RawPage) string {
	metadata, _ := json.Marshal(page)
	return digest(append([]byte(HistorySequenceVersion+"\n"+HistoryVersion+"\n"), metadata...))
}

func (s *historySequence) fetch(ctx context.Context, path, account, cursor string, body any) (RawPage, error) {
	if s.responses >= maxHistoryPages || time.Now().After(s.wallDeadline) {
		return RawPage{}, s.fail()
	}
	requestCtx, cancel := context.WithDeadline(context.WithValue(ctx, pinnedCredentialKey{}, pinnedCredential{token: s.token}), s.wallDeadline)
	defer cancel()
	page, err := s.adapter.probe.post(requestCtx, path, account, cursor, body)
	if err != nil {
		if ctx.Err() != nil {
			return RawPage{}, s.interrupted()
		}
		if requestCtx.Err() != nil {
			return RawPage{}, s.fail()
		}
		failure := sanitizedReadError(err)
		s.fail()
		return RawPage{}, failure
	}
	if page.RetrievedAt.Before(s.startedAt) || (!s.lastRetrieved.IsZero() && page.RetrievedAt.Before(s.lastRetrieved)) || s.rawBytes+len(page.raw) > maxHistoryRawBytes {
		return RawPage{}, s.fail()
	}
	s.responses++
	s.rawBytes += len(page.raw)
	s.lastRetrieved = page.RetrievedAt
	if ctx.Err() != nil {
		return RawPage{}, s.interrupted()
	}
	return page, nil
}

// step fetches at most one fixture response and commits it only after validation.
func (s *historySequence) step(ctx context.Context, fixtureVersion string) (bool, error) {
	if s == nil {
		return false, ErrReadOnlyDisabled
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != "BUILDING" && s.state != "COMPLETE" {
		return false, ErrReadOnlyUnsafe
	}
	if fixtureVersion != HistorySequenceVersion || !s.validCheckpoint() || s.adapter == nil || !s.adapter.fixtureInjected {
		return false, s.fail()
	}
	if s.state == "COMPLETE" {
		return true, nil
	}
	if ctx.Err() != nil {
		return false, s.interrupted()
	}
	if s.rosterHash == "" || s.needsRecheck {
		page, err := s.fetch(ctx, accountsPath, "", "", map[string]string{"status": "ACCOUNT_STATUS_ALL"})
		if err != nil {
			return false, err
		}
		if historyJSONShape(page.raw, 0) != nil {
			return false, s.fail()
		}
		open, closed, excluded, err := capabilityAccounts(page.raw, s.expected)
		if err != nil {
			return false, s.fail()
		}
		fields, err := objectFields(page.raw)
		if err != nil || historyFieldsOnly(fields, "accounts") != nil {
			return false, s.fail()
		}
		if s.rosterHash != "" && page.ResponseSHA256 != s.rosterHash {
			return false, s.fail()
		}
		if s.rosterHash == "" {
			s.rosterHash, s.open, s.closed, s.excluded = page.ResponseSHA256, open, closed, excluded
			s.current = historyAccount{id: s.ids[0], status: s.expected[s.ids[0]]}
		}
		s.capture.pages = append(s.capture.pages, page)
		s.pageSeals = append(s.pageSeals, sequencePageSeal(page))
		s.needsRecheck = false
		return false, nil
	}
	if s.accountIndex == len(s.ids) {
		return s.finish(ctx)
	}
	if s.accountIndex > len(s.ids) || s.accountPages >= maxHistoryPerAccount || s.seenCursors[s.cursor] {
		return false, s.fail()
	}
	id := s.ids[s.accountIndex]
	body := map[string]any{"accountId": id, "limit": historyPageLimit, "withoutCommissions": false, "withoutTrades": false, "withoutOvernights": false}
	if s.cursor != "" {
		body["cursor"] = s.cursor
	}
	page, err := s.fetch(ctx, operationsPath, id, s.cursor, body)
	if err != nil {
		return false, err
	}
	items, hasNext, next, err := historyPage(page.raw, id, page.RetrievedAt, len(s.capture.pages))
	if err != nil || hasNext && (next == s.cursor || s.seenCursors[next]) {
		return false, s.fail()
	}
	if ctx.Err() != nil {
		return false, s.interrupted()
	}
	s.seenCursors[s.cursor] = true
	s.capture.pages = append(s.capture.pages, page)
	s.pageSeals = append(s.pageSeals, sequencePageSeal(page))
	s.current.operations = append(s.current.operations, items...)
	s.operationPages++
	s.accountPages++
	if hasNext {
		s.cursor = next
		return false, nil
	}
	s.capture.accounts = append(s.capture.accounts, s.current)
	s.accountIndex++
	s.accountPages = 0
	s.cursor = ""
	s.seenCursors = make(map[string]bool)
	if s.accountIndex < len(s.ids) {
		s.current = historyAccount{id: s.ids[s.accountIndex], status: s.expected[s.ids[s.accountIndex]]}
		return false, nil
	}
	return s.finish(ctx)
}

func (s *historySequence) finish(ctx context.Context) (bool, error) {
	if s.accountIndex != len(s.ids) || len(s.capture.accounts) != len(s.ids) || s.accountPages != 0 || s.cursor != "" {
		return false, s.fail()
	}
	if ctx.Err() != nil {
		return false, s.interrupted()
	}
	asOf := s.adapter.clock().UTC()
	if ctx.Err() != nil {
		return false, s.interrupted()
	}
	if asOf.Before(s.lastRetrieved) || asOf.Sub(s.startedAt) > 20*time.Second || time.Now().After(s.wallDeadline) {
		return false, s.fail()
	}
	s.complete(asOf)
	return true, nil
}

func (s *historySequence) complete(asOf time.Time) {
	summary := HistorySummary{Version: HistorySequenceVersion, Mode: ReadOnlyContractMode, State: "BOUNDED_FIXTURE_HISTORY_COLLECTED", CoverageState: "COVERAGE_UNKNOWN", AsOf: asOf, OpenOrdinaryCount: s.open, ClosedOrdinaryCount: s.closed, ExcludedOtherCount: s.excluded, OperationPageCount: s.operationPages, ExpectedRosterMatched: true,
		Gaps: []string{"ALL_OWNER_ACCOUNTS_UNPROVEN_TOKEN_SCOPE", "BROKER_REPORT_AND_OPENING_BALANCE_REQUIRED", "CLOSED_HISTORY_UNVERIFIED", "CORPORATE_ACTION_HISTORY_MAY_BE_INCOMPLETE", "MUTABLE_PROVIDER_IDS_NOT_EVENT_IDENTITY", "NO_SOURCE_PUBLICATION_TIME", "FIXTURE_SEQUENCE_NOT_ATOMIC_PROVIDER_SNAPSHOT", "NO_DURABLE_OWNER_HISTORY_CHECKPOINT"}}
	for _, page := range s.capture.pages {
		summary.Sources = append(summary.Sources, sourceFor(page))
	}
	seen := map[string]bool{}
	for _, account := range s.capture.accounts {
		for _, item := range account.operations {
			key := account.id + "\x00" + item.providerID
			if seen[key] {
				summary.RepeatedProviderIDCount++
			}
			seen[key] = true
			summary.OperationRowCount++
			switch item.state {
			case "OPERATION_STATE_EXECUTED":
				summary.ExecutedCount++
			case "OPERATION_STATE_CANCELED":
				summary.CanceledCount++
			case "OPERATION_STATE_PROGRESS":
				summary.ProgressCount++
			}
			if item.typ == "OPERATION_TYPE_BUY_MARGIN" || item.typ == "OPERATION_TYPE_SELL_MARGIN" || item.typ == "OPERATION_TYPE_MARGIN_FEE" || item.typ == "OPERATION_TYPE_ACCRUING_VARMARGIN" || item.typ == "OPERATION_TYPE_WRITING_OFF_VARMARGIN" {
				summary.MarginCreditRowCount++
			}
		}
	}
	if summary.MarginCreditRowCount > 0 {
		summary.Gaps = append(summary.Gaps, "MARGIN_OR_CREDIT_HISTORY_OBSERVED_POLICY_BLOCK")
	}
	sort.Strings(summary.Gaps)
	encoded, _ := json.Marshal(summary)
	summary.Digest = digest(encoded)
	s.capture.summary = summary
	s.state = "COMPLETE"
	s.token = ""
}

func (s *historySequence) summary() HistorySummary {
	if s == nil {
		return HistorySummary{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state == "COMPLETE" {
		if !s.validCheckpoint() {
			return HistorySummary{Version: HistorySequenceVersion, Mode: ReadOnlyContractMode, State: "INTEGRITY_FAILED", CoverageState: "COVERAGE_UNKNOWN", Gaps: []string{"FIXTURE_CAPTURE_INTEGRITY_FAILED"}}
		}
		return s.capture.Summary()
	}
	return HistorySummary{Version: HistorySequenceVersion, Mode: ReadOnlyContractMode, State: s.state, CoverageState: "COVERAGE_UNKNOWN", Gaps: []string{"FIXTURE_CAPTURE_INCOMPLETE"}}
}

// observationsAt is only a retrieval-time fixture view, never a historical backtest.
func (s *historySequence) observationsAt(cutoff time.Time) ([]historyOperation, error) {
	if s == nil {
		return nil, ErrReadOnlyDisabled
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != "COMPLETE" || !s.validCheckpoint() || cutoff.IsZero() || cutoff.After(s.capture.summary.AsOf) {
		return nil, ErrReadOnlyUnsafe
	}
	var out []historyOperation
	for _, account := range s.capture.accounts {
		for _, item := range account.operations {
			if !s.capture.pages[item.pageIndex].RetrievedAt.After(cutoff) {
				copyItem := item
				if item.quantity != nil {
					q := *item.quantity
					copyItem.quantity = &q
				}
				if item.commission != nil {
					money := *item.commission
					copyItem.commission = &money
				}
				out = append(out, copyItem)
			}
		}
	}
	return out, nil
}
