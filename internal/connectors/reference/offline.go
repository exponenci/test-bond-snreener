// Package reference contains offline, non-decision MOEX and CBR fixture contracts.
package reference

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	SchemaVersion = 1
	moexPath      = "/iss/statistics/engines/stock/securitieslisting.json"
	maxPageBytes  = 4 << 20
	maxPages      = 16
	maxTotalBytes = 32 << 20
)

var (
	ErrOfflineOnly = errors.New("reference probe requires explicit numeric-loopback HTTP opt-in")
	ErrUnsafeData  = errors.New("reference probe received incomplete or unsafe data")
	ErrRateLimited = errors.New("reference probe rate limited")
)

func hash(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

type RawObservation struct {
	Source         string    `json:"source"`
	RequestSHA256  string    `json:"request_sha256"`
	ResponseSHA256 string    `json:"response_sha256"`
	RetrievedAt    time.Time `json:"retrieved_at"`
	raw            []byte
}

func (o RawObservation) RawCopy() []byte  { return append([]byte(nil), o.raw...) }
func (o RawObservation) String() string   { return "RawObservation{raw:REDACTED}" }
func (o RawObservation) GoString() string { return o.String() }

type Probe struct {
	base   string
	client *http.Client
	clock  func() time.Time
}

func NewOfflineProbe(baseURL string, optIn bool, clock func() time.Time) (*Probe, error) {
	u, err := url.Parse(baseURL)
	if err != nil || !optIn || u == nil || u.Scheme != "http" || u.User != nil || u.Port() == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, ErrOfflineOnly
	}
	ip := net.ParseIP(u.Hostname())
	if ip == nil || !ip.IsLoopback() {
		return nil, ErrOfflineOnly
	}
	if clock == nil {
		clock = time.Now
	}
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil}}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return ErrOfflineOnly }
	return &Probe{base: u.String(), client: client, clock: clock}, nil
}

func (p *Probe) get(ctx context.Context, start int) (RawObservation, error) {
	if p == nil || start < 0 {
		return RawObservation{}, ErrUnsafeData
	}
	u := p.base + moexPath + "?start=" + strconv.Itoa(start)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return RawObservation{}, ErrOfflineOnly
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return RawObservation{}, ErrOfflineOnly
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return RawObservation{}, ErrRateLimited
	}
	mediaType := strings.ToLower(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]))
	if resp.StatusCode != http.StatusOK || (mediaType != "application/json" && mediaType != "text/plain") {
		return RawObservation{}, ErrUnsafeData
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxPageBytes+1))
	if err != nil || len(raw) == 0 || len(raw) > maxPageBytes {
		return RawObservation{}, ErrUnsafeData
	}
	return RawObservation{Source: moexPath, RequestSHA256: hash([]byte(u)), ResponseSHA256: hash(raw), RetrievedAt: p.clock().UTC(), raw: append([]byte(nil), raw...)}, nil
}
