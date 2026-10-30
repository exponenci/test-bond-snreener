package sandboxprobe

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
)

type tripFunc func(*http.Request) (*http.Response, error)

func (f tripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func reply(status int, body string, header http.Header) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: header}
}

func TestPinnedSandboxReadOnlyRequest(t *testing.T) {
	const secret = "mock-only-secret-token"
	calls := 0
	transport := tripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.String() != methodURL || req.URL.Host != host || req.URL.Scheme != "https" || req.Method != http.MethodPost || req.Header.Get("Authorization") != "Bearer "+secret || req.Header.Get("Content-Type") != "application/json" {
			t.Fatal("sandbox request shape changed")
		}
		body, err := io.ReadAll(req.Body)
		if err != nil || string(body) != `{"status":"ACCOUNT_STATUS_ALL"}` {
			t.Fatal("sandbox read request body changed")
		}
		return reply(200, `{"accounts":[{"id":"private-account","name":"private-name"}]}`, nil), nil
	})
	result, err := run(context.Background(), secret, transport)
	if err != nil || calls != 1 || result.State != "SANDBOX_READ_ONLY_OBSERVED" || result.AccountCount == nil || *result.AccountCount != 1 || !result.AccountsFieldPresent || result.DecisionReady {
		t.Fatalf("unexpected sanitized result: %+v %v", result, err)
	}
	if strings.Contains(toJSON(result), secret) || strings.Contains(toJSON(result), "private-account") || strings.Contains(toJSON(result), "private-name") {
		t.Fatal("sensitive response escaped")
	}
}

func TestSandboxTransportCannotUseProxyOrProductionTLSName(t *testing.T) {
	transport := newTransport()
	defer transport.CloseIdleConnections()
	if transport.Proxy != nil || transport.TLSClientConfig == nil || transport.TLSClientConfig.ServerName != host || transport.TLSClientConfig.InsecureSkipVerify || !transport.ForceAttemptHTTP2 || transport.MaxResponseHeaderBytes != 16<<10 {
		t.Fatal("sandbox transport loosened")
	}
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:9999")
	if transport.Proxy != nil {
		t.Fatal("environment proxy enabled")
	}
}

func TestSandboxProbeRedactsErrorsAndNeverFollowsRedirect(t *testing.T) {
	const secret = "mock-only-secret-token"
	cases := []struct {
		name   string
		status int
		state  string
	}{
		{"auth", 401, "AUTH_UNAVAILABLE"},
		{"forbidden", 403, "AUTH_UNAVAILABLE"},
		{"limited", 429, "RATE_LIMITED"},
		{"server", 503, "HTTP_UNAVAILABLE"},
		{"redirect", 302, "HTTP_UNAVAILABLE"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			result, err := run(context.Background(), secret, tripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				return reply(tc.status, `{"id":"private-account","token":"`+secret+`"}`, http.Header{"Location": []string{"https://invest-public-api.tbank.ru/rest/unsafe"}}), nil
			}))
			if err != nil || calls != 1 || result.State != tc.state || result.HTTPStatus != tc.status || strings.Contains(toJSON(result), secret) || strings.Contains(toJSON(result), "private-account") {
				t.Fatalf("unsafe status result: %+v %v", result, err)
			}
		})
	}
	result, err := run(context.Background(), secret, tripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("private-account " + secret)
	}))
	if !errors.Is(err, ErrProbe) || failureCode(err) != "NETWORK_UNAVAILABLE" || result.State != "" || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "private-account") {
		t.Fatal("transport failure leaked payload")
	}
}

func TestSandboxProbeSanitizedTransportStages(t *testing.T) {
	cases := []struct {
		name string
		err  error
		code string
	}{
		{"dns", &net.DNSError{Err: "secret DNS detail"}, "NETWORK_DNS_UNAVAILABLE"},
		{"tls", x509.UnknownAuthorityError{}, "NETWORK_TLS_UNAVAILABLE"},
		{"connection", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("private address")}, "NETWORK_CONNECTION_UNAVAILABLE"},
		{"timeout", context.DeadlineExceeded, "NETWORK_TIMEOUT"},
		{"other", errors.New("private-account token"), "NETWORK_UNAVAILABLE"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := run(context.Background(), "mock-token", tripFunc(func(*http.Request) (*http.Response, error) {
				return nil, tc.err
			}))
			if failureCode(err) != tc.code || strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "secret") {
				t.Fatalf("unsafe stage: %v", err)
			}
		})
	}
}

type failingBody struct{ err error }

func (body failingBody) Read([]byte) (int, error) { return 0, body.err }
func (failingBody) Close() error                  { return nil }

func TestSandboxProbeSanitizesResponseReadFailures(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
	}{
		{context.DeadlineExceeded, "NETWORK_TIMEOUT"},
		{errors.New("private-account token"), "RESPONSE_UNSAFE"},
	} {
		_, err := run(context.Background(), "mock-token", tripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: failingBody{err: tc.err}}, nil
		}))
		if FailureCode(err) != tc.code || strings.Contains(err.Error(), "private") {
			t.Fatalf("unsafe body-read diagnostic: %v", err)
		}
	}
}

func TestSandboxProbeBoundsAndSchema(t *testing.T) {
	cases := []struct {
		name, body, state string
		wantError         bool
		wantCount         *int
	}{
		{"empty", `{"accounts":[]}`, "SANDBOX_READ_ONLY_OBSERVED", false, intPtr(0)},
		{"omitted", `{}`, "SCHEMA_UNVERIFIED", false, nil},
		{"null", `{"accounts":null}`, "SCHEMA_UNVERIFIED", false, nil},
		{"non-array", `{"accounts":{}}`, "", true, nil},
		{"missing-id", `{"accounts":[{}]}`, "", true, nil},
		{"duplicate-accounts", `{"accounts":[],"accounts":[{"id":"private"}]}`, "", true, nil},
		{"duplicate-id", `{"accounts":[{"id":"private-a","id":"private-b"}]}`, "", true, nil},
		{"trailing", `{"accounts":[]} {}`, "", true, nil},
		{"oversize", strings.Repeat("x", maxBodySize+1), "", true, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := run(context.Background(), "mock-token", tripFunc(func(*http.Request) (*http.Response, error) {
				return reply(200, tc.body, nil), nil
			}))
			if (err != nil) != tc.wantError || (tc.wantError && failureCode(err) != "RESPONSE_UNSAFE") || result.State != tc.state || (tc.wantCount != nil && (result.AccountCount == nil || *result.AccountCount != *tc.wantCount)) {
				t.Fatalf("schema result: %+v %v", result, err)
			}
		})
	}
	for _, token := range []string{"", "a b", "a\nBearer x", strings.Repeat("x", 8193)} {
		called := false
		_, err := run(context.Background(), token, tripFunc(func(*http.Request) (*http.Response, error) {
			called = true
			return nil, nil
		}))
		if !errors.Is(err, ErrProbe) || called {
			t.Fatal("invalid token reached transport")
		}
	}
}

func failureCode(err error) string {
	return FailureCode(err)
}

func intPtr(v int) *int { return &v }

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
