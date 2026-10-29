package ledger

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"time"
)

const openingCSVVersion = "owner-opening-csv-v1"

var openingCSVHeader = []string{
	"account_ref", "opening_at", "cash_kopecks", "complete", "instrument_ref",
	"lot_event_ref", "acquired_at", "units", "basis_kopecks", "principal_per_unit_kopecks",
}

type AccountOpening struct {
	AccountRef string  `json:"account_ref"`
	Opening    Opening `json:"opening"`
}

// ImportOpeningCSV loads a sourced starting state. Each account needs one row;
// additional rows repeat its opening fields and add lots. The caller retains the file.
func ImportOpeningCSV(r io.Reader, retrievedAt time.Time) ([]AccountOpening, string, error) {
	if retrievedAt.IsZero() {
		return nil, "", errors.New("retrieval time required")
	}
	body, err := io.ReadAll(io.LimitReader(r, 32<<20+1))
	if err != nil {
		return nil, "", err
	}
	if len(body) == 0 || len(body) > 32<<20 {
		return nil, "", errors.New("empty or oversized opening report")
	}
	h := sha256.Sum256(body)
	hash := hex.EncodeToString(h[:])
	records, err := parseCSV(body)
	if err != nil {
		return nil, "", err
	}
	if len(records) < 2 || len(records[0]) != len(openingCSVHeader) {
		return nil, "", errors.New("missing or invalid opening CSV header")
	}
	for i, want := range openingCSVHeader {
		if records[0][i] != want {
			return nil, "", fmt.Errorf("opening CSV column %d must be %s", i+1, want)
		}
	}
	byAccount := map[string]*AccountOpening{}
	seenLots := map[string]bool{}
	for idx, fields := range records[1:] {
		row := idx + 2
		if len(fields) != len(openingCSVHeader) || fields[0] == "" {
			return nil, "", fmt.Errorf("opening CSV row %d: missing account or wrong width", row)
		}
		at, err := time.Parse(time.RFC3339Nano, fields[1])
		if err != nil || at.After(retrievedAt) {
			return nil, "", fmt.Errorf("opening CSV row %d: invalid opening time", row)
		}
		cash, err := strconv.ParseInt(fields[2], 10, 64)
		if err != nil {
			return nil, "", fmt.Errorf("opening CSV row %d: invalid cash kopecks", row)
		}
		if fields[3] != "true" && fields[3] != "false" {
			return nil, "", fmt.Errorf("opening CSV row %d: complete must be true or false", row)
		}
		complete := fields[3] == "true"
		entry := byAccount[fields[0]]
		if entry == nil {
			entry = &AccountOpening{AccountRef: fields[0], Opening: Opening{
				At: at.UTC(), RetrievedAt: retrievedAt.UTC(), CashKopecks: cash, Complete: complete, Source: openingCSVVersion, RawSHA256: hash,
			}}
			byAccount[fields[0]] = entry
		} else if !entry.Opening.At.Equal(at) || entry.Opening.CashKopecks != cash || entry.Opening.Complete != complete {
			return nil, "", fmt.Errorf("opening CSV row %d: conflicting account opening", row)
		}
		if fields[4] == "" {
			for _, field := range fields[5:] {
				if field != "" {
					return nil, "", fmt.Errorf("opening CSV row %d: incomplete lot", row)
				}
			}
			continue
		}
		if fields[5] == "" || fields[6] == "" || fields[7] == "" || fields[8] == "" || fields[9] == "" {
			return nil, "", fmt.Errorf("opening CSV row %d: incomplete lot", row)
		}
		acquired, err := time.Parse(time.RFC3339Nano, fields[6])
		if err != nil || acquired.After(at) {
			return nil, "", fmt.Errorf("opening CSV row %d: invalid acquisition time", row)
		}
		units, err := strconv.ParseInt(fields[7], 10, 64)
		if err != nil || units <= 0 {
			return nil, "", fmt.Errorf("opening CSV row %d: invalid lot units", row)
		}
		basis, err := strconv.ParseInt(fields[8], 10, 64)
		if err != nil || basis < 0 {
			return nil, "", fmt.Errorf("opening CSV row %d: invalid lot basis", row)
		}
		principal, err := strconv.ParseInt(fields[9], 10, 64)
		if err != nil || principal < 0 {
			return nil, "", fmt.Errorf("opening CSV row %d: invalid lot principal", row)
		}
		key := fields[0] + "\x00" + fields[4] + "\x00" + fields[5]
		if seenLots[key] {
			return nil, "", fmt.Errorf("opening CSV row %d: duplicate lot", row)
		}
		seenLots[key] = true
		entry.Opening.Lots = append(entry.Opening.Lots, Lot{
			InstrumentRef: fields[4], EventRef: fields[5], AcquiredAt: acquired.UTC(),
			Units: units, BasisKopecks: basis, PrincipalPerUnitKopecks: principal,
		})
	}
	openings := make([]AccountOpening, 0, len(byAccount))
	for _, entry := range byAccount {
		openings = append(openings, *entry)
	}
	sort.Slice(openings, func(i, j int) bool { return openings[i].AccountRef < openings[j].AccountRef })
	return openings, hash, nil
}
