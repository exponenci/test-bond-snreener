// Package marketfile reads bounded, source-labeled short-horizon research files.
package marketfile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/sigaziev/bond-screener/internal/analytics/shorthorizon"
)

const maxBytes = 16 << 20

type Source struct{ Path string }
type SignalSource struct{ Path string }

func decode(path string, out any) error {
	if path == "" {
		return errors.New("market file path required")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() > maxBytes {
		return errors.New("research file unavailable or exceeds 16 MiB")
	}
	d := json.NewDecoder(io.LimitReader(f, maxBytes+1))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return fmt.Errorf("decode research file: %w", err)
	}
	var extra any
	if err := d.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("research file must contain exactly one JSON object")
	}
	return nil
}

func (s Source) Snapshot(ctx context.Context) (shorthorizon.Input, error) {
	if err := ctx.Err(); err != nil {
		return shorthorizon.Input{}, err
	}
	var in shorthorizon.Input
	if err := decode(s.Path, &in); err != nil {
		return shorthorizon.Input{}, err
	}
	return in, nil
}

func (s SignalSource) Signal(ctx context.Context) (shorthorizon.Report, error) {
	if err := ctx.Err(); err != nil {
		return shorthorizon.Report{}, err
	}
	var in shorthorizon.Report
	if err := decode(s.Path, &in); err != nil {
		return shorthorizon.Report{}, err
	}
	return in, nil
}
