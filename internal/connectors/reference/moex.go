package reference

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"time"
)

type MOEXSecurity struct {
	SECID            string `json:"secid"`
	BOARDID          string `json:"boardid"`
	ISIN             string `json:"isin"`
	Status           string `json:"status,omitempty"`
	SourcePageSHA256 string `json:"source_page_sha256"`
}

type MOEXSnapshot struct {
	SchemaVersion     int              `json:"schema_version"`
	Mode              string           `json:"mode"`
	AsOf              time.Time        `json:"as_of"`
	Rows              []MOEXSecurity   `json:"rows"`
	RawPages          []RawObservation `json:"raw_pages"`
	TableSchemaSHA256 string           `json:"table_schema_sha256"`
	DecisionReady     bool             `json:"decision_ready"`
	Gaps              []string         `json:"gaps"`
	seal              string
}

type moexPage struct {
	rows               []MOEXSecurity
	index, total, size int
	schemaHash         string
}

func parseISSInt(v json.RawMessage) (int, error) {
	var n json.Number
	if len(v) == 0 || json.Unmarshal(v, &n) != nil {
		return 0, ErrUnsafeData
	}
	x, err := strconv.Atoi(n.String())
	if err != nil || x < 0 {
		return 0, ErrUnsafeData
	}
	return x, nil
}

func parseMOEXPage(raw []byte, start int, pageSHA string) (moexPage, error) {
	var v struct {
		Securities struct {
			Metadata json.RawMessage     `json:"metadata"`
			Columns  []string            `json:"columns"`
			Data     [][]json.RawMessage `json:"data"`
		} `json:"securitieslisting"`
		Cursor struct {
			Columns []string            `json:"columns"`
			Data    [][]json.RawMessage `json:"data"`
		} `json:"securitieslisting.cursor"`
	}
	if json.Unmarshal(raw, &v) != nil || len(v.Securities.Metadata) == 0 || len(v.Securities.Columns) == 0 || v.Securities.Data == nil || len(v.Cursor.Data) != 1 {
		return moexPage{}, ErrUnsafeData
	}
	var metadata map[string]json.RawMessage
	if json.Unmarshal(v.Securities.Metadata, &metadata) != nil || len(metadata) == 0 {
		return moexPage{}, ErrUnsafeData
	}
	col := make(map[string]int, len(v.Securities.Columns))
	for i, name := range v.Securities.Columns {
		if _, exists := col[name]; name == "" || exists {
			return moexPage{}, ErrUnsafeData
		}
		col[name] = i + 1
	}
	for _, name := range []string{"SECID", "BOARDID", "ISIN"} {
		if col[name] == 0 {
			return moexPage{}, ErrUnsafeData
		}
	}
	cc := make(map[string]int, len(v.Cursor.Columns))
	for i, name := range v.Cursor.Columns {
		if _, exists := cc[name]; name == "" || exists {
			return moexPage{}, ErrUnsafeData
		}
		cc[name] = i
	}
	for _, name := range []string{"INDEX", "TOTAL", "PAGESIZE"} {
		if _, ok := cc[name]; !ok {
			return moexPage{}, ErrUnsafeData
		}
	}
	if len(v.Cursor.Data[0]) != len(v.Cursor.Columns) {
		return moexPage{}, ErrUnsafeData
	}
	idx, err := parseISSInt(v.Cursor.Data[0][cc["INDEX"]])
	if err != nil {
		return moexPage{}, err
	}
	total, err := parseISSInt(v.Cursor.Data[0][cc["TOTAL"]])
	if err != nil {
		return moexPage{}, err
	}
	size, err := parseISSInt(v.Cursor.Data[0][cc["PAGESIZE"]])
	if err != nil {
		return moexPage{}, err
	}
	if idx != start || total > 10000 || size <= 0 || len(v.Securities.Data) > size || start+len(v.Securities.Data) > total || (start < total && len(v.Securities.Data) == 0) {
		return moexPage{}, ErrUnsafeData
	}
	columnsBytes, _ := json.Marshal(v.Securities.Columns)
	schemaHash := hash(append(columnsBytes, v.Securities.Metadata...))
	rows := make([]MOEXSecurity, 0, len(v.Securities.Data))
	stringCell := func(row []json.RawMessage, name string) (string, error) {
		idx := col[name] - 1
		if idx < 0 {
			return "", nil
		}
		var s string
		if json.Unmarshal(row[idx], &s) != nil {
			return "", ErrUnsafeData
		}
		return s, nil
	}
	for _, row := range v.Securities.Data {
		if len(row) != len(v.Securities.Columns) {
			return moexPage{}, ErrUnsafeData
		}
		secid, err := stringCell(row, "SECID")
		if err != nil {
			return moexPage{}, err
		}
		board, err := stringCell(row, "BOARDID")
		if err != nil {
			return moexPage{}, err
		}
		isin, err := stringCell(row, "ISIN")
		if err != nil {
			return moexPage{}, err
		}
		status, err := stringCell(row, "STATUS")
		if err != nil {
			return moexPage{}, err
		}
		if secid == "" || board == "" || isin == "" {
			return moexPage{}, ErrUnsafeData
		}
		rows = append(rows, MOEXSecurity{SECID: secid, BOARDID: board, ISIN: isin, Status: status, SourcePageSHA256: pageSHA})
	}
	return moexPage{rows: rows, index: idx, total: total, size: size, schemaHash: schemaHash}, nil
}

// CollectMOEXListing checks a bounded synthetic ISS page sequence, never a live entitlement.
func (p *Probe) CollectMOEXListing(ctx context.Context, asOf time.Time, maxAge time.Duration) (MOEXSnapshot, error) {
	if p == nil || asOf.IsZero() || maxAge <= 0 {
		return MOEXSnapshot{}, ErrUnsafeData
	}
	s := MOEXSnapshot{SchemaVersion: SchemaVersion, Mode: "OFFLINE_MOEX_ISS_FIXTURE_PROBE", AsOf: asOf.UTC(), DecisionReady: false, Gaps: []string{"MOEX_PROFIT_USE_AGREEMENT_UNVERIFIED", "MOEX_SUBSCRIBER_ENTITLEMENT_UNVERIFIED", "NO_LIVE_ISS_SCHEMA_VERIFICATION", "UNPINNED_LISTING_DATE_PAGE_RACE", "NEXT_DAY_LISTING_ONLY_NO_DELISTED_DEFAULTED_HISTORY", "NO_VERIFIED_BOND_CLASSIFICATION", "NO_PROVIDER_PUBLICATION_OR_EFFECTIVE_TIME", "NO_OWNER_ELIGIBILITY_OR_EXECUTABLE_PRICE"}}
	start, total, totalBytes := 0, -1, 0
	seen := map[string]bool{}
	for pageNo := 0; pageNo < maxPages; pageNo++ {
		page, err := p.get(ctx, start)
		if err != nil {
			return MOEXSnapshot{}, err
		}
		if page.RetrievedAt.After(s.AsOf) || s.AsOf.Sub(page.RetrievedAt) > maxAge || totalBytes+len(page.raw) > maxTotalBytes {
			return MOEXSnapshot{}, ErrUnsafeData
		}
		parsed, err := parseMOEXPage(page.raw, start, page.ResponseSHA256)
		if err != nil {
			return MOEXSnapshot{}, err
		}
		if total < 0 {
			total = parsed.total
			s.TableSchemaSHA256 = parsed.schemaHash
		} else if parsed.total != total || parsed.schemaHash != s.TableSchemaSHA256 {
			return MOEXSnapshot{}, ErrUnsafeData
		}
		for _, row := range parsed.rows {
			key := row.BOARDID + "\x00" + row.SECID
			if seen[key] {
				return MOEXSnapshot{}, ErrUnsafeData
			}
			seen[key] = true
			s.Rows = append(s.Rows, row)
		}
		s.RawPages = append(s.RawPages, page)
		totalBytes += len(page.raw)
		start += len(parsed.rows)
		if start == total {
			sort.Slice(s.Rows, func(i, j int) bool {
				if s.Rows[i].SECID == s.Rows[j].SECID {
					return s.Rows[i].BOARDID < s.Rows[j].BOARDID
				}
				return s.Rows[i].SECID < s.Rows[j].SECID
			})
			s.seal = snapshotSeal(s)
			return s, nil
		}
	}
	return MOEXSnapshot{}, ErrUnsafeData
}

type ReferenceMatch struct {
	State  string   `json:"state"`
	SECID  string   `json:"secid,omitempty"`
	Boards []string `json:"boards,omitempty"`
	Gaps   []string `json:"gaps"`
}

// MatchISIN is an identifier cross-check, not an owner-tradability decision.
func (s MOEXSnapshot) MatchISIN(isin, expectedSECID string) ReferenceMatch {
	m := ReferenceMatch{State: "BLOCKED", Gaps: []string{"REFERENCE_ONLY_NO_OWNER_ELIGIBILITY"}}
	if isin == "" || len(s.RawPages) == 0 {
		m.Gaps = append(m.Gaps, "MISSING_REFERENCE_OR_ISIN")
		return m
	}
	secids := map[string]bool{}
	boards := map[string]bool{}
	for _, r := range s.Rows {
		if r.ISIN == isin {
			secids[r.SECID] = true
			boards[r.BOARDID] = true
		}
	}
	if len(secids) == 0 {
		m.Gaps = append(m.Gaps, "ISIN_NOT_IN_BOUNDED_LISTING_FIXTURE")
		return m
	}
	if len(secids) != 1 {
		m.Gaps = append(m.Gaps, "CONFLICTING_ISIN_TO_SECID")
		return m
	}
	for secid := range secids {
		m.SECID = secid
	}
	for _, r := range s.Rows {
		if r.SECID == m.SECID && r.ISIN != isin {
			m.Gaps = append(m.Gaps, "CONFLICTING_SECID_TO_ISIN")
			return m
		}
	}
	if expectedSECID != "" && expectedSECID != m.SECID {
		m.Gaps = append(m.Gaps, "EXPECTED_SECID_MISMATCH")
		return m
	}
	for board := range boards {
		m.Boards = append(m.Boards, board)
	}
	sort.Strings(m.Boards)
	m.State = "EXACT_REFERENCE_MATCH_NOT_ELIGIBILITY"
	return m
}
