package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/connectors/reference"
	"github.com/sigaziev/bond-screener/internal/connectors/tinvest"
)

var fixtureAt = time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)

type fixtureSet struct {
	accounts tinvest.Snapshot
	bond     tinvest.BondMarketSnapshot
	listing  reference.MOEXSnapshot
	curve    reference.CurveSeries
}

func fixture(t *testing.T, correction, conflict, missingACI, missingPrincipal, eventAfterRetrieval bool) fixtureSet {
	t.Helper()
	accountCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Errorf("unsafe request")
			w.WriteHeader(400)
			return
		}
		account, _ := body["accountId"].(string)
		cursor, _ := body["cursor"].(string)
		response := `{}`
		switch {
		case strings.HasSuffix(r.URL.Path, "/GetAccounts"):
			response = `{"accounts":[{"id":"account-a","type":"ACCOUNT_TYPE_TINKOFF","status":"ACCOUNT_STATUS_OPEN","accessLevel":"ACCOUNT_ACCESS_LEVEL_READ_ONLY"},{"id":"account-b","type":"ACCOUNT_TYPE_TINKOFF","status":"ACCOUNT_STATUS_OPEN","accessLevel":"ACCOUNT_ACCESS_LEVEL_READ_ONLY"}]}`
		case strings.HasSuffix(r.URL.Path, "/GetPositions"):
			pieces := "2"
			if account == "account-a" {
				pieces = "3"
			}
			response = fmt.Sprintf(`{"accountId":%q,"limitsLoadingInProgress":false,"money":[{"currency":"RUB","units":"100","nano":0}],"blocked":[{"currency":"RUB","units":"1","nano":0}],"securities":[{"instrumentUid":"synthetic-bond-1","balance":%q,"blocked":"0","instrumentType":"bond","exchangeBlocked":false}]}`, account, pieces)
		case strings.HasSuffix(r.URL.Path, "/GetOrders"):
			response = fmt.Sprintf(`{"orders":[{"orderId":"order-%s","instrumentUid":"synthetic-bond-1","executionReportStatus":"EXECUTION_REPORT_STATUS_NEW","lotsRequested":"2","lotsExecuted":"1"}]}`, account)
		case strings.HasSuffix(r.URL.Path, "/GetOperationsByCursor"):
			if correction && account == "account-a" && cursor == "" {
				response = fmt.Sprintf(`{"hasNext":true,"nextCursor":"next","items":[{"brokerAccountId":%q,"id":"mutable-op","date":"2026-10-28T10:00:00Z","type":"OPERATION_TYPE_BUY","state":"OPERATION_STATE_EXECUTED","instrumentUid":"synthetic-bond-1","payment":{"currency":"RUB","units":"-10","nano":0},"quantity":"2"}]}`, account)
			} else {
				id := "op-b"
				if account == "account-a" {
					id = "mutable-op"
				}
				pay := "-10"
				if cursor == "next" {
					pay = "-11"
				}
				response = fmt.Sprintf(`{"hasNext":false,"items":[{"brokerAccountId":%q,"id":%q,"date":"2026-10-28T10:00:00Z","type":"OPERATION_TYPE_BUY","state":"OPERATION_STATE_EXECUTED","instrumentUid":"synthetic-bond-1","payment":{"currency":"RUB","units":%q,"nano":0},"quantity":"2"}]}`, account, id, pay)
			}
		case strings.HasSuffix(r.URL.Path, "/Bonds"):
			response = `{"instruments":[{"uid":"synthetic-bond-1"}]}`
		case strings.HasSuffix(r.URL.Path, "/BondBy"):
			response = `{"instrument":{"uid":"synthetic-bond-1","figi":"SYNFIGI1","isin":"SYNTHETIC1","ticker":"SYN","classCode":"TQOB","lot":2,"currency":"RUB","nominal":{"currency":"RUB","units":"1000","nano":0},"initialNominal":{"currency":"RUB","units":"1000","nano":0},"aciValue":{"currency":"RUB","units":"12","nano":340000000},"maturityDate":"2027-10-01T00:00:00Z","amortizationFlag":false,"floatingCouponFlag":false,"perpetualFlag":false,"forQualInvestorFlag":false,"apiTradeAvailableFlag":true,"buyAvailableFlag":true,"sellAvailableFlag":true,"requiredTests":[],"tradingStatus":"SECURITY_TRADING_STATUS_NORMAL_TRADING"}}`
			if missingACI {
				response = strings.Replace(response, `,"aciValue":{"currency":"RUB","units":"12","nano":340000000}`, "", 1)
			}
			if missingPrincipal {
				response = strings.Replace(response, `,"nominal":{"currency":"RUB","units":"1000","nano":0}`, "", 1)
			}
		case strings.HasSuffix(r.URL.Path, "/GetBondCoupons"):
			response = `{"events":[{"figi":"SYNFIGI1","couponNumber":"1","couponDate":"2027-04-01T00:00:00Z","couponType":"COUPON_TYPE_CONSTANT","payOneBond":{"currency":"RUB","units":"40","nano":0}}]}`
		case strings.HasSuffix(r.URL.Path, "/GetBondEvents"):
			response = `{"events":[{"instrumentId":"synthetic-bond-1","eventNumber":1,"eventDate":"2027-04-01T00:00:00Z","eventType":"EVENT_TYPE_CPN","payDate":"2027-04-01T00:00:00Z","operationType":"CP"}]}`
		case strings.HasSuffix(r.URL.Path, "/GetAccruedInterests"):
			response = `{"accruedInterests":[{"date":"2026-10-29T00:00:00Z","value":{"units":"12","nano":340000000},"nominal":{"units":"1000","nano":0}}]}`
		case strings.HasSuffix(r.URL.Path, "/GetOrderBook"):
			response = `{"instrumentUid":"synthetic-bond-1","depth":10,"orderbookTs":"2026-10-29T11:59:00Z","priceCurrency":"RUB","bids":[{"price":{"units":"99","nano":0},"quantity":"3"}],"asks":[{"price":{"units":"99","nano":500000000},"quantity":"5"}]}`
		case strings.HasSuffix(r.URL.Path, "/GetTradingStatus"):
			response = `{"instrumentUid":"synthetic-bond-1","tradingStatus":"SECURITY_TRADING_STATUS_NORMAL_TRADING","apiTradeAvailableFlag":true,"limitOrderAvailableFlag":true}`
		default:
			t.Errorf("unexpected path")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(response))
	}))
	defer server.Close()
	clock := func() time.Time {
		accountCalls++
		if eventAfterRetrieval {
			return fixtureAt.Add(-48 * time.Hour).Add(time.Duration(accountCalls) * time.Second)
		}
		return fixtureAt.Add(time.Duration(accountCalls-30) * time.Second)
	}
	p, err := tinvest.NewOfflineProbe(server.URL, true, clock)
	if err != nil {
		t.Fatal(err)
	}
	maxAge := time.Minute
	if eventAfterRetrieval {
		maxAge = 72 * time.Hour
	}
	accounts, err := p.Collect(context.Background(), fixtureAt, maxAge)
	if err != nil {
		t.Fatal(err)
	}
	bond, err := p.CollectBondMarket(context.Background(), "synthetic-bond-1", fixtureAt, fixtureAt.Add(-24*time.Hour), time.Date(2027, 12, 31, 0, 0, 0, 0, time.UTC), maxAge)
	if err != nil {
		t.Fatal(err)
	}
	rows := [][]string{{"SYN", "TQOB", "SYNTHETIC1", "ACTIVE"}}
	if conflict {
		rows = append(rows, []string{"OTHER", "TQOB", "SYNTHETIC1", "ACTIVE"})
	}
	refServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Query().Get("start") != "0" {
			t.Errorf("unexpected reference request")
		}
		page := map[string]any{"securitieslisting": map[string]any{"metadata": map[string]any{"SECID": map[string]any{"type": "string"}}, "columns": []string{"SECID", "BOARDID", "ISIN", "STATUS"}, "data": rows}, "securitieslisting.cursor": map[string]any{"columns": []string{"INDEX", "TOTAL", "PAGESIZE"}, "data": [][]int{{0, len(rows), len(rows)}}}}
		out, _ := json.Marshal(page)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(out)
	}))
	defer refServer.Close()
	rp, err := reference.NewOfflineProbe(refServer.URL, true, func() time.Time { return fixtureAt })
	if err != nil {
		t.Fatal(err)
	}
	listing, err := rp.CollectMOEXListing(context.Background(), fixtureAt, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	curveRaw := []byte("Date\t0,25\t0.5\t0.75\t1\t2\t3\t5\t7\t10\t15\t20\t30\n29.10.2026\t12.84\t13.26\t13.64\t13.97\t14.96\t15.55\t16.07\t16.25\t16.36\t16.40\t16.40\t16.40\n")
	curve, err := reference.NormalizeCBRTableFixtures([][]byte{curveRaw}, []time.Time{fixtureAt}, fixtureAt, 0)
	if err != nil {
		t.Fatal(err)
	}
	return fixtureSet{accounts, bond, listing, curve}
}

func hasGap(gaps []string, needle string) bool {
	for _, x := range gaps {
		if x == needle {
			return true
		}
	}
	return false
}

func TestResearchBridgeTemporalUnitsAndPrivacy(t *testing.T) {
	f := fixture(t, true, false, false, false, false)
	b, err := Build(f.accounts, f.bond, f.listing, f.curve)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Verify(); err != nil {
		t.Fatal(err)
	}
	s := b.Summary()
	if s.DecisionReady || s.AccountCount != 2 || !hasGap(s.Gaps, "NON_DIVISIBLE_POSITION_PIECES") || !hasGap(s.Gaps, "RECONCILIATION_UNPROVEN") || !hasGap(s.Gaps, "PROVISIONAL_FEE_ROUNDING_UNVERIFIED") {
		t.Fatalf("incorrect gaps/status: %+v", s)
	}
	if len(b.AvailableAt(fixtureAt.Add(-time.Hour))) != 0 {
		t.Fatal("pre-retrieval leakage")
	}
	var firstOp, secondOp time.Time
	for _, o := range b.observations {
		if o.Kind == "operation" && o.AccountScope == "account-1" {
			if firstOp.IsZero() || o.RetrievedAt.Before(firstOp) {
				firstOp = o.RetrievedAt
			}
			if o.RetrievedAt.After(secondOp) {
				secondOp = o.RetrievedAt
			}
		}
	}
	if !firstOp.Before(secondOp) {
		t.Fatal("fixture did not contain later correction")
	}
	for _, o := range b.AvailableAt(firstOp) {
		if o.Kind == "operation" && o.AccountScope == "account-1" && o.RetrievedAt.After(firstOp) {
			t.Fatal("later correction leaked")
		}
	}
	count := 0
	for _, o := range b.AvailableAt(secondOp) {
		if o.Kind == "operation" && o.AccountScope == "account-1" {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("correction silently won: %d", count)
	}
	var sawPrice, sawPending, sawFutureCoupon, sawCurve bool
	reconciliationScopes := map[string]bool{}
	for _, o := range b.AvailableAt(fixtureAt) {
		if o.PublishedAt != nil || o.PublicationQuality != PublicationUnknown || o.DecisionReady {
			t.Fatal("invented publication or readiness")
		}
		switch o.Kind {
		case "account_reconciliation":
			reconciliationScopes[o.AccountScope] = true
			if !strings.Contains(string(o.Data), "UNPROVEN_NO_OPENING_OR_COMPLETE_OPERATION_HISTORY") || !strings.Contains(string(o.Data), `"cash_reconciled":false`) || !strings.Contains(string(o.Data), `"positions_reconciled":false`) {
				t.Fatal("apparent mismatch treated as reconciled")
			}
		case "indicative_price":
			if o.EntityKey == "synthetic-bond-1/ask" {
				sawPrice = true
				var v struct {
					DirtyKopecksPerPiece      int64 `json:"dirty_kopecks_per_piece"`
					ProvisionalFeeDenominator int64 `json:"provisional_fee_denominator"`
				}
				if err := json.Unmarshal(o.Data, &v); err != nil || v.DirtyKopecksPerPiece != 100734 || v.ProvisionalFeeDenominator != 2500 {
					t.Fatal("quote or fee units")
				}
			}
		case "pending_order":
			sawPending = true
			var v struct {
				RemainingLots   int64 `json:"remaining_lots"`
				RemainingPieces int64 `json:"remaining_pieces"`
			}
			if err := json.Unmarshal(o.Data, &v); err != nil || v.RemainingLots != 1 || v.RemainingPieces != 2 {
				t.Fatal("lot conversion")
			}
		case "scheduled_coupon":
			if o.EffectiveAt != nil && o.EffectiveAt.After(fixtureAt) && strings.Contains(string(o.Data), "SCHEDULED_NOT_CONFIRMED_PAID") {
				sawFutureCoupon = true
			}
		case "cbr_curve_reference":
			sawCurve = o.EffectiveAt == nil && strings.Contains(string(o.Data), `"yield_bps":1284`) && strings.Contains(string(o.Data), `"market_date":"2026-10-29"`) && strings.Contains(string(o.Data), "MARKET_DATE_ONLY_NO_EFFECTIVE_INSTANT")
		}
	}
	if !sawPrice || !sawPending || !sawFutureCoupon || !sawCurve || !reconciliationScopes["account-1"] || !reconciliationScopes["account-2"] {
		t.Fatal("missing research projection")
	}
	jsonSummary, _ := json.Marshal(s)
	jsonBundle, _ := json.Marshal(b)
	for _, value := range []string{string(jsonSummary), string(jsonBundle), fmt.Sprintf("%+v", b), fmt.Sprintf("%+v", b.raw[0])} {
		if strings.Contains(value, "account-a") || strings.Contains(value, "account-b") || strings.Contains(value, "mutable-op") {
			t.Fatal("account or operation ID exposed")
		}
	}
	copyView := b.AvailableAt(fixtureAt)
	copyView[0].Data[0] = 'x'
	if b.Verify() != nil {
		t.Fatal("view mutated archive")
	}
	b2, err := Build(f.accounts, f.bond, f.listing, f.curve)
	if err != nil || b2.Summary().Digest != s.Digest {
		t.Fatal("nondeterministic rebuild")
	}
}

func TestIntegrityAndGapRefusals(t *testing.T) {
	f := fixture(t, false, false, false, false, false)
	if _, err := Build(f.accounts, f.bond, f.listing, f.curve); err != nil {
		t.Fatal(err)
	}
	copy := f
	copy.accounts.Accounts = append([]tinvest.AccountState(nil), f.accounts.Accounts...)
	copy.accounts.Accounts[0] = f.accounts.Accounts[0]
	copy.accounts.Accounts[0].CashAvailable = append([]tinvest.Money(nil), f.accounts.Accounts[0].CashAvailable...)
	copy.accounts.Accounts[0].CashAvailable[0].Kopecks++
	if _, err := Build(copy.accounts, f.bond, f.listing, f.curve); err == nil {
		t.Fatal("mutated cash accepted")
	}
	copy = f
	copy.bond.Bond.CurrentNominal = &tinvest.Money{Currency: "RUB", Kopecks: 1}
	if _, err := Build(f.accounts, copy.bond, f.listing, f.curve); err == nil {
		t.Fatal("mutated nominal accepted")
	}
	copy = f
	copy.listing.Rows = append([]reference.MOEXSecurity(nil), f.listing.Rows...)
	copy.listing.Rows[0].ISIN = "OTHER"
	if _, err := Build(f.accounts, f.bond, copy.listing, f.curve); err == nil {
		t.Fatal("mutated mapping accepted")
	}
	copy = f
	copy.curve.Observations = append([]reference.CurveObservation(nil), f.curve.Observations...)
	copy.curve.Observations[0].Points = append([]reference.CurvePoint(nil), f.curve.Observations[0].Points...)
	copy.curve.Observations[0].Points[0].YieldBPS++
	if _, err := Build(f.accounts, f.bond, f.listing, copy.curve); err == nil {
		t.Fatal("mutated curve accepted")
	}
	copy = f
	copy.accounts.Accounts = append([]tinvest.AccountState(nil), f.accounts.Accounts...)
	copy.accounts.Accounts[0] = f.accounts.Accounts[0]
	copy.accounts.Accounts[0].Operations = append([]tinvest.Operation(nil), f.accounts.Accounts[0].Operations...)
	copy.accounts.Accounts[0].Operations[0].Lineage.EffectiveAt = nil
	if _, err := Build(copy.accounts, f.bond, f.listing, f.curve); err == nil {
		t.Fatal("nil operation lineage accepted")
	}
	var roundtrip tinvest.Snapshot
	encoded, _ := json.Marshal(f.accounts)
	_ = json.Unmarshal(encoded, &roundtrip)
	if _, err := Build(roundtrip, f.bond, f.listing, f.curve); err == nil {
		t.Fatal("unsealed JSON roundtrip accepted")
	}
	missing := fixture(t, false, false, true, false, false)
	b, err := Build(missing.accounts, missing.bond, missing.listing, missing.curve)
	if err != nil {
		t.Fatal(err)
	}
	if !hasGap(b.Summary().Gaps, "MISSING_ACCRUED_COUPON") || !hasGap(b.Summary().Gaps, "INDICATIVE_PRICE_UNAVAILABLE") {
		t.Fatal("missing ACI hidden")
	}
	principal := fixture(t, false, false, false, true, false)
	b, err = Build(principal.accounts, principal.bond, principal.listing, principal.curve)
	if err != nil {
		t.Fatal(err)
	}
	if !hasGap(b.Summary().Gaps, "MISSING_PRINCIPAL") || !hasGap(b.Summary().Gaps, "INDICATIVE_PRICE_UNAVAILABLE") {
		t.Fatal("missing principal hidden")
	}
	conflict := fixture(t, false, true, false, false, false)
	b, err = Build(conflict.accounts, conflict.bond, conflict.listing, conflict.curve)
	if err != nil {
		t.Fatal(err)
	}
	if !hasGap(b.Summary().Gaps, "MOEX_ISIN_MAPPING_CONFLICT_OR_MISSING") {
		t.Fatal("mapping conflict hidden")
	}
	futureRow := []byte("Date\t0,25\t0.5\t0.75\t1\t2\t3\t5\t7\t10\t15\t20\t30\n30.10.2026\t12.84\t13.26\t13.64\t13.97\t14.96\t15.55\t16.07\t16.25\t16.36\t16.40\t16.40\t16.40\n")
	futureCurve, err := reference.NormalizeCBRTableFixtures([][]byte{futureRow}, []time.Time{fixtureAt}, fixtureAt.Add(24*time.Hour), 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Build(f.accounts, f.bond, f.listing, futureCurve); err == nil {
		t.Fatal("future CBR row accepted against earlier bridge as-of")
	}
	early := fixture(t, false, false, false, false, true)
	if _, err := Build(early.accounts, early.bond, early.listing, early.curve); err == nil {
		t.Fatal("operation event after source retrieval accepted")
	}
}

func TestRawSortAndResourceBinding(t *testing.T) {
	when := fixtureAt
	w := builder{asOf: when, gaps: map[string]bool{}}
	data := []byte(`{"x":1}`)
	sha := hash(data)
	if err := w.rawPage("TINVEST", "/rest/X/GetPositions", "account-1", hash([]byte("b")), sha, when, data); err != nil {
		t.Fatal(err)
	}
	if err := w.rawPage("TINVEST", "/rest/X/GetPositions", "account-1", hash([]byte("a")), sha, when, data); err != nil {
		t.Fatal(err)
	}
	first, err := w.finish()
	if err != nil {
		t.Fatal(err)
	}
	w.raw[0], w.raw[1] = w.raw[1], w.raw[0]
	second, err := w.finish()
	if err != nil || first.Summary().Digest != second.Summary().Digest {
		t.Fatal("request-order digest drift")
	}
	w.asOf = when.Add(time.Second)
	third, err := w.finish()
	if err != nil || third.Summary().Digest == first.Summary().Digest {
		t.Fatal("as-of omitted from bundle identity")
	}
	bad := builder{asOf: when, gaps: map[string]bool{}}
	_ = bad.rawPage("TINVEST", "/rest/X/GetOrders", "account-1", hash([]byte("x")), sha, when, data)
	if err := bad.fact("cash", "RUB", "TINVEST", "positions", "account-1", []string{sha}, when, nil, map[string]any{"currency": "RUB"}); err == nil {
		t.Fatal("same-byte different-endpoint lineage accepted")
	}
}
