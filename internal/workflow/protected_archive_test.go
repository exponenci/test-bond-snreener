package workflow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func protectedTestKey(seed byte) []byte { return bytes.Repeat([]byte{seed}, 32) }

func protectedFixture(t *testing.T, keyID string, resolver ProtectedKeyResolver) (string, ProtectedArchiveMetadata, RunArchive) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "archive.enc")
	if err := os.Chmod(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	metadata, err := CreateProtectedSyntheticRun(context.Background(), testConfig(t), time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC), path, keyID, resolver)
	if err != nil {
		t.Fatalf("create protected run: %v", err)
	}
	_, archive, err := LoadProtectedSyntheticRun(context.Background(), path, resolver)
	if err != nil {
		t.Fatalf("read protected run: %v", err)
	}
	return path, metadata, archive
}

func TestProtectedSyntheticRunEncryptedCompleteAndReplays(t *testing.T) {
	resolver := NewMockProtectedKeyResolver(map[string][]byte{"mock-v1": protectedTestKey(1)})
	path, metadata, archive := protectedFixture(t, "mock-v1", resolver)
	if metadata.Version != 1 || !metadata.Synthetic || len(metadata.ArtifactID) != 32 || len(archive.Package.Stages) != 6 || archive.Manifest.State != "COMPLETE_SYNTHETIC" || archive.Manifest.RecommendationsAllowed || archive.Manifest.OrdersAllowed {
		t.Fatalf("incomplete or unsafe protected archive: %+v, %+v", metadata, archive.Manifest)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"statement_csv", "opening_csv", "capture_run_id", "portfolio_input_sha256", "synthetic-account", archive.Manifest.RunID, archive.Manifest.ResultSHA256} {
		if bytes.Contains(data, []byte(forbidden)) {
			t.Errorf("plaintext archive leaked %q", forbidden)
		}
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 || entries[0].Name() != "archive.enc" {
		t.Fatalf("plaintext staging or unexpected file: %v, %v", entries, err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("archive permissions: %v, %v", info, err)
	}
	checkMeta, again, err := LoadProtectedSyntheticRun(context.Background(), path, resolver)
	if err != nil || checkMeta != metadata || again.Manifest.ResultSHA256 != archive.Manifest.ResultSHA256 || again.Package.Config != archive.Package.Config {
		t.Fatalf("nonreproducible readback: %v", err)
	}
	if _, err := CreateProtectedSyntheticRun(context.Background(), testConfig(t), archive.Manifest.AsOf, path, "mock-v1", resolver); !errors.Is(err, ErrProtectedArchiveExists) {
		t.Fatalf("duplicate create accepted: %v", err)
	}
}

func TestProtectedArchiveTamperWrongKeyAndCrossRunSwap(t *testing.T) {
	good := NewMockProtectedKeyResolver(map[string][]byte{"mock-v1": protectedTestKey(1)})
	pathA, _, _ := protectedFixture(t, "mock-v1", good)
	pathB, _, _ := protectedFixture(t, "mock-v1", good)
	wrong := NewMockProtectedKeyResolver(map[string][]byte{"mock-v1": protectedTestKey(2)})
	missing := NewMockProtectedKeyResolver(nil)
	for _, resolver := range []ProtectedKeyResolver{wrong, missing} {
		if _, _, err := LoadProtectedSyntheticRun(context.Background(), pathA, resolver); err == nil {
			t.Fatal("wrong or missing key accepted")
		}
	}
	original, err := os.ReadFile(pathA)
	if err != nil {
		t.Fatal(err)
	}
	other, err := os.ReadFile(pathB)
	if err != nil {
		t.Fatal(err)
	}
	var a, b protectedEnvelope
	if err := json.Unmarshal(original, &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(other, &b); err != nil {
		t.Fatal(err)
	}
	a.Ciphertext[18] ^= 1
	a.Metadata.CipherSHA256 = fileHash(a.Ciphertext)
	tampered, _ := json.Marshal(a)
	if err := os.WriteFile(pathA, tampered, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadProtectedSyntheticRun(context.Background(), pathA, good); err == nil {
		t.Fatal("tampered ciphertext accepted after hash rewrite")
	}
	a.Ciphertext = b.Ciphertext
	a.Metadata.CipherSHA256 = b.Metadata.CipherSHA256
	a.Metadata.CipherBytes = b.Metadata.CipherBytes
	swapped, _ := json.Marshal(a)
	if err := os.WriteFile(pathA, swapped, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadProtectedSyntheticRun(context.Background(), pathA, good); err == nil {
		t.Fatal("cross-run ciphertext swap accepted")
	}
	b.Metadata.ArtifactID = a.Metadata.ArtifactID
	changedID, _ := json.Marshal(b)
	if err := os.WriteFile(pathB, changedID, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadProtectedSyntheticRun(context.Background(), pathB, good); err == nil {
		t.Fatal("changed authenticated artifact ID accepted")
	}
}

func TestProtectedArchiveMalformedOversizeAndKeyRotation(t *testing.T) {
	keys := NewMockProtectedKeyResolver(map[string][]byte{"mock-v1": protectedTestKey(1), "mock-v2": protectedTestKey(2)})
	oldPath, _, _ := protectedFixture(t, "mock-v1", keys)
	newPath, _, _ := protectedFixture(t, "mock-v2", keys)
	newOnly := NewMockProtectedKeyResolver(map[string][]byte{"mock-v2": protectedTestKey(2)})
	if _, _, err := LoadProtectedSyntheticRun(context.Background(), oldPath, newOnly); !errors.Is(err, ErrProtectedKey) {
		t.Fatalf("lost old key did not block readback: %v", err)
	}
	if _, _, err := LoadProtectedSyntheticRun(context.Background(), newPath, newOnly); err != nil {
		t.Fatalf("rotated key unavailable: %v", err)
	}
	for _, value := range [][]byte{[]byte(`{"metadata":{}}`), []byte(`{"metadata":{},"unknown":1}`), bytes.Repeat([]byte("x"), maxProtectedFile+1)} {
		path := filepath.Join(t.TempDir(), "bad.enc")
		if err := os.WriteFile(path, value, 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := LoadProtectedSyntheticRun(context.Background(), path, keys); err == nil {
			t.Fatal("malformed or oversized envelope accepted")
		}
	}
	if _, err := CreateProtectedSyntheticRun(context.Background(), testConfig(t), time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), filepath.Join(t.TempDir(), "early.enc"), "mock-v1", keys); err == nil {
		t.Fatal("future-retrieved synthetic report accepted")
	}
	if _, err := keys.ResolveKey(context.Background(), "broker-token", "mock-v1"); !errors.Is(err, ErrProtectedKey) {
		t.Fatalf("key resolved for wrong purpose: %v", err)
	}
}

func TestProtectedArchiveRejectsStageGapAndLiveConfiguration(t *testing.T) {
	ctx := context.Background()
	asOf := time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC)
	cfg := testConfig(t)
	m, p, capture, err := computeProtectedSyntheticRun(ctx, cfg, asOf)
	if err != nil {
		t.Fatal(err)
	}
	assertInvalid := func(label string) {
		m.ResultSHA256, err = resultHash(m)
		if err != nil {
			t.Fatal(err)
		}
		if err := validateProtectedPayload(ctx, protectedPayload{m, p, capture}); err == nil {
			t.Fatalf("%s accepted with a recomputed manifest hash", label)
		}
	}
	m.Stages[2].Name = "NOT_SCREENER"
	assertInvalid("stage-order mutation")
	m.Stages[2].Name = stageOrder[2]
	m.Stages[5].State = "FAILED"
	assertInvalid("final memo-stage state mutation")
	m.Stages[5].State = "COMPLETE"
	m.Stages[5].FailureCode = "MEMO_FAILED"
	assertInvalid("final memo-stage failure mutation")
	m.Stages[5].FailureCode = ""
	m.Gaps[1] = "LIVE_VALIDATED"
	assertInvalid("safety-gap mutation")
	for _, backend := range []string{"postgres", "live"} {
		blocked := cfg
		if backend == "live" {
			blocked.Mode = "live"
		} else {
			blocked.IngestionBackend = backend
		}
		path := filepath.Join(t.TempDir(), "blocked.enc")
		if _, err := CreateProtectedSyntheticRun(ctx, blocked, asOf, path, "mock-v1", NewMockProtectedKeyResolver(map[string][]byte{"mock-v1": protectedTestKey(1)})); err == nil {
			t.Fatalf("%s configuration accepted", backend)
		}
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("rejected %s configuration wrote an archive", backend)
		}
	}
}

func TestProtectedArchiveRejectsSymlinkAndWeakPermissions(t *testing.T) {
	resolver := NewMockProtectedKeyResolver(map[string][]byte{"mock-v1": protectedTestKey(1)})
	path, _, _ := protectedFixture(t, "mock-v1", resolver)
	link := filepath.Join(t.TempDir(), "archive-link.enc")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadProtectedSyntheticRun(context.Background(), link, resolver); !errors.Is(err, ErrProtectedArchive) {
		t.Fatalf("symlink accepted: %v", err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadProtectedSyntheticRun(context.Background(), path, resolver); !errors.Is(err, ErrProtectedArchive) {
		t.Fatalf("world-readable archive accepted: %v", err)
	}
	publicTarget := filepath.Join(t.TempDir(), "public.enc")
	if err := os.Chmod(filepath.Dir(publicTarget), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateProtectedSyntheticRun(context.Background(), testConfig(t), time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC), publicTarget, "mock-v1", resolver); !errors.Is(err, ErrProtectedArchive) {
		t.Fatalf("public directory accepted: %v", err)
	}
}

func TestProtectedArchiveRetentionDryRunAndFreshRestore(t *testing.T) {
	resolver := NewMockProtectedKeyResolver(map[string][]byte{"mock-v1": protectedTestKey(1)})
	source, metadata, archive := protectedFixture(t, "mock-v1", resolver)
	policy := ProtectedRetentionPolicy{ExpireAfter: 24 * time.Hour}
	expires := metadata.CreatedAt.Add(policy.ExpireAfter)
	for _, tc := range []struct {
		now     time.Time
		expired bool
	}{{expires.Add(-time.Nanosecond), false}, {expires, true}, {expires.Add(time.Nanosecond), true}} {
		plan, err := PlanProtectedRetention(context.Background(), []string{source}, tc.now, policy, resolver)
		if err != nil || len(plan) != 1 || plan[0].Expired != tc.expired || !plan[0].ExpiresAt.Equal(expires) {
			t.Fatalf("retention edge %+v: %+v, %v", tc, plan, err)
		}
		if _, err := os.Stat(source); err != nil {
			t.Fatal("dry-run removed archive")
		}
	}
	if _, err := PlanProtectedRetention(context.Background(), []string{source, source}, expires, policy, resolver); err == nil {
		t.Fatal("duplicate retention candidate accepted")
	}
	target := filepath.Join(t.TempDir(), "restored.enc")
	if err := os.Chmod(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	got, err := RestoreProtectedSyntheticRun(context.Background(), source, target, resolver)
	if err != nil || got != metadata {
		t.Fatalf("fresh restore: %v", err)
	}
	_, restored, err := LoadProtectedSyntheticRun(context.Background(), target, resolver)
	if err != nil || restored.Manifest.ResultSHA256 != archive.Manifest.ResultSHA256 || !strings.EqualFold(got.CipherSHA256, metadata.CipherSHA256) {
		t.Fatalf("restored replay mismatch: %v", err)
	}
	if _, err := RestoreProtectedSyntheticRun(context.Background(), source, target, resolver); !errors.Is(err, ErrProtectedArchiveExists) {
		t.Fatalf("occupied restore target accepted: %v", err)
	}
	wrong := NewMockProtectedKeyResolver(map[string][]byte{"mock-v1": protectedTestKey(2)})
	blocked := filepath.Join(t.TempDir(), "blocked.enc")
	if err := os.Chmod(filepath.Dir(blocked), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreProtectedSyntheticRun(context.Background(), source, blocked, wrong); err == nil {
		t.Fatal("wrong-key restore accepted")
	}
	if _, err := os.Stat(blocked); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("restore target mutated before authentication: %v", err)
	}
}
