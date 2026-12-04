package marketfile

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestStrictResearchFile(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"unknown field", `{"as_of":"2026-01-01T00:00:00Z","source_ref":"x","synthetic":true,"bonds":[],"surprise":true}`},
		{"trailing object", `{"as_of":"2026-01-01T00:00:00Z","source_ref":"x","synthetic":true,"bonds":[]} {}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "input.json")
			if err := os.WriteFile(path, []byte(tc.body), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := (Source{Path: path}).Snapshot(context.Background()); err == nil {
				t.Fatal("invalid research file accepted")
			}
		})
	}
}
