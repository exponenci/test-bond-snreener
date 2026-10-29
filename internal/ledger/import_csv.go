package ledger

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

const reportCSVVersion = "owner-report-csv-v1"

var reportCSVHeader = []string{
	"account_ref", "event_ref", "version", "supersedes", "kind", "instrument_ref", "units",
	"cash_kopecks", "principal_per_unit_kopecks", "currency", "effective_at", "published_at", "transfer_ref",
}

// ImportReportCSV parses a versioned owner export; the caller retains the original bytes.
// Amounts are signed integer kopecks, never decimal floating point.
func ImportReportCSV(r io.Reader, retrievedAt time.Time) ([]Operation, string, error) {
	if retrievedAt.IsZero() {
		return nil, "", errors.New("retrieval time required")
	}
	body, err := io.ReadAll(io.LimitReader(r, 32<<20+1))
	if err != nil {
		return nil, "", err
	}
	if len(body) == 0 || len(body) > 32<<20 {
		return nil, "", errors.New("empty or oversized report")
	}
	h := sha256.Sum256(body)
	hash := hex.EncodeToString(h[:])
	records, err := parseCSV(body)
	if err != nil || len(records) == 0 {
		return nil, "", fmt.Errorf("CSV records: %w", err)
	}
	header := records[0]
	if len(header) != len(reportCSVHeader) {
		return nil, "", errors.New("incorrect CSV header width")
	}
	for i, want := range reportCSVHeader {
		if strings.TrimPrefix(header[i], "\ufeff") != want {
			return nil, "", fmt.Errorf("CSV column %d must be %s", i+1, want)
		}
	}
	var ops []Operation
	for idx, fields := range records[1:] {
		row := idx + 2
		if len(fields) != len(reportCSVHeader) {
			return nil, "", fmt.Errorf("CSV row %d has wrong width", row)
		}
		if len(ops) >= 100000 {
			return nil, "", errors.New("too many report operations")
		}
		version, err := strconv.Atoi(fields[2])
		if err != nil || version < 1 {
			return nil, "", fmt.Errorf("CSV row %d: invalid version", row)
		}
		units, err := parseCSVInt(fields[6])
		if err != nil {
			return nil, "", fmt.Errorf("CSV row %d: units: %w", row, err)
		}
		cash, err := strconv.ParseInt(fields[7], 10, 64)
		if err != nil {
			return nil, "", fmt.Errorf("CSV row %d: cash: %w", row, err)
		}
		principal, err := parseCSVInt(fields[8])
		if err != nil {
			return nil, "", fmt.Errorf("CSV row %d: principal: %w", row, err)
		}
		effective, err := time.Parse(time.RFC3339Nano, fields[10])
		if err != nil {
			return nil, "", fmt.Errorf("CSV row %d: effective_at: %w", row, err)
		}
		published, err := time.Parse(time.RFC3339Nano, fields[11])
		if err != nil {
			return nil, "", fmt.Errorf("CSV row %d: published_at: %w", row, err)
		}
		ops = append(ops, Operation{
			AccountRef: fields[0], EventRef: fields[1], Version: version, Supersedes: fields[3],
			Kind: Kind(fields[4]), InstrumentRef: fields[5], Units: units, CashKopecks: cash,
			PrincipalPerUnitKopecks: principal, Currency: fields[9], EffectiveAt: effective.UTC(),
			PublishedAt: published.UTC(), RetrievedAt: retrievedAt.UTC(), Source: reportCSVVersion,
			RawSHA256: hash, TransferRef: fields[12],
		})
	}
	if len(ops) == 0 {
		return nil, "", errors.New("report has no operations")
	}
	return ops, hash, nil
}

// parseCSV accepts RFC 4180 quoted fields and CRLF, preserving exact field text.
func parseCSV(body []byte) ([][]string, error) {
	var records [][]string
	var record []string
	var field bytes.Buffer
	quoted, closed, atStart := false, false, true
	for i := 0; i < len(body); i++ {
		c := body[i]
		if quoted {
			if c == '"' {
				if i+1 < len(body) && body[i+1] == '"' {
					field.WriteByte('"')
					i++
				} else {
					quoted = false
					closed = true
				}
			} else {
				field.WriteByte(c)
			}
			continue
		}
		if c == '"' && atStart {
			quoted = true
			atStart = false
			continue
		}
		if c == ',' || c == '\n' || c == '\r' {
			record = append(record, field.String())
			field.Reset()
			closed, atStart = false, true
			if c != ',' {
				if c == '\r' && i+1 < len(body) && body[i+1] == '\n' {
					i++
				}
				records = append(records, record)
				record = nil
			}
			continue
		}
		if closed || c == '"' {
			return nil, errors.New("invalid CSV quoting")
		}
		field.WriteByte(c)
		atStart = false
	}
	if quoted {
		return nil, errors.New("unterminated CSV quoted field")
	}
	if len(record) > 0 || field.Len() > 0 || !atStart {
		records = append(records, append(record, field.String()))
	}
	return records, nil
}

func parseCSVInt(s string) (int64, error) {
	if s == "" {
		return 0, nil
	}
	return strconv.ParseInt(s, 10, 64)
}
