package acquire

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const maxDocumentBytes int64 = 10 << 20

// DirectDocumentAdapter retrieves an explicitly located, permitted document.
// It does not discover URLs or persist live content.
type DirectDocumentAdapter struct {
	Policy    SourcePolicy
	Resolver  Resolver
	roundTrip func(*http.Request, ValidatedURL) (*http.Response, error)
}

func NewDirectDocumentAdapter(policy SourcePolicy, resolver Resolver) DirectDocumentAdapter {
	return DirectDocumentAdapter{Policy: policy, Resolver: resolver}
}

func (a DirectDocumentAdapter) Acquire(ctx context.Context, task Task) (Result, error) {
	if !validTask(task) || task.Method != DirectDocument || task.URL == "" || task.Source == "" || task.PublishedAt.IsZero() || task.EffectiveFrom.IsZero() {
		return Result{}, errors.New("direct document task requires source URL and verified publication/effective dates")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	current := task.URL
	var previous *ValidatedURL
	chain := make([]string, 0, 4)
	for hop := 0; hop <= 3; hop++ {
		checked, err := a.Policy.Check(ctx, current, previous, a.Resolver)
		if err != nil {
			return acquisitionGap(task, "SOURCE_POLICY_BLOCKED"), nil
		}
		chain = append(chain, checked.URL)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, checked.URL, nil)
		if err != nil {
			return acquisitionGap(task, "INVALID_REQUEST"), nil
		}
		req.Header.Set("User-Agent", "bond-screener-research/0.1")
		var resp *http.Response
		if a.roundTrip != nil {
			resp, err = a.roundTrip(req, checked)
		} else {
			resp, err = pinnedRoundTrip(req, checked)
		}
		if err != nil {
			return acquisitionGap(task, "FETCH_FAILED"), nil
		}
		if resp == nil || resp.Body == nil {
			return acquisitionGap(task, "EMPTY_RESPONSE"), nil
		}
		if resp.StatusCode >= 300 && resp.StatusCode <= 399 {
			location := resp.Header.Get("Location")
			resp.Body.Close()
			if location == "" || hop == 3 {
				return acquisitionGap(task, "REDIRECT_LIMIT_OR_LOCATION"), nil
			}
			base, _ := url.Parse(checked.URL)
			next, err := url.Parse(location)
			if err != nil {
				return acquisitionGap(task, "INVALID_REDIRECT"), nil
			}
			current = base.ResolveReference(next).String()
			previous = &checked
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return acquisitionGap(task, "HTTP_STATUS_"+strconv.Itoa(resp.StatusCode)), nil
		}
		if resp.ContentLength > maxDocumentBytes {
			resp.Body.Close()
			return acquisitionGap(task, "DOCUMENT_TOO_LARGE"), nil
		}
		if encoding := resp.Header.Get("Content-Encoding"); encoding != "" && !strings.EqualFold(encoding, "identity") {
			resp.Body.Close()
			return acquisitionGap(task, "COMPRESSED_RESPONSE_BLOCKED"), nil
		}
		media, _, err := mimeType(resp.Header.Get("Content-Type"))
		if err != nil || !allowedMedia(media) {
			resp.Body.Close()
			return acquisitionGap(task, "UNSUPPORTED_MEDIA_TYPE"), nil
		}
		raw, err := io.ReadAll(io.LimitReader(resp.Body, maxDocumentBytes+1))
		resp.Body.Close()
		if err != nil {
			return acquisitionGap(task, "READ_FAILED"), nil
		}
		if len(raw) == 0 || int64(len(raw)) > maxDocumentBytes {
			return acquisitionGap(task, "DOCUMENT_EMPTY_OR_TOO_LARGE"), nil
		}
		if media == "text/html" && bytes.Contains(bytes.ToLower(raw), []byte("captcha")) {
			return acquisitionGap(task, "CAPTCHA_BLOCKED"), nil
		}
		if !validMagic(media, raw) {
			return acquisitionGap(task, "CONTENT_TYPE_MISMATCH"), nil
		}
		retrieved := time.Now().UTC()
		if task.PublishedAt.After(retrieved) {
			return acquisitionGap(task, "FUTURE_PUBLICATION_DATE"), nil
		}
		sha := ContentSHA256(raw)
		id := ContentSHA256([]byte(checked.URL + ":" + sha))
		artifact := Artifact{ID: id, IssuerRef: task.IssuerRef, Source: task.Source, URL: checked.URL, RedirectChain: chain, Method: DirectDocument, MediaType: media, SHA256: sha, StorageRef: "UNPERSISTED", PublishedAt: task.PublishedAt.UTC(), EffectiveFrom: task.EffectiveFrom.UTC(), RetrievedAt: retrieved, Status: "FETCHED_UNPERSISTED", Synthetic: false}
		return Result{Artifacts: []Artifact{artifact}, Payloads: map[string][]byte{id: raw}}, nil
	}
	return acquisitionGap(task, "REDIRECT_LIMIT"), nil
}

func pinnedRoundTrip(req *http.Request, checked ValidatedURL) (*http.Response, error) {
	if len(checked.Addresses) == 0 {
		return nil, errors.New("validated address required")
	}
	addr := net.JoinHostPort(checked.Addresses[0].String(), "443")
	transport := &http.Transport{
		Proxy: nil, DisableCompression: true, DisableKeepAlives: true,
		TLSClientConfig:     &tls.Config{ServerName: checked.Host, MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 5 * time.Second, MaxResponseHeaderBytes: 32 << 10,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", addr)
		},
	}
	defer transport.CloseIdleConnections()
	return transport.RoundTrip(req)
}

func acquisitionGap(task Task, code string) Result {
	return Result{Failures: []RetrievalFailure{{ID: ContentSHA256([]byte(task.IssuerRef + ":" + task.Kind + ":" + task.URL + ":" + code + ":" + task.AsOf.UTC().Format(time.RFC3339Nano))), IssuerRef: task.IssuerRef, Source: task.Source, Method: DirectDocument, Code: code, Detail: "use source label in this record; locator withheld from logs and UI", AttemptedAt: time.Now().UTC(), Synthetic: false}}}
}

func allowedMedia(media string) bool {
	switch media {
	case "text/html", "application/pdf", "application/vnd.ms-excel", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
		return true
	}
	return false
}

func validMagic(media string, raw []byte) bool {
	switch media {
	case "application/pdf":
		return bytes.HasPrefix(raw, []byte("%PDF-"))
	case "application/vnd.ms-excel":
		return bytes.HasPrefix(raw, []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1})
	case "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
		if !bytes.HasPrefix(raw, []byte("PK\x03\x04")) {
			return false
		}
		reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			return false
		}
		var total uint64
		workbook := false
		for _, file := range reader.File {
			total += file.UncompressedSize64
			if total > 50<<20 || len(reader.File) > 2048 {
				return false
			}
			if file.Name == "xl/workbook.xml" {
				workbook = true
			}
		}
		return workbook
	case "text/html":
		return strings.Contains(strings.ToLower(string(raw[:min(len(raw), 512)])), "<html") || strings.Contains(strings.ToLower(string(raw[:min(len(raw), 512)])), "<!doctype html")
	}
	return false
}

func mimeType(value string) (string, map[string]string, error) {
	if value == "" {
		return "", nil, errors.New("missing content type")
	}
	media, params, err := mime.ParseMediaType(value)
	return strings.ToLower(media), params, err
}
