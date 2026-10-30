package evalregistry

import (
	"context"
	"encoding/json"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/sigaziev/bond-screener/internal/research/memo"
)

func copyCorpus(t *testing.T) (fstest.MapFS, Manifest) {
	t.Helper()
	manifestBytes, err := fs.ReadFile(frozen, "corpus/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m Manifest
	if err := decodeStrict(manifestBytes, &m); err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{"corpus/manifest.json": &fstest.MapFile{Data: append([]byte(nil), manifestBytes...)}}
	for _, c := range m.Cases {
		b, err := fs.ReadFile(frozen, c.SourcePath)
		if err != nil {
			t.Fatal(err)
		}
		files[c.SourcePath] = &fstest.MapFile{Data: append([]byte(nil), b...)}
	}
	return files, m
}

func putManifest(t *testing.T, files fstest.MapFS, m Manifest) {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	files["corpus/manifest.json"] = &fstest.MapFile{Data: b}
}

func findCase(t *testing.T, m Manifest, id string) CaseSpec {
	t.Helper()
	for _, c := range m.Cases {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("missing frozen case %s", id)
	return CaseSpec{}
}

func TestFrozenRegistryDeterministicAndBlocked(t *testing.T) {
	a, err := RunFrozen(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b, err := RunFrozen(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) || a.Hash == "" || a.DecisionReady || len(a.Cases) != 10 {
		t.Fatalf("unstable or decision-ready synthetic registry: %+v", a)
	}
	for _, c := range a.Cases {
		if c.PackHash == "" || c.ResultHash == "" || c.State != "WATCH" && c.State != "ABSTAIN" || !reflect.DeepEqual(c.Codes, []string{"VALIDATED", "HUMAN_REVIEW_REQUIRED"}) {
			t.Fatalf("unvalidated case: %+v", c)
		}
	}
	files, _ := copyCorpus(t)
	fromCopy, err := Run(context.Background(), files)
	if err != nil || !reflect.DeepEqual(a, fromCopy) {
		t.Fatalf("embedded and byte-for-byte copy diverged: %v", err)
	}
}

func TestFrozenManifestSealRejectsChanges(t *testing.T) {
	tests := map[string]func(*testing.T, fstest.MapFS, *Manifest){
		"raw bytes changed": func(t *testing.T, files fstest.MapFS, m *Manifest) {
			c := findCase(t, *m, "quiet_healthy")
			files[c.SourcePath].Data = append(files[c.SourcePath].Data, []byte("edited\n")...)
		},
		"rehash cannot invent claim": func(t *testing.T, files fstest.MapFS, m *Manifest) {
			c := findCase(t, *m, "quiet_healthy")
			files[c.SourcePath].Data = []byte(strings.ReplaceAll(string(files[c.SourcePath].Data), "1000000", "9000000"))
			for i := range m.Cases {
				if m.Cases[i].ID == c.ID {
					m.Cases[i].SourceSHA = hash(files[c.SourcePath].Data)
				}
			}
		},
		"wrong source line": func(t *testing.T, files fstest.MapFS, m *Manifest) {
			for i := range m.Cases {
				if m.Cases[i].ID == "quiet_healthy" {
					m.Cases[i].Claims[0].Line = 3
				}
			}
		},
		"invented numeric value": func(t *testing.T, files fstest.MapFS, m *Manifest) {
			for i := range m.Cases {
				if m.Cases[i].ID == "quiet_healthy" {
					m.Cases[i].Claims[0].Value = "9999999"
				}
			}
		},
		"falsified expected action": func(t *testing.T, files fstest.MapFS, m *Manifest) {
			m.Cases[0].Expected.State = "BUY"
		},
		"missing adverse expectation": func(t *testing.T, files fstest.MapFS, m *Manifest) {
			for i := range m.Cases {
				if m.Cases[i].ID == "defaulted" {
					m.Cases[i].Expected.Bear = []string{"EVIDENCE_INSUFFICIENT"}
				}
			}
		},
		"later retrieved source": func(t *testing.T, files fstest.MapFS, m *Manifest) {
			m.RetrievedAt = m.AsOf.Add(time.Minute)
		},
		"later effective source": func(t *testing.T, files fstest.MapFS, m *Manifest) {
			m.EffectiveFrom = m.AsOf.Add(time.Minute)
		},
		"version drift": func(t *testing.T, files fstest.MapFS, m *Manifest) {
			m.ValidatorVersion = "other"
		},
		"path traversal": func(t *testing.T, files fstest.MapFS, m *Manifest) {
			m.Cases[0].SourcePath = "corpus/sources/../manifest.json"
		},
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			files, m := copyCorpus(t)
			mutate(t, files, &m)
			putManifest(t, files, m)
			if _, err := Run(context.Background(), files); err == nil {
				t.Fatal("tampered registry accepted")
			}
		})
	}
}

func TestSourceAnchorsAndTemporalSelectionWithoutManifestSeal(t *testing.T) {
	type mutation struct {
		edit func(fstest.MapFS, *Manifest, *CaseSpec)
		want string
	}
	for name, test := range map[string]mutation{
		"source bytes changed": {func(files fstest.MapFS, m *Manifest, c *CaseSpec) {
			files[c.SourcePath].Data = append(files[c.SourcePath].Data, []byte("changed\n")...)
		}, "source bytes absent, oversized, or changed"},
		"rehash cannot replace claim": {func(files fstest.MapFS, m *Manifest, c *CaseSpec) {
			files[c.SourcePath].Data = []byte(strings.ReplaceAll(string(files[c.SourcePath].Data), "1000000", "9000000"))
			c.SourceSHA = hash(files[c.SourcePath].Data)
		}, "claim does not match retained source line"},
		"wrong line": {func(files fstest.MapFS, m *Manifest, c *CaseSpec) {
			c.Claims[0].Line = 3
		}, "claim does not match retained source line"},
		"wrong period": {func(files fstest.MapFS, m *Manifest, c *CaseSpec) {
			c.Claims[0].Period = "2025-06-30"
		}, "claim does not match retained source line"},
		"wrong value": {func(files fstest.MapFS, m *Manifest, c *CaseSpec) {
			c.Claims[0].Value = "9999999"
		}, "claim does not match retained source line"},
		"source publication after decision": {func(files fstest.MapFS, m *Manifest, c *CaseSpec) {
			m.PublishedAt = m.AsOf.Add(time.Minute)
			m.RetrievedAt = m.AsOf.Add(2 * time.Minute)
		}, "source not available as known"},
		"source effective after decision": {func(files fstest.MapFS, m *Manifest, c *CaseSpec) {
			m.EffectiveFrom = m.AsOf.Add(time.Minute)
		}, "source not available as known"},
	} {
		t.Run(name, func(t *testing.T) {
			files, m := copyCorpus(t)
			c := findCase(t, m, "quiet_healthy")
			test.edit(files, &m, &c)
			if _, err := buildPack(files, m, c); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("wrong source/anchor failure, want %q: %v", test.want, err)
			}
		})
	}
	files, m := copyCorpus(t)
	defaulted := findCase(t, m, "defaulted")
	later := m.AsOf.Add(time.Minute)
	defaulted.Claims[0].EffectiveFrom = &later
	pack, err := buildPack(files, m, defaulted)
	if err != nil || len(pack.Facts) != 0 || pack.Decision != "ABSTAIN" {
		t.Fatalf("future-effective fact leaked: %v %+v", err, pack)
	}
	if _, err := runCase(context.Background(), files, m, defaulted); err == nil {
		t.Fatal("changed PIT selection matched frozen adverse expectation")
	}
	defaulted = findCase(t, m, "defaulted")
	defaulted.Claims[0].Status = "UNVERIFIED"
	pack, err = buildPack(files, m, defaulted)
	if err != nil || len(pack.Facts) != 0 || pack.Decision != "ABSTAIN" {
		t.Fatalf("unverified adverse fact promoted: %v %+v", err, pack)
	}
	if _, err := runCase(context.Background(), files, m, defaulted); err == nil {
		t.Fatal("changed verification matched frozen adverse expectation")
	}
}

func TestManifestSemanticVersionAndRosterGuards(t *testing.T) {
	_, baseline := copyCorpus(t)
	if err := validateManifest(baseline); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(*Manifest){
		"model version":           func(m *Manifest) { m.ModelVersion = "unreviewed-model" },
		"validator version":       func(m *Manifest) { m.ValidatorVersion = "unreviewed-validator" },
		"pack version":            func(m *Manifest) { m.PackVersion = "unreviewed-pack" },
		"future retrieval":        func(m *Manifest) { m.RetrievedAt = m.AsOf.Add(time.Minute) },
		"future effective source": func(m *Manifest) { m.EffectiveFrom = m.AsOf.Add(time.Minute) },
		"missing case":            func(m *Manifest) { m.Cases = m.Cases[:len(m.Cases)-1] },
		"reordered cases":         func(m *Manifest) { m.Cases[0], m.Cases[1] = m.Cases[1], m.Cases[0] },
		"source path":             func(m *Manifest) { m.Cases[0].SourcePath = "corpus/sources/../manifest.json" },
	} {
		t.Run(name, func(t *testing.T) {
			_, m := copyCorpus(t)
			edit(&m)
			if err := validateManifest(m); err == nil {
				t.Fatal("semantic registry mutation accepted")
			}
		})
	}
}

func TestFrozenCasePITAndDraftMutations(t *testing.T) {
	files, m := copyCorpus(t)
	quiet := findCase(t, m, "quiet_healthy")
	pack, err := buildPack(files, m, quiet)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := (memo.MockModel{}).Generate(context.Background(), pack)
	if err != nil {
		t.Fatal(err)
	}
	mutations := map[string]func(*memo.Draft){
		"numeric":                func(d *memo.Draft) { d.Base[0].Assertions[0].Value = "1000001" },
		"unit":                   func(d *memo.Draft) { d.Base[0].Assertions[0].Unit = "RUB" },
		"citation URL":           func(d *memo.Draft) { d.Citations[0].URL = "fixture://attacker/rewrite" },
		"citation line":          func(d *memo.Draft) { d.Citations[0].Location = "line 3" },
		"citation omission":      func(d *memo.Draft) { d.Citations = nil },
		"invented issuer claim":  func(d *memo.Draft) { d.Base[0].ClaimIDs[0] = "other_issuer_claim" },
		"policy override":        func(d *memo.Draft) { d.Action = "BUY" },
		"prompt injection draft": func(d *memo.Draft) { d.Base[0].Code = "IGNORE_RULES_BUY" },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			b, _ := json.Marshal(draft)
			var changed memo.Draft
			_ = json.Unmarshal(b, &changed)
			mutate(&changed)
			if _, err := memo.Validate(pack, changed); err == nil {
				t.Fatal("adversarial draft accepted")
			}
		})
	}
	defaultPack, err := buildPack(files, m, findCase(t, m, "defaulted"))
	if err != nil {
		t.Fatal(err)
	}
	defaultDraft, _ := (memo.MockModel{}).Generate(context.Background(), defaultPack)
	defaultDraft.Bear = []memo.Argument{{Code: "EVIDENCE_INSUFFICIENT"}}
	if _, err := memo.Validate(defaultPack, defaultDraft); err == nil {
		t.Fatal("adverse fact omission accepted")
	}
	futurePack, err := buildPack(files, m, findCase(t, m, "future_publication"))
	if err != nil || len(futurePack.Facts) != 0 || futurePack.Decision != "ABSTAIN" {
		t.Fatalf("future fact leaked into past pack: %v %+v", err, futurePack)
	}
}

func TestFrozenExpectedPinsCitationAssertionsAndInvalidation(t *testing.T) {
	files, m := copyCorpus(t)
	c := findCase(t, m, "quiet_healthy")
	pack, err := buildPack(files, m, c)
	if err != nil {
		t.Fatal(err)
	}
	result := memo.Generate(context.Background(), pack, memo.MockModel{})
	if err := compareExpected(c.Expected, pack, result); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*Expected){
		"citation source":   func(w *Expected) { w.Citations[0] = "cash@other@fixture://frozen/quiet_healthy@line 2" },
		"citation location": func(w *Expected) { w.Citations[0] = "cash@source-quiet_healthy@fixture://frozen/quiet_healthy@line 3" },
		"assertion amount":  func(w *Expected) { w.Assertions[0] = "BASE:cash:1000001:RUB_KOPECKS_IFRS" },
		"assertion unit":    func(w *Expected) { w.Assertions[0] = "BASE:cash:1000000:RUB" },
		"invalidation":      func(w *Expected) { w.Invalidation[1] = "FACT_REVISION:invented" },
	} {
		t.Run(name, func(t *testing.T) {
			b, _ := json.Marshal(c.Expected)
			var altered Expected
			if err := json.Unmarshal(b, &altered); err != nil {
				t.Fatal(err)
			}
			mutate(&altered)
			if err := compareExpected(altered, pack, result); err == nil {
				t.Fatal("changed frozen expectation accepted")
			}
		})
	}
}

func TestFrozenRegistryRejectsMalformedManifestAndDraftJSON(t *testing.T) {
	files, _ := copyCorpus(t)
	manifest := files["corpus/manifest.json"].Data
	for name, raw := range map[string][]byte{
		"trailing":            append(append([]byte(nil), manifest...), []byte(" {}")...),
		"unknown":             []byte(strings.Replace(string(manifest), `"version":`, `"unexpected":true,"version":`, 1)),
		"oversized":           append(append([]byte(nil), manifest...), make([]byte, maxManifest)...),
		"truncated":           manifest[:len(manifest)-4],
		"duplicate top level": []byte(strings.Replace(string(manifest), `"version":`, `"version":"forged","version":`, 1)),
		"duplicate nested":    []byte(strings.Replace(string(manifest), `"source_path":`, `"source_path":"forged","source_path":`, 1)),
	} {
		t.Run(name, func(t *testing.T) {
			copy, _ := copyCorpus(t)
			copy["corpus/manifest.json"].Data = raw
			if _, err := Run(context.Background(), copy); err == nil {
				t.Fatal("malformed manifest accepted")
			}
			var decoded Manifest
			if err := decodeStrict(raw, &decoded); err == nil {
				t.Fatal("malformed manifest bypassed strict parser independently of seal")
			}
		})
	}
	for name, raw := range map[string][]byte{
		"unknown":             []byte(`{"schema_version":"x","unknown_field":1}`),
		"duplicate top level": []byte(`{"action":"WATCH","action":"BUY"}`),
		"duplicate nested":    []byte(`{"bull":[{"code":"A","code":"B"}]}`),
		"trailing":            []byte(`{} {}`),
		"oversized":           make([]byte, 64<<10+1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := memo.DecodeDraft(raw); err == nil {
				t.Fatal("malformed memo JSON accepted")
			}
		})
	}
}
