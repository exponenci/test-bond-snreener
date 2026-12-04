// Package tinvest contains a deliberately offline, partial T-Invest REST contract probe.
// It cannot connect to the public gateway or feed the owner decision pipeline.
package tinvest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	SchemaVersion     = 1
	accountsPath      = "/rest/tinkoff.public.invest.api.contract.v1.UsersService/GetAccounts"
	infoPath          = "/rest/tinkoff.public.invest.api.contract.v1.UsersService/GetInfo"
	tariffPath        = "/rest/tinkoff.public.invest.api.contract.v1.UsersService/GetUserTariff"
	positionsPath     = "/rest/tinkoff.public.invest.api.contract.v1.OperationsService/GetPositions"
	operationsPath    = "/rest/tinkoff.public.invest.api.contract.v1.OperationsService/GetOperationsByCursor"
	ordersPath        = "/rest/tinkoff.public.invest.api.contract.v1.OrdersService/GetOrders"
	bondsPath         = "/rest/tinkoff.public.invest.api.contract.v1.InstrumentsService/Bonds"
	bondByPath        = "/rest/tinkoff.public.invest.api.contract.v1.InstrumentsService/BondBy"
	couponsPath       = "/rest/tinkoff.public.invest.api.contract.v1.InstrumentsService/GetBondCoupons"
	eventsPath        = "/rest/tinkoff.public.invest.api.contract.v1.InstrumentsService/GetBondEvents"
	accruedPath       = "/rest/tinkoff.public.invest.api.contract.v1.InstrumentsService/GetAccruedInterests"
	bookPath          = "/rest/tinkoff.public.invest.api.contract.v1.MarketDataService/GetOrderBook"
	tradingPath       = "/rest/tinkoff.public.invest.api.contract.v1.MarketDataService/GetTradingStatus"
	candlesPath       = "/rest/tinkoff.public.invest.api.contract.v1.MarketDataService/GetCandles"
	maxResponseBytes  = 4 << 20
	maxOperationPages = 1000
)

var (
	ErrOfflineOnly = errors.New("offline T-Invest probe requires explicit opt-in and numeric loopback HTTP endpoint")
	ErrRateLimited = errors.New("offline T-Invest probe rate limited")
	ErrUnsafeData  = errors.New("offline T-Invest probe received incomplete or unsafe data")
)

type httpStatusError struct{ code int }

func (e httpStatusError) Error() string { return fmt.Sprintf("provider HTTP status %d", e.code) }

type RawPage struct {
	Method         string    `json:"method"`
	RequestSHA256  string    `json:"request_sha256"`
	ResponseSHA256 string    `json:"response_sha256"`
	RetrievedAt    time.Time `json:"retrieved_at"`
	AccountID      string    `json:"account_id,omitempty"`
	Cursor         string    `json:"cursor,omitempty"`
	raw            []byte
}

func (p RawPage) RawCopy() []byte { return append([]byte(nil), p.raw...) }
func (p RawPage) String() string {
	return fmt.Sprintf("RawPage{method:%s response_sha256:%s retrieved_at:%s raw:REDACTED}", p.Method, p.ResponseSHA256, p.RetrievedAt.Format(time.RFC3339Nano))
}
func (p RawPage) GoString() string { return p.String() }

// Probe accepts only the listed read-only REST paths; it has no token field.
type Probe struct {
	base   string
	client *http.Client
	clock  func() time.Time
}

func NewOfflineProbe(baseURL string, optIn bool, clock func() time.Time) (*Probe, error) {
	u, err := url.Parse(baseURL)
	if err != nil || !optIn || u == nil || u.Scheme != "http" || u.User != nil || u.Port() == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, ErrOfflineOnly
	}
	ip := net.ParseIP(u.Hostname())
	if ip == nil || !ip.IsLoopback() {
		return nil, ErrOfflineOnly
	}
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil}}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return ErrOfflineOnly }
	if clock == nil {
		clock = time.Now
	}
	return &Probe{base: u.String(), client: client, clock: clock}, nil
}

func digest(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func (p *Probe) post(ctx context.Context, path, accountID, cursor string, body any) (RawPage, error) {
	return p.postLimited(ctx, path, accountID, cursor, body, maxResponseBytes)
}

func (p *Probe) postLimited(ctx context.Context, path, accountID, cursor string, body any, limit int) (RawPage, error) {
	if limit <= 0 || limit > 32<<20 || (limit > maxResponseBytes && path != bondsPath) {
		return RawPage{}, ErrUnsafeData
	}
	switch path {
	case accountsPath, infoPath, tariffPath, positionsPath, operationsPath, ordersPath, bondsPath, bondByPath, couponsPath, eventsPath, accruedPath, bookPath, tradingPath, candlesPath:
	default:
		return RawPage{}, ErrOfflineOnly
	}
	requestBytes, err := json.Marshal(body)
	if err != nil {
		return RawPage{}, ErrUnsafeData
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.base+path, bytes.NewReader(requestBytes))
	if err != nil {
		return RawPage{}, ErrOfflineOnly
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return RawPage{}, fmt.Errorf("offline provider request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return RawPage{}, ErrRateLimited
	}
	if resp.StatusCode != http.StatusOK {
		return RawPage{}, httpStatusError{resp.StatusCode}
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		return RawPage{}, ErrUnsafeData
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil || len(raw) == 0 || len(raw) > limit {
		return RawPage{}, ErrUnsafeData
	}
	return RawPage{Method: path, RequestSHA256: digest(requestBytes), ResponseSHA256: digest(raw), RetrievedAt: p.clock().UTC(), AccountID: accountID, Cursor: cursor, raw: raw}, nil
}
