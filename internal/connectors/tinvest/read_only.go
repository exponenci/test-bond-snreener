package tinvest

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const productionRESTOrigin = "https://invest-public-api.tbank.ru"
const ReadOnlyContractMode = "READ_ONLY_CONTRACT_UNVERIFIED"

var (
	ErrReadOnlyDisabled    = errors.New("read-only provider adapter disabled")
	ErrReadOnlyAuth        = errors.New("read-only provider authentication unavailable")
	ErrReadOnlyHTTP        = errors.New("read-only provider unavailable")
	ErrReadOnlyUnsafe      = errors.New("read-only provider response unsafe or incomplete")
	ErrReadOnlyLimited     = errors.New("read-only provider rate limited")
	ErrReadOnlyInterrupted = errors.New("read-only provider interrupted")
)

// TokenSource must obtain a read-only token out of band. Its errors are never returned.
type TokenSource func(context.Context) (string, error)

// ReadOnlyAdapter is a contract-checking read path, not an owner-data or order adapter.
// The production origin is pinned; no browser/CLI path constructs this type.
type ReadOnlyAdapter struct {
	probe           *Probe
	auth            *bearerTransport
	clock           func() time.Time
	fixtureInjected bool
}

type bearerTransport struct {
	next       http.RoundTripper
	token      TokenSource
	clock      func() time.Time
	mu         sync.Mutex
	retryAfter time.Duration
}

type pinnedCredentialKey struct{}

type pinnedCredential struct{ token string }

func (a *ReadOnlyAdapter) pinCredential(ctx context.Context) (context.Context, error) {
	if a == nil || a.auth == nil || a.auth.token == nil {
		return nil, ErrReadOnlyDisabled
	}
	token, err := a.auth.token(ctx)
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil, ErrReadOnlyInterrupted
	}
	if err != nil || token == "" || len(token) > 8192 || strings.ContainsAny(token, " \t\r\n") {
		return nil, ErrReadOnlyAuth
	}
	return context.WithValue(ctx, pinnedCredentialKey{}, pinnedCredential{token: token}), nil
}

func readOnlyPath(path string) bool {
	switch path {
	case accountsPath, infoPath, tariffPath, positionsPath, operationsPath, ordersPath, bondsPath, bondByPath, couponsPath, eventsPath, accruedPath, bookPath, tradingPath, candlesPath:
		return true
	default:
		return false
	}
}

func (t *bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil || req.Method != http.MethodPost || req.URL.Scheme != "https" || req.URL.Host != "invest-public-api.tbank.ru" || req.URL.RawQuery != "" || req.URL.User != nil || !readOnlyPath(req.URL.Path) {
		return nil, ErrReadOnlyDisabled
	}
	var token string
	var err error
	if pinned, ok := req.Context().Value(pinnedCredentialKey{}).(pinnedCredential); ok {
		token = pinned.token
	} else {
		token, err = t.token(req.Context())
	}
	if err != nil || token == "" || len(token) > 8192 || strings.ContainsAny(token, " \t\r\n") {
		return nil, ErrReadOnlyAuth
	}
	copyRequest := req.Clone(req.Context())
	copyRequest.Header.Set("Authorization", "Bearer "+token)
	response, err := t.next.RoundTrip(copyRequest)
	if err != nil {
		if req.Context().Err() != nil {
			return nil, req.Context().Err()
		}
		return nil, ErrReadOnlyHTTP
	}
	t.mu.Lock()
	t.retryAfter = 0
	if response != nil && response.StatusCode == http.StatusTooManyRequests {
		now := time.Now
		if t.clock != nil {
			now = t.clock
		}
		t.retryAfter = retryDelay(response.Header.Get("Retry-After"), now().UTC())
	}
	t.mu.Unlock()
	return response, nil
}

func retryDelay(header string, now time.Time) time.Duration {
	if header == "" {
		return 0
	}
	if seconds, err := time.ParseDuration(header + "s"); err == nil && seconds >= 0 {
		return seconds
	}
	if date, err := http.ParseTime(header); err == nil && date.After(now) {
		return date.Sub(now)
	}
	return 0
}

func (t *bearerTransport) delay() time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.retryAfter
}

// NewReadOnlyAdapter requires explicit opt-in. Tokens never enter URLs or config files.
// The caller must independently attest token scope; this type cannot verify issuance.
func NewReadOnlyAdapter(token TokenSource, optIn bool) (*ReadOnlyAdapter, error) {
	if !optIn || token == nil {
		return nil, ErrReadOnlyDisabled
	}
	transport := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext, ForceAttemptHTTP2: true, MaxIdleConnsPerHost: 1, IdleConnTimeout: 30 * time.Second, TLSHandshakeTimeout: 5 * time.Second, ExpectContinueTimeout: time.Second}
	a := newReadOnlyAdapter(token, transport, time.Now)
	a.fixtureInjected = false
	return a, nil
}

// Private injection is used only by fake-transport contract tests.
func newReadOnlyAdapter(token TokenSource, next http.RoundTripper, clock func() time.Time) *ReadOnlyAdapter {
	auth := &bearerTransport{next: next, token: token, clock: clock}
	client := &http.Client{Timeout: 20 * time.Second, Transport: auth, CheckRedirect: func(*http.Request, []*http.Request) error { return ErrReadOnlyDisabled }}
	return &ReadOnlyAdapter{probe: &Probe{base: productionRESTOrigin, client: client, clock: clock}, auth: auth, clock: clock, fixtureInjected: true}
}

func sanitizedReadError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return ErrReadOnlyInterrupted
	}
	if errors.Is(err, ErrRateLimited) {
		return ErrReadOnlyLimited
	}
	if errors.Is(err, ErrUnsafeData) {
		return ErrReadOnlyUnsafe
	}
	if errors.Is(err, ErrReadOnlyAuth) {
		return ErrReadOnlyAuth
	}
	var status httpStatusError
	if errors.As(err, &status) {
		if status.code == http.StatusUnauthorized || status.code == http.StatusForbidden {
			return ErrReadOnlyAuth
		}
		return ErrReadOnlyHTTP
	}
	return ErrReadOnlyHTTP
}

// collectBounded reuses the strict parser; the mode and in-process seal are changed
// only after all account pages pass validation. It never yields partial data.
func (a *ReadOnlyAdapter) collectBounded(ctx context.Context, asOf time.Time, maxAge time.Duration) (Snapshot, error) {
	if a == nil || a.probe == nil {
		return Snapshot{}, ErrReadOnlyDisabled
	}
	s, err := a.probe.Collect(ctx, asOf, maxAge)
	if err != nil {
		return Snapshot{}, sanitizedReadError(err)
	}
	s.Mode = ReadOnlyContractMode
	s.Gaps = append(s.Gaps, "CREDENTIAL_SCOPE_UNVERIFIED", "LIVE_RESPONSE_COMPATIBILITY_UNVERIFIED")
	s.seal = snapshotSeal(s)
	return s, nil
}

func (a *ReadOnlyAdapter) collectBondBounded(ctx context.Context, uid string, asOf, from, to time.Time, maxAge time.Duration) (BondMarketSnapshot, error) {
	if a == nil || a.probe == nil {
		return BondMarketSnapshot{}, ErrReadOnlyDisabled
	}
	s, err := a.probe.CollectBondMarket(ctx, uid, asOf, from, to, maxAge)
	if err != nil {
		return BondMarketSnapshot{}, sanitizedReadError(err)
	}
	s.Mode = ReadOnlyContractMode
	s.Gaps = append(s.Gaps, "CREDENTIAL_SCOPE_UNVERIFIED", "LIVE_RESPONSE_COMPATIBILITY_UNVERIFIED")
	s.seal = snapshotSeal(s)
	return s, nil
}

func (a *ReadOnlyAdapter) RetryAfter() time.Duration {
	if a == nil || a.auth == nil {
		return 0
	}
	return a.auth.delay()
}

// CollectMinuteCandles exposes one bounded read-only page for contract checking.
// It does not join the owner analysis or short-horizon research source.
func (a *ReadOnlyAdapter) CollectMinuteCandles(ctx context.Context, uid string, from, to time.Time) (MinuteCandleSnapshot, error) {
	if a == nil || a.probe == nil {
		return MinuteCandleSnapshot{}, ErrReadOnlyDisabled
	}
	s, err := a.probe.CollectMinuteCandles(ctx, uid, from, to)
	if err != nil {
		return MinuteCandleSnapshot{}, sanitizedReadError(err)
	}
	s.Mode = ReadOnlyContractMode
	gaps := make([]string, 0, len(s.Gaps)+2)
	for _, gap := range s.Gaps {
		if gap != "OFFLINE_FIXTURE_NOT_LIVE_RESPONSE" {
			gaps = append(gaps, gap)
		}
	}
	s.Gaps = append(gaps, "LIVE_RESPONSE_COMPATIBILITY_UNVERIFIED", "SOURCE_RIGHTS_UNVERIFIED")
	return s, nil
}

// ReadOnlyBundle contains sensitive in-memory account/raw snapshots. Do not
// serialize or log it; use a redacted coverage summary instead.
type ReadOnlyBundle struct {
	Accounts Snapshot
	Bond     BondMarketSnapshot
}

func (ReadOnlyBundle) String() string     { return "ReadOnlyBundle{account_and_raw_data:REDACTED}" }
func (b ReadOnlyBundle) GoString() string { return b.String() }
func (ReadOnlyBundle) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		State string `json:"state"`
	}{"REDACTED"})
}

// CollectBundle treats its first as-of as a private upper collection bound,
// then stamps the externally visible bundle at observed completion time.
func (a *ReadOnlyAdapter) CollectBundle(ctx context.Context, uid string, from, to time.Time) (ReadOnlyBundle, error) {
	if a == nil || a.clock == nil || uid == "" || from.IsZero() || to.IsZero() {
		return ReadOnlyBundle{}, ErrReadOnlyDisabled
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var err error
	ctx, err = a.pinCredential(ctx)
	if err != nil {
		return ReadOnlyBundle{}, err
	}
	upper := a.clock().UTC().Add(20 * time.Second)
	accounts, err := a.collectBounded(ctx, upper, 2*time.Minute)
	if err != nil {
		return ReadOnlyBundle{}, err
	}
	for _, state := range accounts.Accounts {
		if state.Account.AccessLevel != "ACCOUNT_ACCESS_LEVEL_READ_ONLY" {
			return ReadOnlyBundle{}, ErrReadOnlyAuth
		}
	}
	bond, err := a.collectBondBounded(ctx, uid, upper, from, to, 2*time.Minute)
	if err != nil {
		return ReadOnlyBundle{}, err
	}
	completed := a.clock().UTC()
	if ctx.Err() != nil {
		return ReadOnlyBundle{}, ErrReadOnlyInterrupted
	}
	if completed.After(upper) {
		return ReadOnlyBundle{}, ErrReadOnlyInterrupted
	}
	if from.After(completed) || to.Before(completed) {
		return ReadOnlyBundle{}, ErrReadOnlyUnsafe
	}
	for _, page := range accounts.RawPages {
		if page.RetrievedAt.After(completed) || completed.Sub(page.RetrievedAt) > 2*time.Minute {
			return ReadOnlyBundle{}, ErrReadOnlyUnsafe
		}
	}
	for _, page := range bond.RawPages {
		if page.RetrievedAt.After(completed) || completed.Sub(page.RetrievedAt) > 2*time.Minute {
			return ReadOnlyBundle{}, ErrReadOnlyUnsafe
		}
	}
	for _, state := range accounts.Accounts {
		for _, op := range state.Operations {
			if op.EffectiveAt.After(op.Lineage.RetrievedAt) {
				return ReadOnlyBundle{}, ErrReadOnlyUnsafe
			}
		}
	}
	accounts.AsOf = completed
	bond.AsOf = completed
	// The indicative quote was calculated against the private upper bound.
	// Recheck it at observed completion rather than retaining future/stale book data.
	if bond.Indicative != nil {
		bond.Indicative = nil
		bond.priceIndicative(2 * time.Minute)
	}
	accounts.seal = snapshotSeal(accounts)
	bond.seal = snapshotSeal(bond)
	return ReadOnlyBundle{accounts, bond}, nil
}
