package tinvest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"time"
)

const CapabilityVersion = "m1h-capability-envelope-v1"

// CapabilityRoster is sensitive in-memory input; callers must not log it.
type CapabilityRoster struct {
	ExpectedOpenIDs   []string
	ExpectedClosedIDs []string
}

func (CapabilityRoster) String() string     { return "CapabilityRoster{account_ids:REDACTED}" }
func (r CapabilityRoster) GoString() string { return r.String() }
func (CapabilityRoster) MarshalJSON() ([]byte, error) {
	return []byte(`{"state":"REDACTED"}`), nil
}

type CapabilitySource struct {
	Method         string    `json:"method"`
	RequestSHA256  string    `json:"request_sha256"`
	ResponseSHA256 string    `json:"response_sha256"`
	RetrievedAt    time.Time `json:"retrieved_at"`
}

// CapabilitySummary contains no raw payload, account ID, name, user ID or token.
type CapabilitySummary struct {
	Version                   string             `json:"version"`
	Mode                      string             `json:"mode"`
	State                     string             `json:"state"`
	CoverageState             string             `json:"coverage_state"`
	AsOf                      time.Time          `json:"as_of"`
	OpenOrdinaryCount         int                `json:"open_ordinary_count"`
	ClosedOrdinaryCount       int                `json:"closed_ordinary_count"`
	ExcludedOtherCount        int                `json:"excluded_other_count"`
	ExpectedRosterMatched     bool               `json:"expected_roster_matched"`
	QualStatusKnown           bool               `json:"qual_status_known"`
	TestAccessKnown           bool               `json:"test_access_known"`
	UnaryQuotaObserved        bool               `json:"unary_quota_observed"`
	UnaryMethodCount          int                `json:"unary_method_count"`
	ZeroQuotaMethodCount      int                `json:"zero_quota_method_count"`
	AllOwnerAccountsKnown     bool               `json:"all_owner_accounts_known"`
	OwnerBondEligibilityKnown bool               `json:"owner_bond_eligibility_known"`
	DecisionReady             bool               `json:"decision_ready"`
	Sources                   []CapabilitySource `json:"sources"`
	Gaps                      []string           `json:"gaps"`
	Digest                    string             `json:"digest"`
}

func validatedRoster(r CapabilityRoster) (map[string]string, error) {
	if len(r.ExpectedOpenIDs) == 0 || len(r.ExpectedOpenIDs)+len(r.ExpectedClosedIDs) > 16 {
		return nil, ErrReadOnlyUnsafe
	}
	want := make(map[string]string, len(r.ExpectedOpenIDs)+len(r.ExpectedClosedIDs))
	for _, group := range []struct {
		ids    []string
		status string
	}{{r.ExpectedOpenIDs, "ACCOUNT_STATUS_OPEN"}, {r.ExpectedClosedIDs, "ACCOUNT_STATUS_CLOSED"}} {
		for _, id := range group.ids {
			if !safeAccountID(id) || want[id] != "" {
				return nil, ErrReadOnlyUnsafe
			}
			want[id] = group.status
		}
	}
	return want, nil
}

func safeAccountID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for _, c := range id {
		if c <= ' ' || c > '~' {
			return false
		}
	}
	return true
}

// objectFields rejects duplicate keys, non-objects and trailing JSON.
func objectFields(raw []byte) (map[string]json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	first, err := d.Token()
	if err != nil || first != json.Delim('{') {
		return nil, ErrUnsafeData
	}
	out := map[string]json.RawMessage{}
	for d.More() {
		keyToken, err := d.Token()
		key, ok := keyToken.(string)
		if err != nil || !ok || len(key) > 128 {
			return nil, ErrUnsafeData
		}
		if _, exists := out[key]; exists {
			return nil, ErrUnsafeData
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return nil, ErrUnsafeData
		}
		out[key] = value
	}
	last, err := d.Token()
	if err != nil || last != json.Delim('}') {
		return nil, ErrUnsafeData
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return nil, ErrUnsafeData
	}
	return out, nil
}

func requiredString(fields map[string]json.RawMessage, key string) (string, error) {
	var value string
	if len(fields[key]) == 0 || json.Unmarshal(fields[key], &value) != nil || value == "" || len(value) > 256 || strings.ContainsAny(value, "\r\n\x00") {
		return "", ErrUnsafeData
	}
	return value, nil
}

func requiredBool(fields map[string]json.RawMessage, key string) (bool, error) {
	if bytes.Equal(fields[key], []byte("true")) {
		return true, nil
	}
	if bytes.Equal(fields[key], []byte("false")) {
		return false, nil
	}
	return false, ErrUnsafeData
}

func requiredArray(fields map[string]json.RawMessage, key string, max int) ([]json.RawMessage, error) {
	var values []json.RawMessage
	if len(fields[key]) == 0 || bytes.Equal(fields[key], []byte("null")) || json.Unmarshal(fields[key], &values) != nil || values == nil || len(values) > max {
		return nil, ErrUnsafeData
	}
	return values, nil
}

func capabilityAccounts(raw []byte, expected map[string]string) (open, closed, excluded int, err error) {
	fields, err := objectFields(raw)
	if err != nil {
		return 0, 0, 0, err
	}
	rows, err := requiredArray(fields, "accounts", 32)
	if err != nil {
		return 0, 0, 0, err
	}
	seen := map[string]bool{}
	for _, row := range rows {
		a, err := objectFields(row)
		if err != nil {
			return 0, 0, 0, err
		}
		id, e1 := requiredString(a, "id")
		typ, e2 := requiredString(a, "type")
		status, e3 := requiredString(a, "status")
		access, e4 := requiredString(a, "accessLevel")
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil || !safeAccountID(id) || seen[id] || access != "ACCOUNT_ACCESS_LEVEL_READ_ONLY" {
			return 0, 0, 0, ErrUnsafeData
		}
		seen[id] = true
		if status != "ACCOUNT_STATUS_OPEN" && status != "ACCOUNT_STATUS_CLOSED" && status != "ACCOUNT_STATUS_NEW" {
			return 0, 0, 0, ErrUnsafeData
		}
		if typ != "ACCOUNT_TYPE_TINKOFF" {
			if !knownExcludedAccountType(typ) {
				return 0, 0, 0, ErrUnsafeData
			}
			if expected[id] != "" {
				return 0, 0, 0, ErrUnsafeData
			}
			excluded++
			continue
		}
		if status == "ACCOUNT_STATUS_NEW" || expected[id] != status {
			return 0, 0, 0, ErrUnsafeData
		}
		if status == "ACCOUNT_STATUS_OPEN" {
			open++
		} else {
			closed++
		}
	}
	if open+closed != len(expected) {
		return 0, 0, 0, ErrUnsafeData
	}
	return open, closed, excluded, nil
}

func knownExcludedAccountType(typ string) bool {
	switch typ {
	case "ACCOUNT_TYPE_TINKOFF_IIS", "ACCOUNT_TYPE_INVEST_BOX", "ACCOUNT_TYPE_INVEST_FUND", "ACCOUNT_TYPE_DEBIT", "ACCOUNT_TYPE_SAVING", "ACCOUNT_TYPE_DFA", "ACCOUNT_TYPE_SHARED_SAVING", "ACCOUNT_TYPE_DEPOSIT", "ACCOUNT_TYPE_OMS", "ACCOUNT_TYPE_OFP_DEPOSIT":
		return true
	default:
		return false
	}
}

func capabilityInfo(raw []byte) (qualified bool, testCount int, err error) {
	fields, err := objectFields(raw)
	if err != nil {
		return false, 0, err
	}
	qualified, err = requiredBool(fields, "qualStatus")
	if err != nil {
		return false, 0, err
	}
	rows, err := requiredArray(fields, "qualifiedForWorkWith", 128)
	if err != nil {
		return false, 0, err
	}
	seen := map[string]bool{}
	for _, row := range rows {
		var label string
		if json.Unmarshal(row, &label) != nil || label == "" || len(label) > 128 || strings.ContainsAny(label, "\r\n\x00") || seen[label] {
			return false, 0, ErrUnsafeData
		}
		seen[label] = true
	}
	return qualified, len(rows), nil
}

func capabilityTariff(raw []byte) (methods, zero int, err error) {
	fields, err := objectFields(raw)
	if err != nil {
		return 0, 0, err
	}
	groups, err := requiredArray(fields, "unaryLimits", 128)
	if err != nil || len(groups) == 0 {
		return 0, 0, ErrUnsafeData
	}
	seen := map[string]bool{}
	for _, group := range groups {
		g, err := objectFields(group)
		if err != nil {
			return 0, 0, err
		}
		minute, e1 := parseInt(g["limitPerMinute"])
		second, e2 := parseInt(g["limitPerSecond"])
		rows, e3 := requiredArray(g, "methods", 256)
		if e1 != nil || e2 != nil || e3 != nil || minute < 0 || second < 0 || minute > 100000 || second > 100000 || len(rows) == 0 {
			return 0, 0, ErrUnsafeData
		}
		for _, row := range rows {
			var method string
			if json.Unmarshal(row, &method) != nil || method == "" || len(method) > 256 || strings.ContainsAny(method, "\r\n\x00") || seen[method] {
				return 0, 0, ErrUnsafeData
			}
			seen[method] = true
			methods++
			if minute == 0 || second == 0 {
				zero++
			}
		}
	}
	return methods, zero, nil
}

func sourceFor(page RawPage) CapabilitySource {
	return CapabilitySource{Method: page.Method, RequestSHA256: page.RequestSHA256, ResponseSHA256: page.ResponseSHA256, RetrievedAt: page.RetrievedAt}
}

// CollectCapabilities is an unactivated read-only contract check, not an owner decision input.
func (a *ReadOnlyAdapter) CollectCapabilities(ctx context.Context, roster CapabilityRoster) (CapabilitySummary, error) {
	if a == nil || a.probe == nil || a.clock == nil {
		return CapabilitySummary{}, ErrReadOnlyDisabled
	}
	expected, err := validatedRoster(roster)
	if err != nil {
		return CapabilitySummary{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	ctx, err = a.pinCredential(ctx)
	if err != nil {
		return CapabilitySummary{}, err
	}
	start := a.clock().UTC()
	pages := make([]RawPage, 0, 3)
	for _, request := range []struct {
		path string
		body any
	}{{accountsPath, map[string]string{"status": "ACCOUNT_STATUS_ALL"}}, {infoPath, map[string]any{}}, {tariffPath, map[string]any{}}} {
		page, err := a.probe.post(ctx, request.path, "", "", request.body)
		if err != nil {
			return CapabilitySummary{}, sanitizedReadError(err)
		}
		pages = append(pages, page)
	}
	completed := a.clock().UTC()
	if ctx.Err() != nil || completed.Before(start) || completed.Sub(start) > 20*time.Second {
		return CapabilitySummary{}, ErrReadOnlyInterrupted
	}
	for _, page := range pages {
		if page.RetrievedAt.Before(start) || page.RetrievedAt.After(completed) || completed.Sub(page.RetrievedAt) > 2*time.Minute {
			return CapabilitySummary{}, ErrReadOnlyUnsafe
		}
	}
	open, closed, excluded, err := capabilityAccounts(pages[0].raw, expected)
	if err != nil {
		return CapabilitySummary{}, ErrReadOnlyUnsafe
	}
	_, _, err = capabilityInfo(pages[1].raw)
	if err != nil {
		return CapabilitySummary{}, ErrReadOnlyUnsafe
	}
	methods, zero, err := capabilityTariff(pages[2].raw)
	if err != nil {
		return CapabilitySummary{}, ErrReadOnlyUnsafe
	}
	summary := CapabilitySummary{
		Version: CapabilityVersion, Mode: ReadOnlyContractMode, State: "TOKEN_VISIBLE_ROSTER_MATCHED", CoverageState: "COVERAGE_UNKNOWN", AsOf: completed,
		OpenOrdinaryCount: open, ClosedOrdinaryCount: closed, ExcludedOtherCount: excluded, ExpectedRosterMatched: true,
		QualStatusKnown: true, TestAccessKnown: true,
		UnaryQuotaObserved: true, UnaryMethodCount: methods, ZeroQuotaMethodCount: zero,
		Sources: []CapabilitySource{sourceFor(pages[0]), sourceFor(pages[1]), sourceFor(pages[2])},
		Gaps:    []string{"ALL_OWNER_ACCOUNTS_UNPROVEN_TOKEN_SCOPE", "CLOSED_ACCOUNT_HISTORY_UNVERIFIED", "USER_QUALIFICATION_NOT_BOND_ELIGIBILITY", "DYNAMIC_QUOTA_NOT_PACING_GUARANTEE", "METHOD_QUOTA_COVERAGE_UNVERIFIED", "NO_SOURCE_PUBLICATION_TIME", "LIVE_RESPONSE_COMPATIBILITY_UNVERIFIED"},
	}
	if zero > 0 {
		summary.Gaps = append(summary.Gaps, "ZERO_OBSERVED_UNARY_QUOTA")
	}
	// The method and gap order make the diagnostic digest reproducible.
	sort.Strings(summary.Gaps)
	canonical, err := json.Marshal(summary)
	if err != nil {
		return CapabilitySummary{}, ErrReadOnlyUnsafe
	}
	summary.Digest = digest(canonical)
	return summary, nil
}
