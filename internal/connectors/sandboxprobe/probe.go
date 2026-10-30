// Package sandboxprobe contains one opt-in sandbox read, separate from owner ingestion.
package sandboxprobe

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

const (
	host        = "sandbox-invest-public-api.tbank.ru"
	methodURL   = "https://" + host + "/rest/tinkoff.public.invest.api.contract.v1.SandboxService/GetSandboxAccounts"
	maxBodySize = 128 << 10
	maxAccounts = 128
)

var ErrProbe = errors.New("sandbox read probe unavailable or response unsafe")

// A failure carries only a fixed diagnostic code, never provider or transport text.
type failure struct{ code string }

func (f *failure) Error() string { return "sandbox probe " + f.code }
func (f *failure) Unwrap() error { return ErrProbe }

func fail(code string) error { return &failure{code: code} }

// FailureCode returns an approved code or an empty string for unrelated errors.
func FailureCode(err error) string {
	var f *failure
	if errors.As(err, &f) {
		return f.code
	}
	return ""
}

// Result is a transient diagnostic, never an owner-account or decision snapshot.
type Result struct {
	State                string `json:"state"`
	HTTPStatus           int    `json:"http_status,omitempty"`
	AccountsFieldPresent bool   `json:"accounts_field_present"`
	AccountCount         *int   `json:"account_count,omitempty"`
	DecisionReady        bool   `json:"decision_ready"`
}

// Run performs only GetSandboxAccounts on the pinned sandbox REST host.
func Run(ctx context.Context, token string) (Result, error) {
	transport := newTransport()
	defer transport.CloseIdleConnections()
	return run(ctx, token, transport)
}

func newTransport() *http.Transport {
	return &http.Transport{
		Proxy:                  nil,
		DialContext:            (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host},
		ForceAttemptHTTP2:      true,
		MaxResponseHeaderBytes: 16 << 10,
	}
}

func run(ctx context.Context, token string, transport http.RoundTripper) (Result, error) {
	if ctx == nil || transport == nil {
		return Result{}, fail("PROBE_UNAVAILABLE")
	}
	if !ValidToken(token) {
		return Result{}, fail("CREDENTIAL_INVALID")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, methodURL, bytes.NewBufferString(`{"status":"ACCOUNT_STATUS_ALL"}`))
	if err != nil {
		return Result{}, fail("PROBE_UNAVAILABLE")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{
		Transport: transport,
		Timeout:   5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return Result{}, transportFailure(err)
	}
	defer resp.Body.Close()
	result := Result{HTTPStatus: resp.StatusCode}
	if resp.StatusCode != http.StatusOK {
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			result.State = "AUTH_UNAVAILABLE"
		case http.StatusTooManyRequests:
			result.State = "RATE_LIMITED"
		default:
			result.State = "HTTP_UNAVAILABLE"
		}
		return result, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodySize+1))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return Result{}, fail("NETWORK_TIMEOUT")
		}
		return Result{}, fail("RESPONSE_UNSAFE")
	}
	if len(body) > maxBodySize {
		return Result{}, fail("RESPONSE_UNSAFE")
	}
	envelope, err := decodeEnvelope(body)
	if err != nil {
		return Result{}, fail("RESPONSE_UNSAFE")
	}
	accountsRaw, ok := envelope["accounts"]
	if !ok || bytes.Equal(bytes.TrimSpace(accountsRaw), []byte("null")) {
		result.State = "SCHEMA_UNVERIFIED"
		return result, nil
	}
	result.AccountsFieldPresent = true
	var accounts []json.RawMessage
	if err := json.Unmarshal(accountsRaw, &accounts); err != nil || len(accounts) > maxAccounts || len(accountsRaw) == 0 || bytes.TrimSpace(accountsRaw)[0] != '[' {
		return Result{}, fail("RESPONSE_UNSAFE")
	}
	for _, raw := range accounts {
		account, err := decodeEnvelope(raw)
		if err != nil {
			return Result{}, fail("RESPONSE_UNSAFE")
		}
		var id string
		if err := json.Unmarshal(account["id"], &id); err != nil || id == "" {
			return Result{}, fail("RESPONSE_UNSAFE")
		}
	}
	count := len(accounts)
	result.AccountCount = &count
	result.State = "SANDBOX_READ_ONLY_OBSERVED"
	return result, nil
}

func decodeEnvelope(body []byte) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return nil, ErrProbe
	}
	fields := make(map[string]json.RawMessage)
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return nil, ErrProbe
		}
		name, ok := key.(string)
		if !ok || fields[name] != nil {
			return nil, ErrProbe
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, ErrProbe
		}
		fields[name] = value
	}
	end, err := decoder.Token()
	if err != nil || end != json.Delim('}') || decoder.Decode(new(any)) != io.EOF {
		return nil, ErrProbe
	}
	return fields, nil
}

func transportFailure(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return fail("NETWORK_TIMEOUT")
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return fail("NETWORK_DNS_UNAVAILABLE")
	}
	var certificate *tls.CertificateVerificationError
	var unknownAuthority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var recordHeader tls.RecordHeaderError
	if errors.As(err, &certificate) || errors.As(err, &unknownAuthority) || errors.As(err, &hostname) || errors.As(err, &recordHeader) {
		return fail("NETWORK_TLS_UNAVAILABLE")
	}
	var operation *net.OpError
	if errors.As(err, &operation) {
		return fail("NETWORK_CONNECTION_UNAVAILABLE")
	}
	return fail("NETWORK_UNAVAILABLE")
}

// ValidToken checks syntax without inspecting token claims or exposing its bytes.
func ValidToken(token string) bool {
	if token == "" || len(token) > 8192 || strings.ContainsAny(token, " \t\r\n") {
		return false
	}
	for _, ch := range token {
		if ch < 0x21 || ch > 0x7e {
			return false
		}
	}
	return true
}
