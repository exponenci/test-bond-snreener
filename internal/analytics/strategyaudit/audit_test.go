package strategyaudit

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/sigaziev/bond-screener/internal/analytics/strategy"
)

func fixture(t *testing.T) strategy.Input {
	t.Helper()
	input, err := strategy.SyntheticFixture()
	if err != nil {
		t.Fatal(err)
	}
	return input
}

func TestCreateReplayAndIdenticalDuplicate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "audit")
	store := Store{Dir: dir}
	input := fixture(t)
	first, err := store.Create("frozen_case_1", input)
	if err != nil {
		t.Fatal(err)
	}
	if !first.Synthetic || first.State != "ABSTAIN" || first.StrategyVersion == "" || first.SHA256 == "" || first.ConstraintsSHA256 == "" || first.InputSHA256 == "" || first.ResultSHA256 == "" {
		t.Fatalf("unsafe or incomplete audit record: %+v", first)
	}
	prior, err := store.Create("frozen_case_1", input)
	if err != nil || prior.SHA256 != first.SHA256 {
		t.Fatalf("identical duplicate did not preserve record: %v %+v", err, prior)
	}
	different := input
	different.Corporate.Quote.Ref += "-correction"
	if _, err := strategy.Evaluate(different); err != nil {
		t.Fatalf("conflict fixture itself invalid: %v", err)
	}
	if _, err := store.Create("frozen_case_1", different); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflicting duplicate was accepted: %v", err)
	}
	loaded, err := store.Load("frozen_case_1")
	if err != nil || !reflect.DeepEqual(first, loaded) {
		t.Fatalf("load mismatch: %v", err)
	}
	replayed, err := store.Replay("frozen_case_1")
	if err != nil {
		t.Fatal(err)
	}
	want, err := strategy.Evaluate(input)
	if err != nil || !reflect.DeepEqual(replayed, want) {
		t.Fatalf("replay mismatch: %v", err)
	}
	info, err := os.Stat(filepath.Join(dir, "frozen_case_1.json"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("artifact not private: %v", err)
	}
	info, err = os.Stat(dir)
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("directory not private: %v", err)
	}
	var archivedInput strategy.Input
	if err := json.Unmarshal(first.Input, &archivedInput); err != nil {
		t.Fatal(err)
	}
	if len(first.Input) == 0 || len(first.Result) == 0 || !bytes.Equal(input.Corporate.Quote.Raw, archivedInput.Corporate.Quote.Raw) || !bytes.Equal(input.Corporate.Schedule.Terms.Raw, archivedInput.Corporate.Schedule.Terms.Raw) || !bytes.Equal(input.OFZ.Schedule.Terms.Raw, archivedInput.OFZ.Schedule.Terms.Raw) || !bytes.Equal(input.Deposit.Raw, archivedInput.Deposit.Raw) {
		t.Fatal("source-backed input bytes or result missing")
	}
}

func TestTamperAndSymlinkFailClosed(t *testing.T) {
	t.Run("corrupt byte", func(t *testing.T) {
		store := Store{Dir: filepath.Join(t.TempDir(), "audit")}
		if _, err := store.Create("case", fixture(t)); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(store.Dir, "case.json")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		data = bytes.Replace(data, []byte(`"state":"ABSTAIN"`), []byte(`"state":"APPROVE"`), 1)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Load("case"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("tamper was accepted: %v", err)
		}
	})
	t.Run("rehashed result", func(t *testing.T) {
		store := Store{Dir: filepath.Join(t.TempDir(), "audit")}
		if _, err := store.Create("case", fixture(t)); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(store.Dir, "case.json")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var record Record
		if err := json.Unmarshal(data, &record); err != nil {
			t.Fatal(err)
		}
		record.Result = bytes.Replace(record.Result, []byte(`"state":"ABSTAIN"`), []byte(`"state":"APPROVE"`), 1)
		record.ResultSHA256 = digest(record.Result)
		_, data, err = seal(record)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Load("case"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("rehashed changed result passed replay: %v", err)
		}
	})
	t.Run("artifact symlink", func(t *testing.T) {
		store := Store{Dir: filepath.Join(t.TempDir(), "audit")}
		if _, err := store.Create("case", fixture(t)); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(store.Dir, "case.json")
		if err := os.Rename(path, path+".original"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path+".original", path); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Load("case"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("artifact symlink was accepted: %v", err)
		}
		if _, err := store.Create("case", fixture(t)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("symlink duplicate was accepted: %v", err)
		}
	})
	t.Run("directory symlink", func(t *testing.T) {
		base := t.TempDir()
		private := filepath.Join(base, "private")
		if err := os.Mkdir(private, 0700); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(base, "link")
		if err := os.Symlink(private, link); err != nil {
			t.Fatal(err)
		}
		store := Store{Dir: link}
		if _, err := store.Create("case", fixture(t)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("directory symlink was accepted: %v", err)
		}
	})
}

func TestInvalidPathAndPublicDirectory(t *testing.T) {
	input := fixture(t)
	store := Store{Dir: filepath.Join(t.TempDir(), "audit")}
	for _, id := range []string{"", "../escape", "x/y", ".", "with space"} {
		if _, err := store.Create(id, input); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted invalid id %q: %v", id, err)
		}
	}
	dir := filepath.Join(t.TempDir(), "public")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := (Store{Dir: dir}).Create("case", input); !errors.Is(err, ErrInvalid) {
		t.Fatalf("accepted public directory: %v", err)
	}
}

func TestNoncanonicalRawSourceBytesRejected(t *testing.T) {
	input := fixture(t)
	input.Corporate.Quote.Raw = append([]byte(" "), input.Corporate.Quote.Raw...)
	h := sha256.Sum256(input.Corporate.Quote.Raw)
	input.Corporate.Quote.SHA256 = hex.EncodeToString(h[:])
	store := Store{Dir: filepath.Join(t.TempDir(), "audit")}
	if _, err := store.Create("case", input); !errors.Is(err, ErrInvalid) {
		t.Fatalf("source byte compaction was silently accepted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(store.Dir, "case.json")); !os.IsNotExist(err) {
		t.Fatalf("rejected input created an artifact: %v", err)
	}
}
