package crosssource

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/connectors/reference"
	"github.com/sigaziev/bond-screener/internal/connectors/tinvest"
)

var fixtureAt = time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)

var fixtureIDs = []string{"synthetic-amort", "synthetic-corp", "synthetic-ofz", "synthetic-offer", "synthetic-restricted"}

func fixtureCatalog(t *testing.T, duplicateISIN bool) (tinvest.UniverseProjection, []byte, []byte) {
	t.Helper()
	all := make([]map[string]string, 0, len(fixtureIDs))
	base := make([]map[string]string, 0, len(fixtureIDs)-1)
	for i, uid := range fixtureIDs {
		isin := "RU000SYN000" + string(rune('1'+i))
		if duplicateISIN && i == 1 {
			isin = "RU000SYN0001"
		}
		row := map[string]string{"uid": uid, "figi": "SYNFIGI" + string(rune('1'+i)), "isin": isin}
		all = append(all, row)
		if uid != "synthetic-restricted" {
			base = append(base, row)
		}
	}
	baseRaw, _ := json.Marshal(map[string]any{"instruments": base})
	allRaw, _ := json.Marshal(map[string]any{"instruments": all})
	catalog, err := tinvest.SyntheticUniverseProjection(baseRaw, allRaw, fixtureAt)
	if err != nil || !catalog.IntegrityOK() {
		t.Fatalf("synthetic catalog: %v", err)
	}
	return catalog, baseRaw, allRaw
}

func fixtureListing(t *testing.T, rows [][]string) reference.MOEXSnapshot {
	return fixtureListingAt(t, rows, fixtureAt)
}

func fixtureListingAt(t *testing.T, rows [][]string, retrieved time.Time) reference.MOEXSnapshot {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{
		"securitieslisting": map[string]any{
			"metadata": map[string]any{"SECID": map[string]any{"type": "string"}, "BOARDID": map[string]any{"type": "string"}, "ISIN": map[string]any{"type": "string"}},
			"columns":  []string{"SECID", "BOARDID", "ISIN", "STATUS"}, "data": rows,
		},
		"securitieslisting.cursor": map[string]any{"columns": []string{"INDEX", "TOTAL", "PAGESIZE"}, "data": [][]int{{0, len(rows), len(rows)}}},
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Query().Get("start") != "0" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(payload)
	}))
	defer server.Close()
	probe, err := reference.NewOfflineProbe(server.URL, true, func() time.Time { return retrieved })
	if err != nil {
		t.Fatal(err)
	}
	listing, err := probe.CollectMOEXListing(context.Background(), fixtureAt, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return listing
}

func normalMOEXRows() [][]string {
	rows := make([][]string, 0, 6)
	for i := range fixtureIDs {
		rows = append(rows, []string{"SYNSEC" + string(rune('1'+i)), "TQOB", "RU000SYN000" + string(rune('1'+i)), "ACTIVE"})
	}
	rows = append(rows, []string{"SYNSEC3", "TQOD", "RU000SYN0003", "ACTIVE"})
	return rows
}

func fixtureBondSamples(t *testing.T, baseRaw, allRaw []byte) []SelectedCase {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request map[string]any
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		uid, _ := request["id"].(string)
		if uid == "" {
			uid, _ = request["instrumentId"].(string)
		}
		idx := slices.Index(fixtureIDs, uid)
		if idx < 0 && !strings.HasSuffix(r.URL.Path, "/Bonds") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var body []byte
		switch {
		case strings.HasSuffix(r.URL.Path, "/Bonds"):
			body = allRaw
			if request["instrumentStatus"] == "INSTRUMENT_STATUS_BASE" {
				body = baseRaw
			}
		case strings.HasSuffix(r.URL.Path, "/BondBy"):
			instrument := map[string]any{"uid": uid, "figi": "SYNFIGI" + string(rune('1'+idx)), "isin": "RU000SYN000" + string(rune('1'+idx)), "lot": 1, "currency": "RUB"}
			if uid == "synthetic-amort" {
				instrument["amortizationFlag"] = true
			}
			if uid == "synthetic-offer" {
				instrument["callDate"] = "2027-06-01T00:00:00Z"
			}
			if uid == "synthetic-restricted" {
				instrument["forQualInvestorFlag"] = true
			}
			body, _ = json.Marshal(map[string]any{"instrument": instrument})
		case strings.HasSuffix(r.URL.Path, "/GetBondCoupons"), strings.HasSuffix(r.URL.Path, "/GetBondEvents"):
			body = []byte(`{"events":[]}`)
		case strings.HasSuffix(r.URL.Path, "/GetAccruedInterests"):
			body = []byte(`{"accruedInterests":[]}`)
		case strings.HasSuffix(r.URL.Path, "/GetOrderBook"):
			body, _ = json.Marshal(map[string]any{"instrumentUid": uid, "depth": 10, "orderbookTs": fixtureAt.Format(time.RFC3339), "priceCurrency": "RUB", "bids": []any{}, "asks": []any{}})
		case strings.HasSuffix(r.URL.Path, "/GetTradingStatus"):
			body, _ = json.Marshal(map[string]any{"instrumentUid": uid, "tradingStatus": "SECURITY_TRADING_STATUS_NORMAL_TRADING"})
		default:
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	defer server.Close()
	probe, err := tinvest.NewOfflineProbe(server.URL, true, func() time.Time { return fixtureAt })
	if err != nil {
		t.Fatal(err)
	}
	categories := []string{"SYNTHETIC_AMORTIZING", "SYNTHETIC_CORPORATE_FIXED", "SYNTHETIC_OFZ", "SYNTHETIC_OFFER", "SYNTHETIC_RESTRICTED"}
	cases := make([]SelectedCase, 0, len(fixtureIDs))
	for i, uid := range fixtureIDs {
		s, err := probe.CollectBondMarket(context.Background(), uid, fixtureAt, fixtureAt.Add(-24*time.Hour), time.Date(2027, 12, 31, 0, 0, 0, 0, time.UTC), time.Minute)
		if err != nil {
			t.Fatalf("sample %s: %v", uid, err)
		}
		cases = append(cases, SelectedCase{UID: uid, Category: categories[i], Snapshot: s})
	}
	return cases
}

func TestFiveRepresentativeMappingsAndCountConservation(t *testing.T) {
	catalog, baseRaw, allRaw := fixtureCatalog(t, false)
	listing := fixtureListing(t, normalMOEXRows())
	cases := fixtureBondSamples(t, baseRaw, allRaw)
	report, err := Build(catalog, listing, cases, fixtureAt)
	if err != nil {
		t.Fatal(err)
	}
	if report.DecisionReady || report.AllCount != 5 || report.BaseCount != 4 || report.MOEXRows != 6 || report.MOEXUnmatchedRows != 0 || report.MOEXMultiBoardISINs != 1 || report.Counts[Matched] != 5 || len(report.Rows) != 5 || !report.ValidDigest() || len(report.Gaps) == 0 {
		t.Fatalf("unsafe count/mode result: %+v", report)
	}
	for _, row := range report.Rows {
		if row.IdentityState != Matched || row.SampleCategory == "" || row.SampleQuality != "FIXTURE_LABEL_NOT_PROVIDER_CLASSIFICATION" || row.OwnerEligibility != "UNKNOWN" {
			t.Fatalf("sample row not explicit: %+v", row)
		}
		if row.UID == "synthetic-ofz" && len(row.Boards) != 2 {
			t.Fatalf("multiple boards lost: %+v", row)
		}
	}
	slices.Reverse(cases)
	reordered, err := Build(catalog, listing, cases, fixtureAt)
	if err != nil || reordered.Digest != report.Digest {
		t.Fatalf("sample order changed digest: %v", err)
	}
	if strings.Contains(report.String(), "synthetic-ofz") || strings.Contains(report.String(), "SYNFIGI") || strings.Contains(report.String(), "token") {
		t.Fatal("structured formatting exposes source identity")
	}
}

func TestIdentityGapsAreDisjoint(t *testing.T) {
	catalog, baseRaw, allRaw := fixtureCatalog(t, false)
	cases := fixtureBondSamples(t, baseRaw, allRaw)
	rows := normalMOEXRows()
	rows = rows[:len(rows)-1]
	rows = rows[:len(rows)-1]
	listing := fixtureListing(t, rows)
	report, err := Build(catalog, listing, cases[:1], fixtureAt)
	if err != nil || report.Counts[Matched] != 4 || report.Counts[MissingMOEX] != 1 || countRows(report.Counts) != 5 {
		t.Fatalf("missing reference lost: %+v %v", report.Counts, err)
	}
	conflicted := append(normalMOEXRows(), []string{"OTHERSEC", "TQOB", "RU000SYN0001", "ACTIVE"})
	report, err = Build(catalog, fixtureListing(t, conflicted), cases[:1], fixtureAt)
	if err != nil || report.Counts[ConflictMOEX] != 1 || countRows(report.Counts) != 5 {
		t.Fatalf("conflicting reference lost: %+v %v", report.Counts, err)
	}
	duplicateCatalog, duplicateBase, duplicateAll := fixtureCatalog(t, true)
	duplicateCases := fixtureBondSamples(t, duplicateBase, duplicateAll)
	report, err = Build(duplicateCatalog, fixtureListing(t, normalMOEXRows()), duplicateCases[:1], fixtureAt)
	if err != nil || report.Counts[AmbiguousID] != 2 || countRows(report.Counts) != 5 {
		t.Fatalf("ambiguous broker identifiers lost: %+v %v", report.Counts, err)
	}
	var missingBase, missingAll struct {
		Instruments []map[string]string `json:"instruments"`
	}
	if err := json.Unmarshal(baseRaw, &missingBase); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(allRaw, &missingAll); err != nil {
		t.Fatal(err)
	}
	delete(missingAll.Instruments[4], "figi")
	missingBaseRaw, _ := json.Marshal(missingBase)
	missingAllRaw, _ := json.Marshal(missingAll)
	missingCatalog, err := tinvest.SyntheticUniverseProjection(missingBaseRaw, missingAllRaw, fixtureAt)
	if err != nil {
		t.Fatal(err)
	}
	missingCases := fixtureBondSamples(t, missingBaseRaw, missingAllRaw)
	report, err = Build(missingCatalog, fixtureListing(t, normalMOEXRows()), missingCases[:1], fixtureAt)
	if err != nil || report.Counts[MissingID] != 1 || countRows(report.Counts) != 5 {
		t.Fatalf("missing broker identifier lost: %+v %v", report.Counts, err)
	}
	secidConflict := append(normalMOEXRows(), []string{"SYNSEC1", "TQOD", "RU000SYN0002", "ACTIVE"})
	report, err = Build(catalog, fixtureListing(t, secidConflict), cases[:1], fixtureAt)
	if err != nil || report.Counts[ConflictMOEX] != 2 || report.MOEXConflictingISINs != 2 {
		t.Fatalf("SECID alias conflict lost: %+v %v", report.Counts, err)
	}
	unmatched := append(normalMOEXRows(), []string{"EXTRA", "TQOB", "RU000SYN9999", "ACTIVE"})
	report, err = Build(catalog, fixtureListing(t, unmatched), cases[:1], fixtureAt)
	if err != nil || report.MOEXUnmatchedRows != 1 || report.Counts[Matched] != 5 {
		t.Fatalf("unmatched MOEX rows not distinct: %+v %v", report, err)
	}
}

func TestTamperingAndTemporalMismatchFailClosed(t *testing.T) {
	catalog, baseRaw, allRaw := fixtureCatalog(t, false)
	listing := fixtureListing(t, normalMOEXRows())
	cases := fixtureBondSamples(t, baseRaw, allRaw)
	listing.Rows[0].ISIN = "ALTERED"
	if _, err := Build(catalog, listing, cases, fixtureAt); !errors.Is(err, ErrUnsafe) {
		t.Fatal("tampered MOEX seal accepted")
	}
	listing = fixtureListing(t, normalMOEXRows())
	cases[0].Snapshot.Bond.ISIN = "ALTERED"
	if _, err := Build(catalog, listing, cases, fixtureAt); !errors.Is(err, ErrUnsafe) {
		t.Fatal("tampered selected bond accepted")
	}
	cases = fixtureBondSamples(t, baseRaw, allRaw)
	if _, err := Build(catalog, listing, cases, fixtureAt.Add(-time.Second)); !errors.Is(err, ErrUnsafe) {
		t.Fatal("later source accepted into earlier as-of")
	}
	stale := fixtureListingAt(t, normalMOEXRows(), fixtureAt.Add(-6*time.Minute))
	if _, err := Build(catalog, stale, cases, fixtureAt); !errors.Is(err, ErrUnsafe) {
		t.Fatal("stale reference accepted")
	}
	bad := append([]byte(nil), allRaw...)
	bad = bytes.Replace(bad, []byte("synthetic-ofz"), []byte("synthetic-ofz-extra"), 1)
	if _, err := tinvest.SyntheticUniverseProjection(baseRaw, bad, fixtureAt); !errors.Is(err, tinvest.ErrUnsafeData) {
		t.Fatal("divergent BASE/ALL catalog accepted")
	}
}
