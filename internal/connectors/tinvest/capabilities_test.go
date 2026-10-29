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
	"testing"
	"time"
)

const capabilityAccountsFixture = `{"accounts":[{"id":"account-a","type":"ACCOUNT_TYPE_TINKOFF","status":"ACCOUNT_STATUS_OPEN","accessLevel":"ACCOUNT_ACCESS_LEVEL_READ_ONLY","name":"private-a"},{"id":"account-b","type":"ACCOUNT_TYPE_TINKOFF","status":"ACCOUNT_STATUS_OPEN","accessLevel":"ACCOUNT_ACCESS_LEVEL_READ_ONLY"},{"id":"account-c","type":"ACCOUNT_TYPE_TINKOFF","status":"ACCOUNT_STATUS_CLOSED","accessLevel":"ACCOUNT_ACCESS_LEVEL_READ_ONLY"},{"id":"other-iis","type":"ACCOUNT_TYPE_TINKOFF_IIS","status":"ACCOUNT_STATUS_OPEN","accessLevel":"ACCOUNT_ACCESS_LEVEL_READ_ONLY"}]}`
const capabilityInfoFixture = `{"qualStatus":true,"premStatus":false,"qualifiedForWorkWith":["bond","structured_bonds"],"tariff":"invented","userId":"private-user"}`
const capabilityTariffFixture = `{"unaryLimits":[{"limitPerMinute":100,"limitPerSecond":2,"methods":["GetAccounts","GetInfo"]},{"limitPerMinute":0,"limitPerSecond":0,"methods":["GetUserTariff"]}],"streamLimits":[]}`

func capabilityRoster() CapabilityRoster {
	return CapabilityRoster{ExpectedOpenIDs: []string{"account-a", "account-b"}, ExpectedClosedIDs: []string{"account-c"}}
}

func capabilityFake(t *testing.T, mutate func(string, string) (string, int), clock func() time.Time) *ReadOnlyAdapter {
	t.Helper()
	a, _ := fakeReadOnly(t, func(path, _, _ string, body map[string]any) (string, int, bool) {
		var raw string
		switch path {
		case accountsPath:
			if body["status"] != "ACCOUNT_STATUS_ALL" {
				t.Error("account roster did not request ALL")
			}
			raw = capabilityAccountsFixture
		case infoPath:
			raw = capabilityInfoFixture
		case tariffPath:
			raw = capabilityTariffFixture
		default:
			t.Errorf("unexpected capability path %s", path)
		}
		if mutate != nil {
			replaced, status := mutate(path, raw)
			return replaced, status, true
		}
		return raw, 200, true
	}, clock)
	return a
}

func TestCapabilityEnvelopeSanitizedAndDeterministic(t *testing.T) {
	clock := func() time.Time { return testNow }
	a := capabilityFake(t, nil, clock)
	s, err := a.CollectCapabilities(context.Background(), capabilityRoster())
	if err != nil {
		t.Fatal(err)
	}
	if s.Version != CapabilityVersion || s.Mode != ReadOnlyContractMode || s.State != "TOKEN_VISIBLE_ROSTER_MATCHED" || s.CoverageState != "COVERAGE_UNKNOWN" || s.OpenOrdinaryCount != 2 || s.ClosedOrdinaryCount != 1 || s.ExcludedOtherCount != 1 || !s.ExpectedRosterMatched || !s.QualStatusKnown || !s.TestAccessKnown || !s.UnaryQuotaObserved || s.UnaryMethodCount != 3 || s.ZeroQuotaMethodCount != 1 || s.AllOwnerAccountsKnown || s.OwnerBondEligibilityKnown || s.DecisionReady || len(s.Sources) != 3 || len(s.Digest) != 64 {
		t.Fatalf("unsafe summary: %+v", s)
	}
	for _, source := range s.Sources {
		if source.RetrievedAt != testNow || len(source.RequestSHA256) != 64 || len(source.ResponseSHA256) != 64 {
			t.Fatal("source lineage missing")
		}
	}
	again, err := capabilityFake(t, nil, clock).CollectCapabilities(context.Background(), capabilityRoster())
	if err != nil || s.Digest != again.Digest {
		t.Fatalf("capability digest not deterministic: %v", err)
	}
	encoded, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	r := capabilityRoster()
	rawSpec, _ := json.Marshal(r)
	var logs bytes.Buffer
	slog.New(slog.NewTextHandler(&logs, nil)).Info("capabilities", slog.Any("roster", r), slog.Any("summary", s))
	slog.New(slog.NewJSONHandler(&logs, nil)).Info("capabilities", slog.Any("roster", r), slog.Any("summary", s))
	for _, value := range []string{string(encoded), string(rawSpec), fmt.Sprintf("%+v", r), logs.String()} {
		for _, secret := range []string{"account-a", "account-b", "account-c", "private-user", "private-a", "mock-secret-token", "observed_qual_status", "observed_test_access_count", "structured_bonds"} {
			if strings.Contains(value, secret) {
				t.Fatalf("capability output leaked %s", secret)
			}
		}
	}
}

func TestCapabilityKnownFalseAndEmptyTests(t *testing.T) {
	qualified, count, err := capabilityInfo([]byte(`{"qualStatus":false,"qualifiedForWorkWith":[]}`))
	if err != nil || qualified || count != 0 {
		t.Fatalf("explicit false/empty misparsed: %v", err)
	}
	a := capabilityFake(t, func(path, raw string) (string, int) {
		if path == infoPath {
			return `{"qualStatus":false,"qualifiedForWorkWith":[]}`, 200
		}
		return raw, 200
	}, func() time.Time { return testNow })
	s, err := a.CollectCapabilities(context.Background(), capabilityRoster())
	if err != nil || !s.QualStatusKnown || !s.TestAccessKnown {
		t.Fatalf("explicit false/empty lost: %+v %v", s, err)
	}
}

func TestCapabilityFailsClosedOnRosterAndDefaultGaps(t *testing.T) {
	for _, tc := range []struct {
		name   string
		path   string
		mutate func(string) string
		status int
		want   error
	}{
		{"missing-closed", accountsPath, func(raw string) string {
			return strings.Replace(raw, `,{"id":"account-c","type":"ACCOUNT_TYPE_TINKOFF","status":"ACCOUNT_STATUS_CLOSED","accessLevel":"ACCOUNT_ACCESS_LEVEL_READ_ONLY"}`, "", 1)
		}, 200, ErrReadOnlyUnsafe},
		{"duplicate-id", accountsPath, func(raw string) string { return strings.Replace(raw, `"id":"account-b"`, `"id":"account-a"`, 1) }, 200, ErrReadOnlyUnsafe},
		{"changed-status", accountsPath, func(raw string) string {
			return strings.Replace(raw, `"id":"account-c","type":"ACCOUNT_TYPE_TINKOFF","status":"ACCOUNT_STATUS_CLOSED"`, `"id":"account-c","type":"ACCOUNT_TYPE_TINKOFF","status":"ACCOUNT_STATUS_OPEN"`, 1)
		}, 200, ErrReadOnlyUnsafe},
		{"hidden-access", accountsPath, func(raw string) string {
			return strings.Replace(raw, `"id":"account-c","type":"ACCOUNT_TYPE_TINKOFF","status":"ACCOUNT_STATUS_CLOSED","accessLevel":"ACCOUNT_ACCESS_LEVEL_READ_ONLY"`, `"id":"account-c","type":"ACCOUNT_TYPE_TINKOFF","status":"ACCOUNT_STATUS_CLOSED","accessLevel":"ACCOUNT_ACCESS_LEVEL_NO_ACCESS"`, 1)
		}, 200, ErrReadOnlyUnsafe},
		{"unknown-type", accountsPath, func(raw string) string {
			return strings.Replace(raw, "ACCOUNT_TYPE_TINKOFF_IIS", "ACCOUNT_TYPE_NEW", 1)
		}, 200, ErrReadOnlyUnsafe},
		{"missing-status", accountsPath, func(raw string) string { return strings.Replace(raw, `"status":"ACCOUNT_STATUS_CLOSED",`, "", 1) }, 200, ErrReadOnlyUnsafe},
		{"duplicate-json-key", accountsPath, func(raw string) string {
			return strings.Replace(raw, `"status":"ACCOUNT_STATUS_OPEN"`, `"status":"ACCOUNT_STATUS_OPEN","status":"ACCOUNT_STATUS_CLOSED"`, 1)
		}, 200, ErrReadOnlyUnsafe},
		{"missing-qual", infoPath, func(string) string { return `{"qualifiedForWorkWith":[]}` }, 200, ErrReadOnlyUnsafe},
		{"missing-test-list", infoPath, func(string) string { return `{"qualStatus":false}` }, 200, ErrReadOnlyUnsafe},
		{"missing-unary", tariffPath, func(string) string { return `{}` }, 200, ErrReadOnlyUnsafe},
		{"missing-per-second", tariffPath, func(string) string { return `{"unaryLimits":[{"limitPerMinute":2,"methods":["GetAccounts"]}]}` }, 200, ErrReadOnlyUnsafe},
		{"duplicate-method", tariffPath, func(string) string {
			return `{"unaryLimits":[{"limitPerMinute":2,"limitPerSecond":1,"methods":["GetAccounts","GetAccounts"]}]}`
		}, 200, ErrReadOnlyUnsafe},
		{"negative-quota", tariffPath, func(string) string {
			return `{"unaryLimits":[{"limitPerMinute":-1,"limitPerSecond":1,"methods":["GetAccounts"]}]}`
		}, 200, ErrReadOnlyUnsafe},
		{"unauthorized", accountsPath, func(string) string { return `{"token":"mock-secret-token","account":"account-a"}` }, 401, ErrReadOnlyAuth},
		{"rate-limited", infoPath, func(string) string { return `{"token":"mock-secret-token","account":"account-a"}` }, 429, ErrReadOnlyLimited},
		{"server-error", tariffPath, func(string) string { return `{"token":"mock-secret-token","account":"account-a"}` }, 503, ErrReadOnlyHTTP},
		{"malformed", tariffPath, func(string) string { return `{oops` }, 200, ErrReadOnlyUnsafe},
		{"oversize", tariffPath, func(string) string { return strings.Repeat("x", (4<<20)+1) }, 200, ErrReadOnlyUnsafe},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := capabilityFake(t, func(path, raw string) (string, int) {
				if path == tc.path {
					return tc.mutate(raw), tc.status
				}
				return raw, 200
			}, func() time.Time { return testNow })
			s, err := a.CollectCapabilities(context.Background(), capabilityRoster())
			if !errors.Is(err, tc.want) || s.State != "" || strings.Contains(err.Error(), "mock-secret-token") || strings.Contains(err.Error(), "account-a") {
				t.Fatalf("unsafe failure: %+v %v", s, err)
			}
		})
	}
	for _, r := range []CapabilityRoster{{}, {ExpectedOpenIDs: []string{"account-a", "account-a"}}, {ExpectedOpenIDs: []string{"account-a"}, ExpectedClosedIDs: []string{"account-a"}}} {
		if _, err := capabilityFake(t, nil, func() time.Time { return testNow }).CollectCapabilities(context.Background(), r); !errors.Is(err, ErrReadOnlyUnsafe) {
			t.Fatalf("bad expected roster accepted: %v", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := capabilityFake(t, nil, func() time.Time { return testNow }).CollectCapabilities(ctx, capabilityRoster()); !errors.Is(err, ErrReadOnlyInterrupted) {
		t.Fatalf("cancellation lost: %v", err)
	}
	if _, err := (&ReadOnlyAdapter{probe: &Probe{}, clock: func() time.Time { return testNow }}).CollectCapabilities(context.Background(), capabilityRoster()); !errors.Is(err, ErrReadOnlyDisabled) {
		t.Fatalf("nil auth accepted: %v", err)
	}
	interruptedToken := newReadOnlyAdapter(func(context.Context) (string, error) { return "", context.Canceled }, roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("canceled token callback reached HTTP")
		return nil, nil
	}), func() time.Time { return testNow })
	if _, err := interruptedToken.CollectCapabilities(context.Background(), capabilityRoster()); !errors.Is(err, ErrReadOnlyInterrupted) {
		t.Fatalf("token cancellation mislabeled: %v", err)
	}
}

func TestCapabilityTemporalPageRefusal(t *testing.T) {
	for _, tc := range []struct {
		name  string
		clock func() time.Time
	}{
		{"before-cycle-start", sequenceClock(testNow, testNow.Add(-time.Second), testNow, testNow, testNow)},
		{"after-completion", sequenceClock(testNow, testNow.Add(time.Second), testNow.Add(2*time.Second), testNow.Add(3*time.Second), testNow.Add(2*time.Second))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := capabilityFake(t, nil, tc.clock)
			if s, err := a.CollectCapabilities(context.Background(), capabilityRoster()); !errors.Is(err, ErrReadOnlyUnsafe) || s.State != "" {
				t.Fatalf("temporal leak accepted: %+v %v", s, err)
			}
		})
	}
}

func sequenceClock(values ...time.Time) func() time.Time {
	index := 0
	return func() time.Time {
		if index >= len(values) {
			return values[len(values)-1]
		}
		value := values[index]
		index++
		return value
	}
}

func TestCapabilityCyclePinsCredentialAcrossMethods(t *testing.T) {
	issued, requests := 0, 0
	adapter := newReadOnlyAdapter(func(context.Context) (string, error) {
		issued++
		if issued == 1 {
			return "first-mock-token", nil
		}
		return "other-user-token", nil
	}, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		if req.Header.Get("Authorization") != "Bearer first-mock-token" {
			t.Error("capability methods used different credentials")
		}
		var raw string
		switch req.URL.Path {
		case accountsPath:
			raw = capabilityAccountsFixture
		case infoPath:
			raw = capabilityInfoFixture
		case tariffPath:
			raw = capabilityTariffFixture
		default:
			t.Errorf("unexpected path %s", req.URL.Path)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(raw)), Request: req}, nil
	}), func() time.Time { return testNow })
	if _, err := adapter.CollectCapabilities(context.Background(), capabilityRoster()); err != nil || issued != 1 || requests != 3 {
		t.Fatalf("cycle credential not pinned: issued=%d requests=%d err=%v", issued, requests, err)
	}
}
