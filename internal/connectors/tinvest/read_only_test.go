package tinvest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func fakeReadOnly(t *testing.T, override func(string, string, string, map[string]any) (string, int, bool), clock func() time.Time) (*ReadOnlyAdapter, *atomic.Int64) {
	t.Helper()
	calls := new(atomic.Int64)
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		if req.URL.Scheme != "https" || req.URL.Host != "invest-public-api.tbank.ru" || req.URL.RawQuery != "" || req.Header.Get("Authorization") != "Bearer mock-secret-token" || req.Method != http.MethodPost {
			t.Errorf("unsafe read-only request")
		}
		var body map[string]any
		if json.NewDecoder(req.Body).Decode(&body) != nil {
			t.Errorf("bad request body")
		}
		account, _ := body["accountId"].(string)
		cursor, _ := body["cursor"].(string)
		response, status, handled := "", 0, false
		if override != nil {
			response, status, handled = override(req.URL.Path, account, cursor, body)
		}
		if !handled {
			if strings.HasSuffix(req.URL.Path, "/GetAccounts") || strings.HasSuffix(req.URL.Path, "/GetPositions") || strings.HasSuffix(req.URL.Path, "/GetOrders") || strings.HasSuffix(req.URL.Path, "/GetOperationsByCursor") {
				response, status = baseFixture(req.URL.Path, account, cursor)
			} else {
				response, status = bondResponse(req.URL.Path, body)
			}
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(response)), Request: req}, nil
	})
	return newReadOnlyAdapter(func(context.Context) (string, error) { return "mock-secret-token", nil }, rt, clock), calls
}

func advancingClock(start time.Time, step time.Duration) func() time.Time {
	var n atomic.Int64
	return func() time.Time { return start.Add(time.Duration(n.Add(1)) * step) }
}

func TestReadOnlyBundleFakeTransportAndCompletionTime(t *testing.T) {
	a, calls := fakeReadOnly(t, nil, advancingClock(testNow, 100*time.Millisecond))
	b, err := a.CollectBundle(context.Background(), "synthetic-bond-1", bondFrom, bondTo)
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 17 || len(b.Accounts.Accounts) != 2 || len(b.Accounts.RawPages) != 9 || len(b.Bond.RawPages) != 8 || !b.Accounts.IntegrityOK() || !b.Bond.IntegrityOK() || b.Accounts.Mode != ReadOnlyContractMode || b.Bond.Mode != ReadOnlyContractMode || !b.Accounts.AsOf.Equal(b.Bond.AsOf) || !b.Accounts.AsOf.After(b.Bond.RetrievedAt) || b.Accounts.DecisionReady || b.Bond.DecisionReady {
		t.Fatal("bundle contract or temporal seal invalid")
	}
	encoded, _ := json.Marshal(b)
	for _, secret := range []string{"mock-secret-token", "account-a", "account-b", "SYNFIGI1"} {
		if strings.Contains(string(encoded), secret) || strings.Contains(fmt.Sprintf("%+v", b), secret) {
			t.Fatalf("bundle format leaked %s", secret)
		}
	}
	var logs bytes.Buffer
	slog.New(slog.NewTextHandler(&logs, nil)).Info("bundle", slog.Any("value", b))
	slog.New(slog.NewJSONHandler(&logs, nil)).Info("bundle", slog.Any("value", b))
	if strings.Contains(logs.String(), "mock-secret-token") || strings.Contains(logs.String(), "account-a") {
		t.Fatal("structured log leaked bundle")
	}
}

func TestReadOnlyBundlePinsCredentialAcrossSources(t *testing.T) {
	issued, requests := 0, 0
	a := newReadOnlyAdapter(func(context.Context) (string, error) {
		issued++
		if issued == 1 {
			return "first-mock-token", nil
		}
		return "second-mock-token", nil
	}, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		if req.Header.Get("Authorization") != "Bearer first-mock-token" {
			t.Error("account/bond cycle changed credential")
		}
		var body map[string]any
		if json.NewDecoder(req.Body).Decode(&body) != nil {
			t.Fatal("bad request body")
		}
		account, _ := body["accountId"].(string)
		cursor, _ := body["cursor"].(string)
		var raw string
		var status int
		if strings.HasSuffix(req.URL.Path, "/GetAccounts") || strings.HasSuffix(req.URL.Path, "/GetPositions") || strings.HasSuffix(req.URL.Path, "/GetOrders") || strings.HasSuffix(req.URL.Path, "/GetOperationsByCursor") {
			raw, status = baseFixture(req.URL.Path, account, cursor)
		} else {
			raw, status = bondResponse(req.URL.Path, body)
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(raw)), Request: req}, nil
	}), advancingClock(testNow, 100*time.Millisecond))
	if _, err := a.CollectBundle(context.Background(), "synthetic-bond-1", bondFrom, bondTo); err != nil || issued != 1 || requests != 17 {
		t.Fatalf("bundle credential not pinned: issued=%d requests=%d err=%v", issued, requests, err)
	}
}

func TestReadOnlyTransportRedactsAndRejectsUnsafe(t *testing.T) {
	if _, err := NewReadOnlyAdapter(func(context.Context) (string, error) { return "x", nil }, false); !errors.Is(err, ErrReadOnlyDisabled) {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		override func(string, string, string, map[string]any) (string, int, bool)
		want     error
	}{
		{"unauthorized", func(path, _, _ string, _ map[string]any) (string, int, bool) {
			if strings.HasSuffix(path, "/GetAccounts") {
				return `{"secret":"mock-secret-token account-a"}`, 401, true
			}
			return "", 0, false
		}, ErrReadOnlyAuth},
		{"server-error", func(path, _, _ string, _ map[string]any) (string, int, bool) {
			if strings.HasSuffix(path, "/GetAccounts") {
				return `{"secret":"mock-secret-token account-a"}`, 503, true
			}
			return "", 0, false
		}, ErrReadOnlyHTTP},
		{"malformed", func(path, _, _ string, _ map[string]any) (string, int, bool) {
			if strings.HasSuffix(path, "/GetAccounts") {
				return `{"accounts":null,"secret":"mock-secret-token account-a"}`, 200, true
			}
			return "", 0, false
		}, ErrReadOnlyUnsafe},
		{"oversize", func(path, _, _ string, _ map[string]any) (string, int, bool) {
			if strings.HasSuffix(path, "/GetAccounts") {
				return strings.Repeat("x", (4<<20)+1), 200, true
			}
			return "", 0, false
		}, ErrReadOnlyUnsafe},
		{"full-access", func(path, _, _ string, _ map[string]any) (string, int, bool) {
			if strings.HasSuffix(path, "/GetAccounts") {
				body, _ := baseFixture(path, "", "")
				return strings.ReplaceAll(body, "ACCOUNT_ACCESS_LEVEL_READ_ONLY", "ACCOUNT_ACCESS_LEVEL_FULL_ACCESS"), 200, true
			}
			return "", 0, false
		}, ErrReadOnlyAuth},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := fakeReadOnly(t, tc.override, advancingClock(testNow, 100*time.Millisecond))
			_, err := a.CollectBundle(context.Background(), "synthetic-bond-1", bondFrom, bondTo)
			if !errors.Is(err, tc.want) || strings.Contains(err.Error(), "mock-secret-token") || strings.Contains(err.Error(), "account-a") {
				t.Fatalf("unsafe error %v", err)
			}
		})
	}
	badToken := newReadOnlyAdapter(func(context.Context) (string, error) { return "", errors.New("mock-secret-token account-a") }, roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("request should not leave transport")
		return nil, nil
	}), func() time.Time { return testNow })
	if _, err := badToken.CollectBundle(context.Background(), "synthetic-bond-1", bondFrom, bondTo); !errors.Is(err, ErrReadOnlyAuth) || strings.Contains(err.Error(), "mock-secret-token") {
		t.Fatalf("callback error leaked: %v", err)
	}
}

func TestReadOnlyRetryAfterAndTemporalRefusal(t *testing.T) {
	a, _ := fakeReadOnly(t, func(path, _, _ string, _ map[string]any) (string, int, bool) {
		if strings.HasSuffix(path, "/GetAccounts") {
			return `{}`, 429, true
		}
		return "", 0, false
	}, func() time.Time { return testNow })
	if _, err := a.CollectBundle(context.Background(), "synthetic-bond-1", bondFrom, bondTo); !errors.Is(err, ErrReadOnlyLimited) {
		t.Fatal(err)
	}
	// An exchange timestamp inside the private upper bound but after actual
	// completion cannot remain a valid indicative quote.
	a, _ = fakeReadOnly(t, func(path, _, _ string, _ map[string]any) (string, int, bool) {
		if strings.HasSuffix(path, "/GetOrderBook") {
			body, _ := bondResponse(path, nil)
			return strings.Replace(body, "2026-10-29T11:59:00Z", "2026-10-29T12:00:10Z", 1), 200, true
		}
		return "", 0, false
	}, advancingClock(testNow, 100*time.Millisecond))
	b, err := a.CollectBundle(context.Background(), "synthetic-bond-1", bondFrom, bondTo)
	if err != nil {
		t.Fatal(err)
	}
	if b.Bond.Indicative != nil {
		t.Fatal("future exchange book priced")
	}
	a, _ = fakeReadOnly(t, func(path, _, _ string, _ map[string]any) (string, int, bool) {
		if strings.HasSuffix(path, "/GetOrderBook") {
			body, _ := bondResponse(path, nil)
			return strings.Replace(body, "2026-10-29T11:59:00Z", "2026-10-29T11:57:59Z", 1), 200, true
		}
		return "", 0, false
	}, advancingClock(testNow, 100*time.Millisecond))
	b, err = a.CollectBundle(context.Background(), "synthetic-bond-1", bondFrom, bondTo)
	if err != nil || b.Bond.Indicative != nil {
		t.Fatalf("stale exchange book priced: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a, _ = fakeReadOnly(t, nil, func() time.Time { return testNow })
	if _, err := a.CollectBundle(ctx, "synthetic-bond-1", bondFrom, bondTo); !errors.Is(err, ErrReadOnlyInterrupted) {
		t.Fatalf("cancellation lost: %v", err)
	}
}

func TestBearerTransportPinAndRetryAfterReset(t *testing.T) {
	issued := 0
	status := http.StatusTooManyRequests
	headerValue := "3"
	auth := &bearerTransport{clock: func() time.Time { return testNow }, token: func(context.Context) (string, error) { issued++; return "mock-secret-token", nil }, next: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		header := http.Header{"Retry-After": []string{headerValue}}
		return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(`{}`)), Request: req}, nil
	})}
	for _, target := range []struct{ method, url string }{{http.MethodPost, "https://evil.example" + accountsPath}, {http.MethodPost, "http://invest-public-api.tbank.ru" + accountsPath}, {http.MethodGet, productionRESTOrigin + accountsPath}, {http.MethodPost, productionRESTOrigin + accountsPath + "?token=bad"}, {http.MethodPost, productionRESTOrigin + "/rest/tinkoff.public.invest.api.contract.v1.OrdersService/PostOrder"}} {
		bad, _ := http.NewRequest(target.method, target.url, nil)
		if _, err := auth.RoundTrip(bad); !errors.Is(err, ErrReadOnlyDisabled) || issued != 0 {
			t.Fatal("untrusted request received bearer")
		}
	}
	req, _ := http.NewRequest(http.MethodPost, productionRESTOrigin+accountsPath, nil)
	if _, err := auth.RoundTrip(req); err != nil || auth.delay() != 3*time.Second {
		t.Fatalf("retry header lost: %v %v", err, auth.delay())
	}
	headerValue = testNow.Add(5 * time.Second).Format(http.TimeFormat)
	if _, err := auth.RoundTrip(req); err != nil || auth.delay() != 5*time.Second {
		t.Fatalf("date retry header lost: %v %v", err, auth.delay())
	}
	status = http.StatusOK
	if _, err := auth.RoundTrip(req); err != nil || auth.delay() != 0 {
		t.Fatalf("stale retry retained: %v %v", err, auth.delay())
	}
	auth.next = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("mock-secret-token https://evil.example/account-a")
	})
	if _, err := auth.RoundTrip(req); !errors.Is(err, ErrReadOnlyHTTP) || strings.Contains(err.Error(), "mock-secret-token") || strings.Contains(err.Error(), "account-a") {
		t.Fatalf("downstream error leaked: %v", err)
	}
}

func TestReadOnlyRedirectRefused(t *testing.T) {
	calls := 0
	a := newReadOnlyAdapter(func(context.Context) (string, error) { return "mock-secret-token", nil }, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": []string{"https://evil.example/steal"}}, Body: io.NopCloser(strings.NewReader(`{}`)), Request: req}, nil
	}), func() time.Time { return testNow })
	if _, err := a.CollectBundle(context.Background(), "synthetic-bond-1", bondFrom, bondTo); !errors.Is(err, ErrReadOnlyHTTP) || calls != 1 {
		t.Fatalf("redirect followed: %v calls=%d", err, calls)
	}
}
