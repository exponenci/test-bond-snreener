// Package strategyaudit archives bounded, synthetic-only strategy comparisons.
// Its plaintext artifacts are not suitable for owner account data.
package strategyaudit

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/strategy"
)

const (
	Version        = 1
	maxInputBytes  = 2 << 20
	maxResultBytes = 2 << 20
	maxFileBytes   = 4 << 20
)

var (
	ErrInvalid  = errors.New("SYNTHETIC_STRATEGY_AUDIT_INVALID")
	ErrConflict = errors.New("SYNTHETIC_STRATEGY_AUDIT_CONFLICT")
)

// Record freezes the exact canonical input and result, including nested source bytes.
type Record struct {
	Version           int             `json:"version"`
	ID                string          `json:"id"`
	StrategyVersion   string          `json:"strategy_version"`
	Synthetic         bool            `json:"synthetic"`
	State             string          `json:"state"`
	ConstraintsSHA256 string          `json:"constraints_sha256"`
	InputSHA256       string          `json:"input_sha256"`
	ResultSHA256      string          `json:"result_sha256"`
	Input             json.RawMessage `json:"input"`
	Result            json.RawMessage `json:"result"`
	SHA256            string          `json:"sha256"`
}

// Store has no owner pipeline or execution integration. Dir must be private.
type Store struct{ Dir string }

func digest(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func validID(id string) bool {
	if len(id) == 0 || len(id) > 80 {
		return false
	}
	for _, r := range id {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			continue
		}
		return false
	}
	return true
}

func (s Store) privateDir(create bool) (string, error) {
	if !filepath.IsAbs(s.Dir) {
		return "", ErrInvalid
	}
	// Resolve system path aliases before opening anything beneath the checked directory.
	parent, err := filepath.EvalSymlinks(filepath.Dir(filepath.Clean(s.Dir)))
	if err != nil {
		return "", ErrInvalid
	}
	dir := filepath.Join(parent, filepath.Base(filepath.Clean(s.Dir)))
	if !filepath.IsAbs(dir) {
		return "", ErrInvalid
	}
	if create {
		if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return "", fmt.Errorf("%w: create directory: %v", ErrInvalid, err)
		}
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0077 != 0 {
		return "", fmt.Errorf("%w: directory must be private and non-symlink", ErrInvalid)
	}
	return dir, nil
}

func seal(record Record) (Record, []byte, error) {
	record.SHA256 = ""
	payload, err := json.Marshal(record)
	if err != nil {
		return Record{}, nil, ErrInvalid
	}
	record.SHA256 = digest(payload)
	data, err := json.Marshal(record)
	if err != nil || len(data) == 0 || len(data) > maxFileBytes {
		return Record{}, nil, ErrInvalid
	}
	return record, data, nil
}

var rawMessageType = reflect.TypeOf(json.RawMessage{})
var timeType = reflect.TypeOf(time.Time{})

func sameRawMessages(a, b reflect.Value) bool {
	if !a.IsValid() || !b.IsValid() {
		return !a.IsValid() && !b.IsValid()
	}
	if a.Type() != b.Type() {
		return false
	}
	if a.Type() == rawMessageType {
		return bytes.Equal(a.Bytes(), b.Bytes())
	}
	if a.Type() == timeType {
		return true
	}
	switch a.Kind() {
	case reflect.Pointer, reflect.Interface:
		if a.IsNil() || b.IsNil() {
			return a.IsNil() && b.IsNil()
		}
		return sameRawMessages(a.Elem(), b.Elem())
	case reflect.Struct:
		for index := 0; index < a.NumField(); index++ {
			if !sameRawMessages(a.Field(index), b.Field(index)) {
				return false
			}
		}
	case reflect.Slice, reflect.Array:
		if a.Len() != b.Len() {
			return false
		}
		for index := 0; index < a.Len(); index++ {
			if !sameRawMessages(a.Index(index), b.Index(index)) {
				return false
			}
		}
	case reflect.Map:
		if a.Len() != b.Len() {
			return false
		}
		iter := a.MapRange()
		for iter.Next() {
			if !sameRawMessages(iter.Value(), b.MapIndex(iter.Key())) {
				return false
			}
		}
	}
	return true
}

func freeze(id string, input strategy.Input) (Record, []byte, error) {
	if !validID(id) {
		return Record{}, nil, ErrInvalid
	}
	inputBytes, err := json.Marshal(input)
	if err != nil || len(inputBytes) == 0 || len(inputBytes) > maxInputBytes {
		return Record{}, nil, ErrInvalid
	}
	var decoded strategy.Input
	if err := json.Unmarshal(inputBytes, &decoded); err != nil || !sameRawMessages(reflect.ValueOf(input), reflect.ValueOf(decoded)) {
		return Record{}, nil, fmt.Errorf("%w: source bytes must be canonical JSON", ErrInvalid)
	}
	result, err := strategy.Evaluate(input)
	if err != nil || !result.Synthetic || result.State != "ABSTAIN" || result.RecommendationAllowed || result.OrdersAllowed {
		return Record{}, nil, fmt.Errorf("%w: strategy did not produce a synthetic abstention", ErrInvalid)
	}
	resultBytes, err := json.Marshal(result)
	if err != nil || len(resultBytes) == 0 || len(resultBytes) > maxResultBytes {
		return Record{}, nil, ErrInvalid
	}
	constraintsBytes, err := json.Marshal(input.Limits)
	if err != nil {
		return Record{}, nil, ErrInvalid
	}
	record := Record{
		Version: Version, ID: id, StrategyVersion: fmt.Sprint(strategy.Version),
		Synthetic: true, State: "ABSTAIN", ConstraintsSHA256: digest(constraintsBytes), InputSHA256: digest(inputBytes),
		ResultSHA256: digest(resultBytes), Input: inputBytes, Result: resultBytes,
	}
	return seal(record)
}

// Create publishes one immutable artifact. Repeating identical input is idempotent.
func (s Store) Create(id string, input strategy.Input) (Record, error) {
	if !validID(id) {
		return Record{}, ErrInvalid
	}
	dir, err := s.privateDir(true)
	if err != nil {
		return Record{}, err
	}
	path := filepath.Join(dir, id+".json")
	record, data, err := freeze(id, input)
	if err != nil {
		return Record{}, err
	}
	file, err := os.CreateTemp(dir, ".strategy-audit-*")
	if err != nil {
		return Record{}, fmt.Errorf("%w: create temporary artifact: %v", ErrInvalid, err)
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(data); err != nil {
		file.Close()
		return Record{}, fmt.Errorf("%w: write artifact: %v", ErrInvalid, err)
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return Record{}, fmt.Errorf("%w: sync artifact: %v", ErrInvalid, err)
	}
	if err := file.Close(); err != nil {
		return Record{}, fmt.Errorf("%w: close artifact: %v", ErrInvalid, err)
	}
	if err := os.Link(file.Name(), path); err != nil {
		if !os.IsExist(err) {
			return Record{}, fmt.Errorf("%w: publish artifact: %v", ErrInvalid, err)
		}
		prior, readErr := s.Load(id)
		if readErr != nil {
			return Record{}, readErr
		}
		if prior.SHA256 == record.SHA256 {
			return prior, nil
		}
		return Record{}, ErrConflict
	}
	return record, nil
}

// Load checks byte integrity and recomputes the strategy from the frozen input.
func (s Store) Load(id string) (Record, error) {
	if !validID(id) {
		return Record{}, ErrInvalid
	}
	dir, err := s.privateDir(false)
	if err != nil {
		return Record{}, err
	}
	path := filepath.Join(dir, id+".json")
	info, err := os.Lstat(path)
	if err != nil {
		return Record{}, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() <= 0 || info.Size() > maxFileBytes {
		return Record{}, ErrInvalid
	}
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return Record{}, ErrInvalid
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) || !opened.Mode().IsRegular() {
		return Record{}, ErrInvalid
	}
	data, err := io.ReadAll(io.LimitReader(file, maxFileBytes+1))
	if err != nil || len(data) > maxFileBytes {
		return Record{}, ErrInvalid
	}
	var record Record
	if err := json.Unmarshal(data, &record); err != nil {
		return Record{}, ErrInvalid
	}
	canonical, err := json.Marshal(record)
	if err != nil || !bytes.Equal(data, canonical) || record.Version != Version || record.ID != id || record.StrategyVersion != fmt.Sprint(strategy.Version) || !record.Synthetic || record.State != "ABSTAIN" {
		return Record{}, ErrInvalid
	}
	if len(record.Input) == 0 || len(record.Input) > maxInputBytes || len(record.Result) == 0 || len(record.Result) > maxResultBytes || record.InputSHA256 != digest(record.Input) || record.ResultSHA256 != digest(record.Result) {
		return Record{}, ErrInvalid
	}
	sealed, _, err := seal(record)
	if err != nil || record.SHA256 != sealed.SHA256 {
		return Record{}, ErrInvalid
	}
	var input strategy.Input
	if err := json.Unmarshal(record.Input, &input); err != nil {
		return Record{}, ErrInvalid
	}
	canonicalInput, err := json.Marshal(input)
	if err != nil || !bytes.Equal(record.Input, canonicalInput) {
		return Record{}, ErrInvalid
	}
	expected, expectedBytes, err := freeze(id, input)
	if err != nil || expected.SHA256 != record.SHA256 || !bytes.Equal(expectedBytes, data) {
		return Record{}, ErrInvalid
	}
	return record, nil
}

// Replay returns only a verified result, never a recommendation or broker order.
func (s Store) Replay(id string) (strategy.Result, error) {
	record, err := s.Load(id)
	if err != nil {
		return strategy.Result{}, err
	}
	var result strategy.Result
	if err := json.Unmarshal(record.Result, &result); err != nil {
		return strategy.Result{}, ErrInvalid
	}
	return result, nil
}
