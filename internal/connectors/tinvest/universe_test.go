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

func universeJSON(rows []map[string]string) []byte {
	b, _ := json.Marshal(map[string]any{"instruments": rows})
	return b
}

func universeFake(base, all []byte, clock func() time.Time, token TokenSource) (*ReadOnlyAdapter, *int) {
	calls := 0
	if token == nil {
		token = func(context.Context) (string, error) { return "fixture-secret-token", nil }
	}
	a := newReadOnlyAdapter(token, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Host != "invest-public-api.tbank.ru" || req.Header.Get("Authorization") != "Bearer fixture-secret-token" {
			return nil, errors.New("fixture transport denied")
		}
		request, _ := io.ReadAll(req.Body)
		body := all
		if bytes.Contains(request, []byte("INSTRUMENT_STATUS_BASE")) {
			body = base
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(bytes.NewReader(body))}, nil
	}), clock)
	return a, &calls
}

func TestUniverseLargeResponseAndRedaction(t *testing.T) {
	now := time.Date(2026, 10, 30, 10, 0, 0, 0, time.UTC)
	rows := make([]map[string]string, 12000)
	for i := range rows {
		rows[i] = map[string]string{"uid": fmt.Sprintf("invented-uid-%05d", i), "figi": fmt.Sprintf("invented-figi-%05d", i), "isin": fmt.Sprintf("RU000%07d", i), "name": strings.Repeat("synthetic", 40)}
	}
	all := universeJSON(rows)
	if len(all) <= maxResponseBytes || len(all) >= maxUniverseBodyBytes {
		t.Fatalf("fixture size %d does not exercise method-specific cap", len(all))
	}
	base := universeJSON(rows[:300])
	tick := 0
	clock := func() time.Time { tick++; return now.Add(time.Duration(tick) * time.Second) }
	issued := 0
	a, calls := universeFake(base, all, clock, func(context.Context) (string, error) {
		issued++
		return "fixture-secret-token", nil
	})
	s, err := a.collectUniverseContract(context.Background())
	if err != nil || !s.BoundedResponsesComplete || s.BaseCount != 300 || s.AllCount != len(rows) || s.State != "COVERAGE_UNKNOWN" || s.DecisionReady || s.OwnerEligibilityKnown || issued != 1 || *calls != 2 {
		t.Fatalf("unexpected redacted summary: %v, %v, issued %d, calls %d", s, err, issued, *calls)
	}
	if s.BaseResponseSHA256 != digest(base) || s.AllResponseSHA256 != digest(all) || s.BaseRequestSHA256 == "" || s.AllRequestSHA256 == "" || s.BaseRequestSHA256 == s.AllRequestSHA256 || !s.BaseRetrievedAt.Before(s.AllRetrievedAt) || !s.AllRetrievedAt.Before(s.CompletedAt) {
		t.Fatal("source hash or retrieval ordering lost")
	}
	var log bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&log, nil))
	logger.Info("universe", "summary", s)
	j, _ := json.Marshal(s)
	for _, output := range []string{fmt.Sprintf("%+v", s), string(j), log.String()} {
		for _, secret := range []string{"invented-uid", "invented-figi", "RU000", "fixture-secret-token", "synthetic"} {
			if strings.Contains(output, secret) {
				t.Fatalf("sensitive source data in summary: %s", secret)
			}
		}
	}
}

func TestUniverseProjectionRetainsBoundedRawIntegrity(t *testing.T) {
	now := time.Date(2026, 10, 30, 10, 0, 0, 0, time.UTC)
	base := universeJSON([]map[string]string{{"uid": "synthetic-a", "figi": "SYNFIGI1", "isin": "RU000SYN0001"}})
	all := universeJSON([]map[string]string{{"uid": "synthetic-a", "figi": "SYNFIGI1", "isin": "RU000SYN0001"}, {"uid": "synthetic-b", "figi": "SYNFIGI2", "isin": "RU000SYN0002"}})
	a, calls := universeFake(base, all, func() time.Time { return now }, nil)
	p, err := a.collectUniverseProjectionContract(context.Background())
	if err != nil || !p.IntegrityOK() || *calls != 2 || len(p.Entries()) != 2 || p.Summary().DecisionReady {
		t.Fatalf("unsafe fixture projection: %v", err)
	}
	entries := p.Entries()
	entries[0].ISIN = "tampered copy"
	if !p.IntegrityOK() {
		t.Fatal("caller mutated sealed projection through copy")
	}
	p.entries[0].ISIN = "tampered internal"
	if p.IntegrityOK() {
		t.Fatal("typed projection mutation went unnoticed")
	}
	a, _ = universeFake(base, all, func() time.Time { return now }, nil)
	p, err = a.collectUniverseProjectionContract(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	p.allRaw[0] ^= 1
	if p.IntegrityOK() {
		t.Fatal("raw-body mutation went unnoticed")
	}
	live, err := NewReadOnlyAdapter(func(context.Context) (string, error) { return "unused", nil }, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := live.collectUniverseProjectionContract(context.Background()); !errors.Is(err, ErrReadOnlyDisabled) {
		t.Fatalf("production-origin collector invoked: %v", err)
	}
}

func TestSyntheticProjectionMissingCountsMatchAllEntriesAndContract(t *testing.T) {
	now := time.Date(2026, 10, 30, 10, 0, 0, 0, time.UTC)
	base := universeJSON([]map[string]string{{"uid": "synthetic-complete", "figi": "SYNFIGI1", "isin": "RU000SYN0001"}})
	all := universeJSON([]map[string]string{
		{"uid": "synthetic-complete", "figi": "SYNFIGI1", "isin": "RU000SYN0001"},
		{"uid": "synthetic-no-isin", "figi": "SYNFIGI2"},
		{"uid": "synthetic-no-figi", "isin": "RU000SYN0003"},
	})
	projection, err := SyntheticUniverseProjection(base, all, now)
	if err != nil {
		t.Fatal(err)
	}
	summary := projection.Summary()
	missingISIN, missingFIGI := 0, 0
	for _, entry := range projection.Entries() {
		if entry.ISIN == "" {
			missingISIN++
		}
		if entry.FIGI == "" {
			missingFIGI++
		}
	}
	if summary.MissingISINCount != missingISIN || summary.MissingFIGICount != missingFIGI || missingISIN != 1 || missingFIGI != 1 || !contains(summary.Gaps, "SECONDARY_IDENTIFIER_MAPPING_INCOMPLETE") || summary.DecisionReady {
		t.Fatalf("synthetic summary disagrees with ALL entries: %+v", summary)
	}
	adapter, _ := universeFake(base, all, func() time.Time { return now }, nil)
	contract, err := adapter.collectUniverseContract(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if summary.MissingISINCount != contract.MissingISINCount || summary.MissingFIGICount != contract.MissingFIGICount || summary.AllCount != contract.AllCount {
		t.Fatalf("synthetic and fake-transport diagnostics diverged: synthetic=%+v contract=%+v", summary, contract)
	}
}

func TestUniverseParserFailsClosed(t *testing.T) {
	bad := []string{
		`{}`,
		`{"instruments":null}`,
		`{"instruments":[]}`,
		`{"instruments":[{"uid":"a","uid":"b"}]}`,
		`{"instruments":[{"uid":"a","figi":"x","figi":"y"}]}`,
		`{"instruments":[{"uid":"a","isin":"x","isin":"y"}]}`,
		`{"instruments":[{"uid":"a","extra":{"x":1,"x":2}}]}`,
		`{"instruments":[{"uid":"a"}],"instruments":[{"uid":"b"}]}`,
		`{"instruments":[{"uid":"a"}],"hasNext":true}`,
		`{"instruments":[{"uid":"a"}],"unknown":1}`,
		`{"instruments":[{"uid":"a"},{"uid":"a"}]}`,
		`{"instruments":[{"uid":null}]}`,
		`{"instruments":[{"uid":"  "}]}`,
		`{"instruments":[{"uid":"a","isin":"bad id"}]}`,
		`{"instruments":[{"uid":"a"}]} {}`,
	}
	for _, raw := range bad {
		if _, _, err := parseUniverseBody([]byte(raw)); !errors.Is(err, ErrUnsafeData) {
			t.Errorf("accepted malformed response %s", raw)
		}
	}
	valid := []byte(`{"instruments":[{"uid":"a","isin":"shared"},{"uid":"b","isin":"shared"}]}`)
	rows, ambiguous, err := parseUniverseBody(valid)
	if err != nil || !ambiguous || len(rows) != 2 {
		t.Fatal("shared secondary identifier must preserve both UIDs and flag ambiguity")
	}
}

func TestUniverseCrossResponseAndTemporalGates(t *testing.T) {
	now := time.Date(2026, 10, 30, 10, 0, 0, 0, time.UTC)
	base := universeJSON([]map[string]string{{"uid": "a", "isin": "X"}})
	all := universeJSON([]map[string]string{{"uid": "b", "isin": "X"}})
	a, _ := universeFake(base, all, func() time.Time { return now }, nil)
	if _, err := a.collectUniverseContract(context.Background()); !errors.Is(err, ErrReadOnlyUnsafe) {
		t.Fatalf("BASE not subset of ALL: %v", err)
	}
	all = universeJSON([]map[string]string{{"uid": "a", "isin": "Y"}})
	a, _ = universeFake(base, all, func() time.Time { return now }, nil)
	if _, err := a.collectUniverseContract(context.Background()); !errors.Is(err, ErrReadOnlyUnsafe) {
		t.Fatalf("contradictory UID mapping: %v", err)
	}
	all = base
	tick := 0
	a, _ = universeFake(base, all, func() time.Time {
		tick++
		if tick == 4 {
			return now.Add(-time.Second)
		}
		return now
	}, nil)
	if _, err := a.collectUniverseContract(context.Background()); !errors.Is(err, ErrReadOnlyUnsafe) {
		t.Fatalf("future source retrieval: %v", err)
	}
	tick = 0
	a, _ = universeFake(base, all, func() time.Time {
		tick++
		if tick == 4 {
			return now.Add(3 * time.Minute)
		}
		return now
	}, nil)
	if _, err := a.collectUniverseContract(context.Background()); !errors.Is(err, ErrReadOnlyUnsafe) {
		t.Fatalf("stale source retrieval: %v", err)
	}
	tick = 0
	a, _ = universeFake(base, all, func() time.Time {
		tick++
		if tick == 2 {
			return now.Add(2 * time.Second)
		}
		if tick == 3 {
			return now.Add(time.Second)
		}
		return now
	}, nil)
	if _, err := a.collectUniverseContract(context.Background()); !errors.Is(err, ErrReadOnlyUnsafe) {
		t.Fatalf("reversed source retrieval order: %v", err)
	}
}

func TestUniverseMappingGapsAndRowCap(t *testing.T) {
	now := time.Date(2026, 10, 30, 10, 0, 0, 0, time.UTC)
	base := universeJSON([]map[string]string{{"uid": "a", "isin": "same"}})
	all := universeJSON([]map[string]string{{"uid": "a", "isin": "same"}, {"uid": "b", "isin": "same"}})
	a, _ := universeFake(base, all, func() time.Time { return now }, nil)
	s, err := a.collectUniverseContract(context.Background())
	if err != nil || !s.AmbiguousSecondaryIDs || s.MissingFIGICount != 2 || s.MissingISINCount != 0 || s.DecisionReady {
		t.Fatalf("mapping diagnostics lost: %+v %v", s, err)
	}
	if !strings.Contains(strings.Join(s.Gaps, "|"), "AMBIGUOUS_SECONDARY_IDENTIFIER_MAPPING") || !strings.Contains(strings.Join(s.Gaps, "|"), "SECONDARY_IDENTIFIER_MAPPING_INCOMPLETE") {
		t.Fatal("missing mapping gaps")
	}
	var body strings.Builder
	body.WriteString(`{"instruments":[`)
	for i := 0; i <= maxUniverseRows; i++ {
		if i != 0 {
			body.WriteByte(',')
		}
		fmt.Fprintf(&body, `{"uid":"fixture-%d"}`, i)
	}
	body.WriteString(`]}`)
	if _, _, err := parseUniverseBody([]byte(body.String())); !errors.Is(err, ErrUnsafeData) {
		t.Fatalf("row overflow accepted: %v", err)
	}
}

func TestUniverseLimitAndTokenPin(t *testing.T) {
	now := time.Date(2026, 10, 30, 10, 0, 0, 0, time.UTC)
	raw := universeJSON([]map[string]string{{"uid": "a"}})
	issued := 0
	a, calls := universeFake(raw, raw, func() time.Time { return now }, func(context.Context) (string, error) {
		issued++
		if issued > 1 {
			return "rotated-token", nil
		}
		return "fixture-secret-token", nil
	})
	if _, err := a.collectUniverseContract(context.Background()); err != nil || issued != 1 || *calls != 2 {
		t.Fatalf("credential was not pinned for two responses: %v, %d, %d", err, issued, *calls)
	}
	oversize := []byte(`{"instruments":[{"uid":"a","name":"` + strings.Repeat("x", maxUniverseBodyBytes) + `"}]}`)
	a, _ = universeFake(oversize, raw, func() time.Time { return now }, nil)
	if _, err := a.collectUniverseContract(context.Background()); !errors.Is(err, ErrReadOnlyUnsafe) {
		t.Fatalf("over-limit body accepted: %v", err)
	}
	if _, err := a.probe.postLimited(context.Background(), accountsPath, "", "", nil, maxResponseBytes+1); !errors.Is(err, ErrUnsafeData) {
		t.Fatalf("non-Bonds response cap bypass: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := a.collectUniverseContract(ctx); !errors.Is(err, ErrReadOnlyInterrupted) {
		t.Fatalf("cancel was not honored: %v", err)
	}
}
