// Package coverage checks a bounded, offline T-Invest-shaped synthetic capture.
// It reports fixture collection only, never owner or market completeness.
package coverage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/sigaziev/bond-screener/internal/connectors/tinvest"
)

const Version = 1
const Mode = "OFFLINE_SYNTHETIC_COVERAGE_PROBE"

var ErrIncomplete = errors.New("synthetic coverage collection incomplete")

type Summary struct {
	SchemaVersion             int       `json:"schema_version"`
	Mode                      string    `json:"mode"`
	State                     string    `json:"state"`
	AsOf                      time.Time `json:"as_of"`
	ManifestSHA256            string    `json:"manifest_sha256"`
	BoundedCollectionComplete bool      `json:"bounded_collection_complete"`
	AllOwnerAccountsKnown     bool      `json:"all_owner_accounts_known"`
	OwnerEligibilityKnown     bool      `json:"owner_eligibility_known"`
	DecisionReady             bool      `json:"decision_ready"`
	AccountCount              int       `json:"account_count"`
	AccountSourceCount        int       `json:"account_source_count"`
	OperationPageCount        int       `json:"operation_page_count"`
	OperationCount            int       `json:"operation_count"`
	RepeatedMutableIDCount    int       `json:"repeated_mutable_id_count"`
	ConflictingMutableIDCount int       `json:"conflicting_mutable_id_count"`
	CancelledOperationCount   int       `json:"cancelled_operation_count"`
	ProgressOperationCount    int       `json:"progress_operation_count"`
	CashCurrencyCount         int       `json:"cash_currency_count"`
	PositionCount             int       `json:"position_count"`
	PendingOrderCount         int       `json:"pending_order_count"`
	BaseBondCount             int       `json:"base_bond_count"`
	AllBondCount              int       `json:"all_bond_count"`
	DetailedBondCount         int       `json:"detailed_bond_count"`
	CouponObservationCount    int       `json:"coupon_observation_count"`
	BondEventCount            int       `json:"bond_event_count"`
	AccruedObservationCount   int       `json:"accrued_observation_count"`
	RawPageCount              int       `json:"raw_page_count"`
	Attempts                  int       `json:"attempts"`
	PublicationQuality        string    `json:"publication_quality"`
	PositionQuantityUnit      string    `json:"position_quantity_unit"`
	OrderQuantityUnit         string    `json:"order_quantity_unit"`
	BondQuoteUnit             string    `json:"bond_quote_unit"`
	CashUnit                  string    `json:"cash_unit"`
	Gaps                      []string  `json:"gaps"`
}

type pageRef struct {
	RequestSHA256, ResponseSHA256 string
	RetrievedAt                   time.Time
}

type source struct {
	Scope, Resource string
	Pages           []pageRef
}

// manifest is deliberately in-memory and contains only opaque scopes and hashes.
type manifest struct {
	Version                     int
	Mode                        string
	AsOf                        time.Time
	Sources                     []source
	AccountCount                int
	BaseUIDSHA256, AllUIDSHA256 string
	SelectedUIDSHA256           string
}

type collector interface {
	Collect(context.Context, time.Time, time.Duration) (tinvest.Snapshot, error)
	CollectBondMarket(context.Context, string, time.Time, time.Time, time.Time, time.Duration) (tinvest.BondMarketSnapshot, error)
}

func digest(data []byte) string { h := sha256.Sum256(data); return hex.EncodeToString(h[:]) }

func category(err error) string {
	if errors.Is(err, tinvest.ErrRateLimited) {
		return "RATE_LIMITED"
	}
	if errors.Is(err, tinvest.ErrUnsafeData) {
		return "UNSAFE_OR_INCOMPLETE_RESPONSE"
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "INTERRUPTED"
	}
	return "SOURCE_UNAVAILABLE"
}

// capture retries only a 429, restarting the whole bounded cycle. It has no checkpoint.
func capture(ctx context.Context, p collector, asOf time.Time, expectedAccounts int) (Summary, error) {
	if p == nil || asOf.IsZero() || expectedAccounts < 2 || expectedAccounts > 16 {
		return Summary{}, ErrIncomplete
	}
	for attempt := 1; attempt <= 2; attempt++ {
		if err := ctx.Err(); err != nil {
			return Summary{}, fmt.Errorf("%w: INTERRUPTED", ErrIncomplete)
		}
		accounts, err := p.Collect(ctx, asOf, 2*time.Minute)
		if err == nil {
			bond, detailErr := p.CollectBondMarket(ctx, "synthetic-bond-1", asOf, asOf.Add(-24*time.Hour), time.Date(2027, 12, 31, 0, 0, 0, 0, time.UTC), 2*time.Minute)
			if detailErr == nil {
				summary, validationErr := summarize(accounts, bond, expectedAccounts)
				if validationErr != nil {
					return Summary{}, ErrIncomplete
				}
				summary.Attempts = attempt
				return summary, nil
			}
			err = detailErr
		}
		if errors.Is(err, tinvest.ErrRateLimited) && attempt < 2 {
			continue
		}
		return Summary{}, fmt.Errorf("%w: %s", ErrIncomplete, category(err))
	}
	return Summary{}, ErrIncomplete
}

func pageResource(method string) string {
	switch {
	case strings.HasSuffix(method, "/GetAccounts"):
		return "accounts"
	case strings.HasSuffix(method, "/GetPositions"):
		return "positions"
	case strings.HasSuffix(method, "/GetOrders"):
		return "orders"
	case strings.HasSuffix(method, "/GetOperationsByCursor"):
		return "operations"
	case strings.HasSuffix(method, "/Bonds"):
		return "bonds"
	case strings.HasSuffix(method, "/BondBy"):
		return "bond_by"
	case strings.HasSuffix(method, "/GetBondCoupons"):
		return "coupons"
	case strings.HasSuffix(method, "/GetBondEvents"):
		return "bond_events"
	case strings.HasSuffix(method, "/GetAccruedInterests"):
		return "accrued"
	case strings.HasSuffix(method, "/GetOrderBook"):
		return "order_book"
	case strings.HasSuffix(method, "/GetTradingStatus"):
		return "trading_status"
	default:
		return ""
	}
}

func summarize(accounts tinvest.Snapshot, bond tinvest.BondMarketSnapshot, expectedAccounts int) (Summary, error) {
	return summarizeWithMode(accounts, bond, expectedAccounts, Mode)
}

// summarizeReadOnly runs only after the caller has verified the roster.
func summarizeReadOnly(accounts tinvest.Snapshot, bond tinvest.BondMarketSnapshot, expectedAccounts int) (Summary, error) {
	return summarizeWithMode(accounts, bond, expectedAccounts, tinvest.ReadOnlyContractMode)
}

func summarizeWithMode(accounts tinvest.Snapshot, bond tinvest.BondMarketSnapshot, expectedAccounts int, outputMode string) (Summary, error) {
	validMode := outputMode == Mode && accounts.Mode == "OFFLINE_LOOPBACK_CONTRACT_PROBE" && bond.Mode == "OFFLINE_LOOPBACK_BOND_MARKET_PROBE" || outputMode == tinvest.ReadOnlyContractMode && accounts.Mode == tinvest.ReadOnlyContractMode && bond.Mode == tinvest.ReadOnlyContractMode
	if !validMode || !accounts.IntegrityOK() || !bond.IntegrityOK() || accounts.SchemaVersion != tinvest.SchemaVersion || bond.SchemaVersion != tinvest.BondMarketSchemaVersion || accounts.DecisionReady || bond.DecisionReady || !accounts.AsOf.Equal(bond.AsOf) || len(accounts.Accounts) != expectedAccounts || bond.Bond.UID != bond.SelectedUID || bond.Bond.UID == "" || bond.Bond.Lot <= 0 || len(bond.BaseUIDs) != bond.BaseCount || len(bond.AllUIDs) != bond.AllCount || len(bond.RawPages) != 8 {
		return Summary{}, ErrIncomplete
	}
	scopes := make(map[string]string, len(accounts.Accounts))
	ids := make([]string, 0, len(accounts.Accounts))
	for _, state := range accounts.Accounts {
		if state.Account.ID == "" || state.Account.Type != "ACCOUNT_TYPE_TINKOFF" || state.Account.Status != "ACCOUNT_STATUS_OPEN" || (state.Account.AccessLevel != "ACCOUNT_ACCESS_LEVEL_READ_ONLY" && state.Account.AccessLevel != "ACCOUNT_ACCESS_LEVEL_FULL_ACCESS") {
			return Summary{}, ErrIncomplete
		}
		if outputMode == tinvest.ReadOnlyContractMode && state.Account.AccessLevel != "ACCOUNT_ACCESS_LEVEL_READ_ONLY" {
			return Summary{}, ErrIncomplete
		}
		if _, ok := scopes[state.Account.ID]; ok {
			return Summary{}, ErrIncomplete
		}
		ids = append(ids, state.Account.ID)
	}
	sort.Strings(ids)
	for i, id := range ids {
		scopes[id] = fmt.Sprintf("account-%d", i+1)
	}
	s := Summary{SchemaVersion: Version, Mode: outputMode, State: "COVERAGE_UNKNOWN", AsOf: accounts.AsOf.UTC(), BoundedCollectionComplete: true, AccountCount: len(ids), BaseBondCount: bond.BaseCount, AllBondCount: bond.AllCount, DetailedBondCount: 1, CouponObservationCount: len(bond.Coupons), BondEventCount: len(bond.Events), AccruedObservationCount: len(bond.Accrued), PublicationQuality: "UNKNOWN_RETRIEVAL_ONLY", PositionQuantityUnit: "PIECES", OrderQuantityUnit: "LOTS", BondQuoteUnit: "PERCENT_CURRENT_NOMINAL_PER_PIECE", CashUnit: "SOURCE_CURRENCY_INTEGER_KOPECKS"}
	gapSet := map[string]bool{"SYNTHETIC_ONLY": true, "TOKEN_SCOPED_ACCOUNT_ROSTER_NOT_ALL_OWNER_ACCOUNTS": true, "OPEN_ACCOUNT_ROSTER_ONLY_CLOSED_HISTORY_UNKNOWN": true, "ALL_BASE_NOT_OWNER_ELIGIBILITY": true, "ALL_NOT_COMPLETE_MOEX_HISTORY": true, "ONLY_ONE_SELECTED_BOND_DETAILED": true, "UNKNOWN_PROVIDER_PUBLICATION_TIME": true, "NON_ATOMIC_MULTI_ACCOUNT_SNAPSHOT": true, "NO_COMPLETE_HISTORY_OR_CORRECTION_KEY": true, "NO_LEDGER_RECONCILIATION": true, "NO_CHECKPOINT_RESUME_FULL_CYCLE_RESTART_ONLY": true}
	if outputMode != Mode {
		delete(gapSet, "SYNTHETIC_ONLY")
		gapSet["LIVE_CONTRACT_UNVERIFIED"] = true
		gapSet["CREDENTIAL_SCOPE_UNVERIFIED"] = true
	}
	for _, g := range accounts.Gaps {
		gapSet[g] = true
	}
	for _, g := range bond.Gaps {
		gapSet[g] = true
	}
	seenUID := map[string]bool{}
	for _, uid := range bond.AllUIDs {
		if uid == "" || seenUID[uid] {
			return Summary{}, ErrIncomplete
		}
		seenUID[uid] = true
	}
	if !seenUID[bond.SelectedUID] {
		return Summary{}, ErrIncomplete
	}
	seenUID = map[string]bool{}
	for _, uid := range bond.BaseUIDs {
		if uid == "" || seenUID[uid] {
			return Summary{}, ErrIncomplete
		}
		seenUID[uid] = true
	}
	if seenUID[bond.SelectedUID] != bond.InBase {
		return Summary{}, ErrIncomplete
	}
	for uid := range seenUID {
		found := false
		for _, all := range bond.AllUIDs {
			if uid == all {
				found = true
				break
			}
		}
		if !found {
			return Summary{}, ErrIncomplete
		}
	}
	groups := map[string]*source{}
	addPage := func(page tinvest.RawPage, scope, resource string) error {
		if pageResource(page.Method) == "" || page.RetrievedAt.IsZero() || page.RetrievedAt.After(s.AsOf) || s.AsOf.Sub(page.RetrievedAt) > 2*time.Minute || digest(page.RawCopy()) != page.ResponseSHA256 || len(page.RequestSHA256) != 64 {
			return ErrIncomplete
		}
		key := scope + "\x00" + resource
		g := groups[key]
		if g == nil {
			g = &source{Scope: scope, Resource: resource}
			groups[key] = g
		}
		g.Pages = append(g.Pages, pageRef{page.RequestSHA256, page.ResponseSHA256, page.RetrievedAt.UTC()})
		s.RawPageCount++
		return nil
	}
	for _, page := range accounts.RawPages {
		scope := scopes[page.AccountID]
		if page.AccountID != "" && scope == "" {
			return Summary{}, ErrIncomplete
		}
		resource := pageResource(page.Method)
		if resource == "" || resource == "bonds" || resource == "bond_by" || resource == "coupons" || resource == "bond_events" || resource == "accrued" || resource == "order_book" || resource == "trading_status" {
			return Summary{}, ErrIncomplete
		}
		if err := addPage(page, scope, resource); err != nil {
			return Summary{}, err
		}
		if resource == "operations" {
			s.OperationPageCount++
		}
	}
	for i, page := range bond.RawPages {
		if page.AccountID != "" {
			return Summary{}, ErrIncomplete
		}
		resource := pageResource(page.Method)
		if i == 0 && resource == "bonds" {
			resource = "bonds_base"
		} else if i == 1 && resource == "bonds" {
			resource = "bonds_all"
		} else if resource == "bonds" || resource == "accounts" || resource == "positions" || resource == "orders" || resource == "operations" {
			return Summary{}, ErrIncomplete
		}
		if err := addPage(page, "", resource); err != nil {
			return Summary{}, err
		}
	}
	need := []string{"accounts", "bonds_base", "bonds_all", "bond_by", "coupons", "bond_events", "accrued", "order_book", "trading_status"}
	for _, resource := range need {
		g := groups["\x00"+resource]
		if g == nil || len(g.Pages) != 1 {
			return Summary{}, ErrIncomplete
		}
	}
	for _, scope := range scopes {
		for _, resource := range []string{"positions", "orders", "operations"} {
			g := groups[scope+"\x00"+resource]
			if g == nil || len(g.Pages) == 0 {
				return Summary{}, ErrIncomplete
			}
		}
	}
	s.AccountSourceCount = 1 + 3*len(ids)
	for _, state := range accounts.Accounts {
		currencies := map[string]bool{}
		for _, cash := range state.CashAvailable {
			currencies[cash.Currency] = true
		}
		for _, cash := range state.CashBlocked {
			currencies[cash.Currency] = true
		}
		s.CashCurrencyCount += len(currencies)
		s.PositionCount += len(state.Positions)
		s.PendingOrderCount += len(state.ActiveOrders)
		s.OperationCount += len(state.Operations)
		seen := map[string]string{}
		for _, op := range state.Operations {
			if op.ID == "" || op.Lineage.PublishedAt != nil {
				return Summary{}, ErrIncomplete
			}
			if op.State == "OPERATION_STATE_CANCELED" {
				s.CancelledOperationCount++
			}
			if op.State == "OPERATION_STATE_PROGRESS" {
				s.ProgressOperationCount++
			}
			semantic, _ := json.Marshal(struct {
				Type, State, UID string
				At               time.Time
				Payment          *tinvest.Money
				Quantity         *int64
			}{op.Type, op.State, op.InstrumentUID, op.EffectiveAt, op.Payment, op.QuantityPieces})
			key := op.ID
			if prior, ok := seen[key]; ok {
				if prior == digest(semantic) {
					s.RepeatedMutableIDCount++
				} else {
					s.ConflictingMutableIDCount++
					gapSet["SAME_MUTABLE_ID_CONFLICT_UNRESOLVED"] = true
				}
			} else {
				seen[key] = digest(semantic)
			}
		}
	}
	if s.RepeatedMutableIDCount > 0 {
		gapSet["REPEATED_MUTABLE_ID_UNRESOLVED"] = true
	}
	entries := make([]source, 0, len(groups))
	for _, g := range groups {
		sort.Slice(g.Pages, func(i, j int) bool {
			a, b := g.Pages[i], g.Pages[j]
			if !a.RetrievedAt.Equal(b.RetrievedAt) {
				return a.RetrievedAt.Before(b.RetrievedAt)
			}
			if a.RequestSHA256 != b.RequestSHA256 {
				return a.RequestSHA256 < b.RequestSHA256
			}
			return a.ResponseSHA256 < b.ResponseSHA256
		})
		entries = append(entries, *g)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Scope != entries[j].Scope {
			return entries[i].Scope < entries[j].Scope
		}
		return entries[i].Resource < entries[j].Resource
	})
	m := manifest{Version: Version, Mode: outputMode, AsOf: s.AsOf, Sources: entries, AccountCount: len(ids), BaseUIDSHA256: hashUIDs(bond.BaseUIDs), AllUIDSHA256: hashUIDs(bond.AllUIDs), SelectedUIDSHA256: digest([]byte(bond.SelectedUID))}
	encoded, _ := json.Marshal(m)
	s.ManifestSHA256 = digest(encoded)
	for gap := range gapSet {
		s.Gaps = append(s.Gaps, gap)
	}
	sort.Strings(s.Gaps)
	return s, nil
}

func hashUIDs(ids []string) string { b, _ := json.Marshal(ids); return digest(b) }
