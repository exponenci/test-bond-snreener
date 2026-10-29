package coverage

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"github.com/sigaziev/bond-screener/internal/connectors/tinvest"
)

var fixtureAsOf = time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)

// RunSynthetic uses only a loopback server with invented, frozen response bodies.
func RunSynthetic(ctx context.Context) (Summary, error) {
	return runFixture(ctx, nil, func() time.Time { return fixtureAsOf })
}

type responseOverride func(path, account, cursor string, request map[string]any) (body string, status int, handled bool)

func runFixture(ctx context.Context, override responseOverride, clock func() time.Time) (Summary, error) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "" || !strings.HasPrefix(r.URL.Path, "/rest/") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var req map[string]any
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		account, _ := req["accountId"].(string)
		cursor, _ := req["cursor"].(string)
		body, status, handled := "", 0, false
		if override != nil {
			body, status, handled = override(r.URL.Path, account, cursor, req)
		}
		if !handled {
			body, status = fixtureResponse(r.URL.Path, account, cursor, req)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()
	probe, err := tinvest.NewOfflineProbe(server.URL, true, clock)
	if err != nil {
		return Summary{}, ErrIncomplete
	}
	return capture(ctx, probe, fixtureAsOf, 3)
}

func fixtureResponse(path, account, cursor string, req map[string]any) (string, int) {
	switch {
	case strings.HasSuffix(path, "/GetAccounts"):
		return `{"accounts":[{"id":"synthetic-account-a","type":"ACCOUNT_TYPE_TINKOFF","status":"ACCOUNT_STATUS_OPEN","accessLevel":"ACCOUNT_ACCESS_LEVEL_READ_ONLY"},{"id":"synthetic-account-b","type":"ACCOUNT_TYPE_TINKOFF","status":"ACCOUNT_STATUS_OPEN","accessLevel":"ACCOUNT_ACCESS_LEVEL_READ_ONLY"},{"id":"synthetic-account-c","type":"ACCOUNT_TYPE_TINKOFF","status":"ACCOUNT_STATUS_OPEN","accessLevel":"ACCOUNT_ACCESS_LEVEL_READ_ONLY"},{"id":"synthetic-iis-ignored","type":"ACCOUNT_TYPE_TINKOFF_IIS","status":"ACCOUNT_STATUS_OPEN","accessLevel":"ACCOUNT_ACCESS_LEVEL_READ_ONLY"}]}`, 200
	case strings.HasSuffix(path, "/GetPositions"):
		return fmt.Sprintf(`{"accountId":%q,"limitsLoadingInProgress":false,"money":[{"currency":"RUB","units":"100","nano":20000000}],"blocked":[{"currency":"RUB","units":"2","nano":0}],"securities":[{"instrumentUid":"synthetic-bond-1","balance":"3","blocked":"1","instrumentType":"bond","exchangeBlocked":false}]}`, account), 200
	case strings.HasSuffix(path, "/GetOrders"):
		return fmt.Sprintf(`{"orders":[{"orderId":"pending-%s","instrumentUid":"synthetic-bond-1","executionReportStatus":"EXECUTION_REPORT_STATUS_NEW","lotsRequested":"2","lotsExecuted":"1"}]}`, account), 200
	case strings.HasSuffix(path, "/GetOperationsByCursor"):
		if account == "synthetic-account-c" {
			if cursor != "" {
				return `{}`, 400
			}
			return fmt.Sprintf(`{"hasNext":false,"items":[{"brokerAccountId":%q,"id":"single-c","date":"2026-10-28T10:00:00Z","type":"OPERATION_TYPE_BUY","state":"OPERATION_STATE_EXECUTED","instrumentUid":"synthetic-bond-1","payment":{"currency":"RUB","units":"-10","nano":-500000000},"quantity":"2"}]}`, account), 200
		}
		if cursor == "" {
			return fmt.Sprintf(`{"hasNext":true,"nextCursor":"page-2-%s","items":[{"brokerAccountId":%q,"id":"mutable-%s","date":"2026-10-28T10:00:00Z","type":"OPERATION_TYPE_BUY","state":"OPERATION_STATE_EXECUTED","instrumentUid":"synthetic-bond-1","payment":{"currency":"RUB","units":"-10","nano":-500000000},"quantity":"2"}]}`, account, account, account), 200
		}
		if cursor == "page-2-"+account {
			payment := `"-10","nano":-500000000`
			if account == "synthetic-account-a" {
				payment = `"-11","nano":-500000000`
			}
			return fmt.Sprintf(`{"hasNext":false,"items":[{"brokerAccountId":%q,"id":"mutable-%s","date":"2026-10-28T10:00:00Z","type":"OPERATION_TYPE_BUY","state":"OPERATION_STATE_EXECUTED","instrumentUid":"synthetic-bond-1","payment":{"currency":"RUB","units":%s},"quantity":"2"},{"brokerAccountId":%q,"id":"status-%s","date":"2026-10-28T11:00:00Z","type":"OPERATION_TYPE_SELL","state":"%s"}]}`, account, account, payment, account, account, map[bool]string{true: "OPERATION_STATE_CANCELED", false: "OPERATION_STATE_PROGRESS"}[account == "synthetic-account-a"]), 200
		}
	case strings.HasSuffix(path, "/Bonds"):
		if req["instrumentStatus"] == "INSTRUMENT_STATUS_BASE" {
			return `{"instruments":[{"uid":"synthetic-bond-1"},{"uid":"synthetic-bond-2"}]}`, 200
		}
		if req["instrumentStatus"] == "INSTRUMENT_STATUS_ALL" {
			return `{"instruments":[{"uid":"synthetic-bond-1"},{"uid":"synthetic-bond-2"},{"uid":"synthetic-bond-3"}]}`, 200
		}
	case strings.HasSuffix(path, "/BondBy"):
		return `{"instrument":{"uid":"synthetic-bond-1","figi":"SYNFIGI1","isin":"SYNTHETIC1","ticker":"SYN","classCode":"TQOB","lot":2,"currency":"RUB","nominal":{"currency":"RUB","units":"1000","nano":0},"initialNominal":{"currency":"RUB","units":"1000","nano":0},"aciValue":{"currency":"RUB","units":"12","nano":340000000},"maturityDate":"2027-10-01T00:00:00Z","amortizationFlag":false,"floatingCouponFlag":false,"perpetualFlag":false,"forQualInvestorFlag":false,"apiTradeAvailableFlag":true,"buyAvailableFlag":true,"sellAvailableFlag":true,"requiredTests":[],"tradingStatus":"SECURITY_TRADING_STATUS_NORMAL_TRADING"}}`, 200
	case strings.HasSuffix(path, "/GetBondCoupons"):
		return `{"events":[{"figi":"SYNFIGI1","couponNumber":"1","couponDate":"2027-04-01T00:00:00Z","couponType":"COUPON_TYPE_CONSTANT","payOneBond":{"currency":"RUB","units":"40","nano":0},"couponStartDate":"2026-10-01T00:00:00Z","couponEndDate":"2027-04-01T00:00:00Z"}]}`, 200
	case strings.HasSuffix(path, "/GetBondEvents"):
		return `{"events":[{"instrumentId":"synthetic-bond-1","eventNumber":1,"eventDate":"2027-04-01T00:00:00Z","eventType":"EVENT_TYPE_CPN","payDate":"2027-04-01T00:00:00Z","payOneBond":{"currency":"RUB","units":"40","nano":0},"operationType":"CP"}]}`, 200
	case strings.HasSuffix(path, "/GetAccruedInterests"):
		return `{"accruedInterests":[{"date":"2026-10-29T00:00:00Z","value":{"units":"12","nano":340000000},"nominal":{"units":"1000","nano":0}}]}`, 200
	case strings.HasSuffix(path, "/GetOrderBook"):
		return `{"instrumentUid":"synthetic-bond-1","depth":10,"orderbookTs":"2026-10-29T11:59:00Z","priceCurrency":"RUB","bids":[{"price":{"units":"99","nano":0},"quantity":"3"}],"asks":[{"price":{"units":"99","nano":500000000},"quantity":"5"}]}`, 200
	case strings.HasSuffix(path, "/GetTradingStatus"):
		return `{"instrumentUid":"synthetic-bond-1","tradingStatus":"SECURITY_TRADING_STATUS_NORMAL_TRADING","apiTradeAvailableFlag":true,"limitOrderAvailableFlag":true}`, 200
	}
	return `{}`, 400
}
