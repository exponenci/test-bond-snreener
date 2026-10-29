package coverage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/connectors/tinvest"
)

type failingReadOnlyCollector struct {
	err   error
	errs  []error
	delay time.Duration
	calls int
}

func (f *failingReadOnlyCollector) CollectBundle(context.Context, string, time.Time, time.Time) (tinvest.ReadOnlyBundle, error) {
	f.calls++
	if len(f.errs) >= f.calls {
		return tinvest.ReadOnlyBundle{}, f.errs[f.calls-1]
	}
	return tinvest.ReadOnlyBundle{}, f.err
}
func (f *failingReadOnlyCollector) RetryAfter() time.Duration { return f.delay }

func TestReadOnlyCaptureSpecRedactionAndFailClosed(t *testing.T) {
	spec := ReadOnlySpec{ExpectedAccountIDs: []string{"owner-secret-a", "owner-secret-b"}, SelectedUID: "synthetic-bond-1", From: fixtureAsOf.Add(-time.Hour), To: fixtureAsOf.Add(time.Hour)}
	encoded, _ := json.Marshal(spec)
	for _, view := range []string{string(encoded), fmt.Sprintf("%+v", spec), fmt.Sprintf("%#v", spec)} {
		if strings.Contains(view, "owner-secret") {
			t.Fatalf("spec leaked: %s", view)
		}
	}
	var logs bytes.Buffer
	slog.New(slog.NewTextHandler(&logs, nil)).Info("spec", slog.Any("value", spec))
	slog.New(slog.NewJSONHandler(&logs, nil)).Info("spec", slog.Any("value", spec))
	if strings.Contains(logs.String(), "owner-secret") {
		t.Fatal("structured log leaked roster")
	}
	f := &failingReadOnlyCollector{err: tinvest.ErrReadOnlyAuth}
	if s, err := CaptureReadOnly(context.Background(), f, spec); !errors.Is(err, ErrIncomplete) || s.ManifestSHA256 != "" || strings.Contains(err.Error(), "owner-secret") || f.calls != 1 {
		t.Fatalf("unsafe failure: %+v %v", s, err)
	}
	f = &failingReadOnlyCollector{err: tinvest.ErrReadOnlyLimited, delay: time.Hour}
	if _, err := CaptureReadOnly(context.Background(), f, spec); !errors.Is(err, ErrIncomplete) || !strings.Contains(err.Error(), "RATE_LIMITED") || f.calls != 1 {
		t.Fatalf("unsafe long retry: %v", err)
	}
	bad := spec
	bad.ExpectedAccountIDs = []string{"owner-secret-a", "owner-secret-a"}
	if _, err := CaptureReadOnly(context.Background(), f, bad); !errors.Is(err, ErrIncomplete) || f.calls != 1 {
		t.Fatalf("duplicate roster accepted: %v", err)
	}
	f = &failingReadOnlyCollector{errs: []error{tinvest.ErrReadOnlyLimited, tinvest.ErrReadOnlyAuth}, delay: time.Millisecond}
	if s, err := CaptureReadOnly(context.Background(), f, spec); !errors.Is(err, ErrIncomplete) || !strings.Contains(err.Error(), "AUTH_UNAVAILABLE") || f.calls != 2 || s.ManifestSHA256 != "" {
		t.Fatalf("partial first attempt published: %+v %v calls=%d", s, err, f.calls)
	}
	ctx, cancel := context.WithCancel(context.Background())
	f = &failingReadOnlyCollector{err: tinvest.ErrReadOnlyLimited, delay: time.Second}
	go func() { time.Sleep(time.Millisecond); cancel() }()
	if s, err := CaptureReadOnly(ctx, f, spec); !errors.Is(err, ErrIncomplete) || !strings.Contains(err.Error(), "INTERRUPTED") || f.calls != 1 || s.ManifestSHA256 != "" {
		t.Fatalf("retry wait ignored cancel: %+v %v calls=%d", s, err, f.calls)
	}
}
