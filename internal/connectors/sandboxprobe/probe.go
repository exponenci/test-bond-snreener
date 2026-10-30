// Package sandboxprobe contains one opt-in sandbox read, separate from owner ingestion.
package sandboxprobe

import (
	"bytes"
	"context"
	"crypto/tls"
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
	if ctx == nil || transport == nil || !validToken(token) {
		return Result{}, ErrProbe
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, methodURL, bytes.NewBufferString(`{"status":"ACCOUNT_STATUS_ALL"}`))
	if err != nil {
		return Result{}, ErrProbe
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
		return Result{}, ErrProbe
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
	if err != nil || len(body) > maxBodySize {
		return Result{}, ErrProbe
	}
	envelope, err := decodeEnvelope(body)
	if err != nil {
		return Result{}, ErrProbe
	}
	accountsRaw, ok := envelope["accounts"]
	if !ok || bytes.Equal(bytes.TrimSpace(accountsRaw), []byte("null")) {
		result.State = "SCHEMA_UNVERIFIED"
		return result, nil
	}
	result.AccountsFieldPresent = true
	var accounts []json.RawMessage
	if err := json.Unmarshal(accountsRaw, &accounts); err != nil || len(accounts) > maxAccounts || len(accountsRaw) == 0 || bytes.TrimSpace(accountsRaw)[0] != '[' {
		return Result{}, ErrProbe
	}
	for _, raw := range accounts {
		account, err := decodeEnvelope(raw)
		if err != nil {
			return Result{}, ErrProbe
		}
		var id string
		if err := json.Unmarshal(account["id"], &id); err != nil || id == "" {
			return Result{}, ErrProbe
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

func validToken(token string) bool {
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
