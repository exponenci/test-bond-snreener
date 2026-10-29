package reference

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

var referenceNow = time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)

func issPage(start, total, pageSize int, rows [][]string) string {
	block := map[string]any{
		"securitieslisting":        map[string]any{"metadata": map[string]any{"SECID": map[string]any{"type": "string"}, "BOARDID": map[string]any{"type": "string"}, "ISIN": map[string]any{"type": "string"}}, "columns": []string{"SECID", "BOARDID", "ISIN", "STATUS"}, "data": rows},
		"securitieslisting.cursor": map[string]any{"columns": []string{"INDEX", "TOTAL", "PAGESIZE"}, "data": [][]int{{start, total, pageSize}}},
	}
	b, _ := json.Marshal(block)
	return string(b)
}

func referenceProbe(t *testing.T, respond func(int) (string, int, string)) (*Probe, *httptest.Server) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != moexPath || r.Header.Get("Authorization") != "" || len(r.URL.Query()) != 1 {
			t.Errorf("unsafe request")
			w.WriteHeader(400)
			return
		}
		start, err := strconv.Atoi(r.URL.Query().Get("start"))
		if err != nil {
			t.Errorf("bad start")
			w.WriteHeader(400)
			return
		}
		body, status, mime := respond(start)
		w.Header().Set("Content-Type", mime)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	p, err := NewOfflineProbe(server.URL, true, func() time.Time { return referenceNow })
	if err != nil {
		t.Fatal(err)
	}
	return p, server
}

func fixtureRows() [][]string {
	return [][]string{
		{"SYN-PLAIN", "TQOB", "RU000SYN0001", "ACTIVE"},
		{"SYN-PLAIN", "TQOD", "RU000SYN0001", "ACTIVE"},
		{"SYN-AMORT", "TQOB", "RU000SYN0002", "ACTIVE"},
		{"SYN-OFFER", "TQOB", "RU000SYN0003", "ACTIVE"},
		{"SYN-RESTRICT", "TQOB", "RU000SYN0004", "RESTRICTED"},
	}
}

func TestMOEXOfflinePaginationAndIdentity(t *testing.T) {
	rows := fixtureRows()
	starts := []int{}
	p, server := referenceProbe(t, func(start int) (string, int, string) {
		starts = append(starts, start)
		if start == 0 {
			return issPage(0, 5, 3, rows[:2]), 200, "text/plain; charset=utf-8"
		}
		if start == 2 {
			return issPage(2, 5, 3, rows[2:]), 200, "application/json"
		}
		return `{}`, 400, "application/json"
	})
	defer server.Close()
	s, err := p.CollectMOEXListing(context.Background(), referenceNow, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(starts) != 2 || starts[0] != 0 || starts[1] != 2 || len(s.Rows) != 5 || len(s.RawPages) != 2 || s.TableSchemaSHA256 == "" || s.DecisionReady || !containsGap(s.Gaps, "MOEX_PROFIT_USE_AGREEMENT_UNVERIFIED") || !containsGap(s.Gaps, "MOEX_SUBSCRIBER_ENTITLEMENT_UNVERIFIED") || !containsGap(s.Gaps, "UNPINNED_LISTING_DATE_PAGE_RACE") || !containsGap(s.Gaps, "NEXT_DAY_LISTING_ONLY_NO_DELISTED_DEFAULTED_HISTORY") {
		t.Fatalf("bad partial snapshot: %+v", s)
	}
	for _, page := range s.RawPages {
		if hash(page.RawCopy()) != page.ResponseSHA256 || page.RetrievedAt != referenceNow {
			t.Fatal("raw lineage mismatch")
		}
	}
	m := s.MatchISIN("RU000SYN0001", "SYN-PLAIN")
	if m.State != "EXACT_REFERENCE_MATCH_NOT_ELIGIBILITY" || m.SECID != "SYN-PLAIN" || len(m.Boards) != 2 || m.Boards[0] != "TQOB" || m.Boards[1] != "TQOD" {
		t.Fatalf("cross-board mapping: %+v", m)
	}
	if s.MatchISIN("RU000SYN0004", "SYN-RESTRICT").State != "EXACT_REFERENCE_MATCH_NOT_ELIGIBILITY" || s.DecisionReady {
		t.Fatal("reference mapping became owner eligibility")
	}
	if !containsGap(s.MatchISIN("RU000MISSING", "SYN").Gaps, "ISIN_NOT_IN_BOUNDED_LISTING_FIXTURE") {
		t.Fatal("missing/delisted coverage silently filled")
	}
}

func TestMOEXMappingConflicts(t *testing.T) {
	base := MOEXSnapshot{RawPages: []RawObservation{{Source: moexPath}}}
	for _, tc := range []struct {
		rows []MOEXSecurity
		gap  string
	}{
		{[]MOEXSecurity{{SECID: "A", BOARDID: "X", ISIN: "RU1"}, {SECID: "B", BOARDID: "Y", ISIN: "RU1"}}, "CONFLICTING_ISIN_TO_SECID"},
		{[]MOEXSecurity{{SECID: "A", BOARDID: "X", ISIN: "RU1"}, {SECID: "A", BOARDID: "Y", ISIN: "RU2"}}, "CONFLICTING_SECID_TO_ISIN"},
	} {
		s := base
		s.Rows = tc.rows
		if !containsGap(s.MatchISIN("RU1", "").Gaps, tc.gap) {
			t.Fatalf("missing %s", tc.gap)
		}
	}
	s := base
	s.Rows = []MOEXSecurity{{SECID: "A", BOARDID: "X", ISIN: "RU1"}}
	if !containsGap(s.MatchISIN("RU1", "B").Gaps, "EXPECTED_SECID_MISMATCH") {
		t.Fatal("SECID mismatch accepted")
	}
}

func TestMOEXFailsClosed(t *testing.T) {
	good := func(start int) (string, int, string) {
		return issPage(start, 1, 1, [][]string{{"A", "B", "RU1", "ACTIVE"}}), 200, "text/plain"
	}
	for name, respond := range map[string]func(int) (string, int, string){
		"bad cursor": func(int) (string, int, string) {
			return issPage(1, 1, 1, [][]string{{"A", "B", "RU1", "ACTIVE"}}), 200, "text/plain"
		},
		"duplicate first cursor column": func(int) (string, int, string) {
			var payload map[string]any
			_ = json.Unmarshal([]byte(issPage(0, 1, 1, [][]string{{"A", "B", "RU1", "ACTIVE"}})), &payload)
			cursor := payload["securitieslisting.cursor"].(map[string]any)
			cursor["columns"] = []string{"INDEX", "INDEX", "TOTAL", "PAGESIZE"}
			cursor["data"] = [][]int{{0, 0, 1, 1}}
			b, _ := json.Marshal(payload)
			return string(b), 200, "text/plain"
		},
		"null metadata": func(int) (string, int, string) {
			var payload map[string]any
			_ = json.Unmarshal([]byte(issPage(0, 1, 1, [][]string{{"A", "B", "RU1", "ACTIVE"}})), &payload)
			payload["securitieslisting"].(map[string]any)["metadata"] = nil
			b, _ := json.Marshal(payload)
			return string(b), 200, "text/plain"
		},
		"empty nonterminal": func(int) (string, int, string) { return issPage(0, 2, 2, nil), 200, "text/plain" },
		"missing identity": func(int) (string, int, string) {
			return issPage(0, 1, 1, [][]string{{"A", "B", "", "ACTIVE"}}), 200, "text/plain"
		},
		"malformed":  func(int) (string, int, string) { return `{`, 200, "text/plain" },
		"rate limit": func(int) (string, int, string) { return `{}`, 429, "text/plain" },
		"wrong mime": func(int) (string, int, string) {
			return issPage(0, 1, 1, [][]string{{"A", "B", "RU1", "ACTIVE"}}), 200, "text/html"
		},
		"oversize": func(int) (string, int, string) { return strings.Repeat("x", maxPageBytes+1), 200, "text/plain" },
	} {
		t.Run(name, func(t *testing.T) {
			p, server := referenceProbe(t, respond)
			defer server.Close()
			_, err := p.CollectMOEXListing(context.Background(), referenceNow, time.Minute)
			if err == nil {
				t.Fatal("unsafe page accepted")
			}
			if name == "rate limit" && !errors.Is(err, ErrRateLimited) {
				t.Fatal(err)
			}
		})
	}
	p, server := referenceProbe(t, good)
	defer server.Close()
	if _, err := p.CollectMOEXListing(context.Background(), referenceNow.Add(-time.Minute), time.Minute); err == nil {
		t.Fatal("future retrieval accepted")
	}
	for _, url := range []string{"https://iss.moex.com", "http://iss.moex.com", "http://127.0.0.1:99/path"} {
		if _, err := NewOfflineProbe(url, true, nil); !errors.Is(err, ErrOfflineOnly) {
			t.Fatal("external/path URL accepted")
		}
	}
	if _, err := NewOfflineProbe(server.URL, false, nil); !errors.Is(err, ErrOfflineOnly) {
		t.Fatal("unapproved probe accepted")
	}
}

func curveRow(date string, values ...string) []byte {
	if len(values) == 0 {
		values = []string{"12.84", "13.26", "13.64", "13.97", "14.96", "15.55", "16.07", "16.25", "16.36", "16.40", "16.40", "16.40"}
	}
	return []byte("Date\t0,25\t0.5\t0.75\t1\t2\t3\t5\t7\t10\t15\t20\t30\n" + date + "\t" + strings.Join(values, "\t") + "\n")
}

func TestCBRTableTranscriptionExactUnitsAndRevision(t *testing.T) {
	first := curveRow("28.10.2026")
	revised := strings.Replace(string(first), "12.84", "12.85", 1)
	s, err := NormalizeCBRTableFixtures([][]byte{first, []byte(revised)}, []time.Time{referenceNow, referenceNow}, referenceNow, 2)
	if err != nil {
		t.Fatal(err)
	}
	if s.DecisionReady || len(s.Observations) != 2 || !containsGap(s.Gaps, "SAME_DATE_CURVE_REVISION_UNRESOLVED") || s.Observations[0].EffectiveMarketDate != "2026-10-28" || s.Observations[0].PublicationTimeKnown || len(s.Observations[0].Points) != 12 || s.Observations[0].Points[0] != (CurvePoint{3, 1284}) || s.Observations[0].Points[11] != (CurvePoint{360, 1640}) || s.Observations[0].SourceExcerptSHA256 == s.Observations[1].SourceExcerptSHA256 {
		t.Fatalf("wrong curve contract: %+v", s)
	}
	if hash(s.Observations[0].RawCopy()) != s.Observations[0].SourceExcerptSHA256 {
		t.Fatal("raw copy/hash mismatch")
	}
	zero := curveRow("28.10.2026", "0.00", "-0.01", "1.00", "2.00", "3.00", "4.00", "5.00", "6.00", "7.00", "8.00", "9.00", "10.00")
	z, err := NormalizeCBRTableFixtures([][]byte{zero}, []time.Time{referenceNow}, referenceNow, 2)
	if err != nil || z.Observations[0].Points[0].YieldBPS != 0 || z.Observations[0].Points[1].YieldBPS != -1 {
		t.Fatal("zero/negative yields mishandled", err)
	}
}

func TestCBRTableRefusesMissingStaleAndRounded(t *testing.T) {
	good := curveRow("28.10.2026")
	for name, raw := range map[string][]byte{
		"missing tenor":   []byte(strings.Replace(string(good), "\t16.40\t16.40\t16.40\n", "\t16.40\t16.40\n", 1)),
		"fractional bp":   []byte(strings.Replace(string(good), "12.84", "12.845", 1)),
		"signed fraction": []byte(strings.Replace(string(good), "12.84", "12.-1", 1)),
		"missing value":   []byte(strings.Replace(string(good), "12.84", "", 1)),
		"wrong heading":   []byte(strings.Replace(string(good), "0,25", "0.3", 1)),
		"future curve":    curveRow("30.10.2026"),
		"stale curve":     curveRow("20.10.2026"),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := NormalizeCBRTableFixtures([][]byte{raw}, []time.Time{referenceNow}, referenceNow, 2); err == nil {
				t.Fatal("bad curve accepted")
			}
		})
	}
	if _, err := NormalizeCBRTableFixtures([][]byte{good}, []time.Time{referenceNow.Add(time.Minute)}, referenceNow, 2); err == nil {
		t.Fatal("future retrieval accepted")
	}
	for _, asOf := range []time.Time{time.Date(2026, 10, 29, 0, 0, 0, 0, time.UTC), time.Date(2026, 10, 29, 23, 59, 59, 0, time.UTC)} {
		if _, err := NormalizeCBRTableFixtures([][]byte{good}, []time.Time{asOf}, asOf, 0); err == nil {
			t.Fatal("previous-date curve passed zero-calendar-day freshness")
		}
		if _, err := NormalizeCBRTableFixtures([][]byte{good}, []time.Time{asOf}, asOf, 1); err != nil {
			t.Fatal("one-calendar-day curve refused", err)
		}
	}
}
