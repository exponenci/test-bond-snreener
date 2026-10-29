package acquire

import (
	"context"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func directTask() Task {
	return Task{IssuerRef: "synthetic-issuer", Period: "2025", Kind: "annual_report", Method: DirectDocument, AsOf: time.Now().UTC(), URL: "https://reports.example.org/2025.pdf", Source: "synthetic-official", PublishedAt: t0, EffectiveFrom: t0}
}

func directAdapter() DirectDocumentAdapter {
	policy := SourcePolicy{Grants: map[string]SourceGrant{"reports.example.org": {Host: "reports.example.org", AccessApproved: true, AutomationApproved: true, RetentionApproved: true, RedistributionApproved: true}}}
	resolver := func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
	}
	return NewDirectDocumentAdapter(policy, resolver)
}

func response(status int, media, location, body string) *http.Response {
	header := http.Header{}
	if media != "" {
		header.Set("Content-Type", media)
	}
	if location != "" {
		header.Set("Location", location)
	}
	return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}
}

func TestDirectDocumentPermittedFetch(t *testing.T) {
	a := directAdapter()
	a.roundTrip = func(req *http.Request, checked ValidatedURL) (*http.Response, error) {
		if req.URL.Scheme != "https" || checked.Host != "reports.example.org" || checked.Addresses[0].String() != "8.8.8.8" {
			t.Fatalf("unsafe transport request: %s %+v", req.URL, checked)
		}
		return response(200, "application/pdf", "", "%PDF-1.7 synthetic"), nil
	}
	got, err := a.Acquire(context.Background(), directTask())
	if err != nil || len(got.Failures) != 0 || len(got.Artifacts) != 1 {
		t.Fatalf("fetch failed: %+v %v", got, err)
	}
	item := got.Artifacts[0]
	if item.Synthetic || item.Status != "FETCHED_UNPERSISTED" || item.SHA256 != ContentSHA256(got.Payloads[item.ID]) || item.MediaType != "application/pdf" {
		t.Fatalf("bad artifact: %+v", item)
	}
	if len(item.RedirectChain) != 1 || item.RedirectChain[0] != item.URL {
		t.Fatal("missing redirect provenance")
	}
}

func TestDirectDocumentRedirectAndContentGates(t *testing.T) {
	for _, tc := range []struct {
		name   string
		first  *http.Response
		second *http.Response
		want   string
	}{
		{"downgrade", response(302, "", "http://reports.example.org/a.pdf", ""), nil, "SOURCE_POLICY_BLOCKED"},
		{"private redirect", response(302, "", "https://127.0.0.1/a.pdf", ""), nil, "SOURCE_POLICY_BLOCKED"},
		{"unapproved redirect", response(302, "", "https://other.example.org/a.pdf", ""), nil, "SOURCE_POLICY_BLOCKED"},
		{"bad media", response(200, "text/plain", "", "hello"), nil, "UNSUPPORTED_MEDIA_TYPE"},
		{"mime spoof", response(200, "application/pdf", "", "<html>not pdf</html>"), nil, "CONTENT_TYPE_MISMATCH"},
		{"captcha", response(200, "text/html", "", "<html>CAPTCHA required</html>"), nil, "CAPTCHA_BLOCKED"},
		{"large", &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/pdf"}}, Body: io.NopCloser(strings.NewReader("%PDF-")), ContentLength: maxDocumentBytes + 1}, nil, "DOCUMENT_TOO_LARGE"},
		{"valid redirect", response(302, "", "/final.pdf", ""), response(200, "application/pdf", "", "%PDF-1.7 synthetic"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := directAdapter()
			calls := 0
			a.roundTrip = func(_ *http.Request, _ ValidatedURL) (*http.Response, error) {
				calls++
				if calls == 1 {
					return tc.first, nil
				}
				return tc.second, nil
			}
			got, err := a.Acquire(context.Background(), directTask())
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if len(got.Artifacts) != 1 || len(got.Artifacts[0].RedirectChain) != 2 {
					t.Fatalf("redirect failed: %+v", got)
				}
				return
			}
			if len(got.Artifacts) != 0 || len(got.Failures) != 1 || got.Failures[0].Code != tc.want {
				t.Fatalf("want %s, got %+v", tc.want, got)
			}
		})
	}
}
