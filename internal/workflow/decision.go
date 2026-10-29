package workflow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/optimizer"
	"github.com/sigaziev/bond-screener/internal/analytics/scenario"
	"github.com/sigaziev/bond-screener/internal/config"
	"github.com/sigaziev/bond-screener/internal/research/memo"
)

const SyntheticDecisionVersion = "m5c-linked-hypothetical-decision-v1"

const decisionEvidence = "HYPOTHETICAL FIXTURE ONLY: hypothetical-issuer IFRS fixture-2026 cash balance is 100000000 RUB kopecks. This is not a market report or owner account evidence."

var decisionAssumptions = []string{"HYPOTHETICAL_ASSUMED_RECONCILIATION_NOT_OWNER_LEDGER", "FIXTURE_TIMESTAMPS_SYNTHESIZED_AT_PARENT_AS_OF", "FIXTURE_SOURCE_NOT_MARKET_EVIDENCE", "SINGLE_CASH_FACT_NOT_CREDIT_RESEARCH", "MODELED_FIVE_PERCENT_STRESS_NOT_LOSS_GUARANTEE", "NO_EXECUTION_OR_APPROVAL"}

type SyntheticDecisionCase struct {
	Name           string           `json:"name"`
	Classification string           `json:"classification"`
	TradePattern   string           `json:"trade_pattern"`
	RationaleCodes []string         `json:"rationale_codes"`
	Citations      []string         `json:"citations"`
	Input          optimizer.Input  `json:"input"`
	Comparison     optimizer.Result `json:"comparison"`
	MemoPack       memo.Pack        `json:"memo_pack"`
	Memo           memo.Result      `json:"memo"`
}

// SyntheticDecision is an independent research fixture linked to a completed run.
// Its parent link is context, never evidence that the owner's accounts reconciled.
type SyntheticDecision struct {
	Version               string                  `json:"version"`
	ParentRunID           string                  `json:"parent_run_id"`
	ParentResultSHA256    string                  `json:"parent_result_sha256"`
	ParentPackageSHA256   string                  `json:"parent_package_sha256"`
	ParentConfigSHA256    string                  `json:"parent_config_sha256"`
	ParentCaptureSHA256   string                  `json:"parent_capture_sha256"`
	AsOf                  time.Time               `json:"as_of"`
	Horizon               string                  `json:"horizon"`
	Assumptions           []string                `json:"assumptions"`
	EvidenceFixtureText   string                  `json:"evidence_fixture_text"`
	EvidenceFixtureSHA256 string                  `json:"evidence_fixture_sha256"`
	Cases                 []SyntheticDecisionCase `json:"cases"`
	Synthetic             bool                    `json:"synthetic"`
	RecommendationAllowed bool                    `json:"recommendation_allowed"`
	OrdersAllowed         bool                    `json:"orders_allowed"`
	SHA256                string                  `json:"sha256"`
}

func decisionPath(statePath, runID string) string {
	return filepath.Join(bundleDir(statePath), runID+".decision.json")
}

func decisionHash(d SyntheticDecision) string {
	d.SHA256 = ""
	b, _ := json.Marshal(d)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func optimizerInputHash(in optimizer.Input) string {
	b, _ := json.Marshal(struct {
		Version string
		Input   optimizer.Input
	}{optimizer.Version, in})
	return fileHash(b)
}

func optimizerResultHash(r optimizer.Result) string {
	r.ResultSHA256 = ""
	b, _ := json.Marshal(r)
	return fileHash(b)
}

func memoPackHash(p memo.Pack) string {
	p.Hash = ""
	b, _ := json.Marshal(p)
	return fileHash(b)
}

func memoResultHash(r memo.Result) string {
	r.Hash = ""
	b, _ := json.Marshal(r)
	return fileHash(b)
}

func validateSyntheticDecision(d SyntheticDecision, a RunArchive) error {
	if d.Version != SyntheticDecisionVersion || !d.Synthetic || d.RecommendationAllowed || d.OrdersAllowed ||
		d.ParentRunID != a.Manifest.RunID || d.ParentResultSHA256 != a.Manifest.ResultSHA256 ||
		d.ParentPackageSHA256 != a.Manifest.RunPackageSHA256 || d.ParentConfigSHA256 != a.Manifest.ConfigSHA256 ||
		d.ParentCaptureSHA256 != a.Manifest.CaptureInputSHA256 || !d.AsOf.Equal(a.Manifest.AsOf) ||
		d.Horizon != a.Package.Config.DecisionHorizon || d.EvidenceFixtureText != decisionEvidence || !reflect.DeepEqual(d.Assumptions, decisionAssumptions) || len(d.Cases) != 4 {
		return errors.New("hypothetical artifact parent or fixture provenance mismatch")
	}
	for i, name := range []string{"CASH_CANDIDATE", "HELD_CARRY", "HELD_EXIT_COUNTERFACTUAL", "NO_BOND_ADVANTAGE"} {
		c := d.Cases[i]
		if c.Name != name || c.Input.CaptureRef != "hypothetical-fixture-not-owner-capture" || !c.Input.Current.AsOf.Equal(d.AsOf) ||
			!c.Input.Current.Synthetic || !c.Input.Gates.Synthetic || !c.Input.Gates.MarginDisabled || !c.Input.Gates.ShortDisabled ||
			c.Input.Current.VerifiedNAVKopecks != a.Package.Config.InitialBudgetKopecks || c.Input.Current.Horizon.Format("2006-01-02") != d.Horizon ||
			c.Input.Limits.CommissionBPS != a.Package.Config.CommissionBPS || c.Input.Limits.StressLossBPS != a.Package.Config.StressLossBudgetBPS ||
			c.Comparison.Version != optimizer.Version || !c.Comparison.Synthetic || c.Comparison.RecommendationAllowed ||
			c.Comparison.InputSHA256 != optimizerInputHash(c.Input) || c.Comparison.ResultSHA256 != optimizerResultHash(c.Comparison) ||
			c.MemoPack.Version != memo.PackVersion || c.MemoPack.Hash != memoPackHash(c.MemoPack) ||
			c.MemoPack.CaptureRunID != "hypothetical-m5c-capture" || c.MemoPack.CaptureSHA256 != d.EvidenceFixtureSHA256 ||
			c.MemoPack.ProposalSHA256 != c.Comparison.ResultSHA256 || c.Memo.PackHash != c.MemoPack.Hash ||
			c.Memo.Hash != memoResultHash(c.Memo) || c.Memo.ModelVersion != memo.MockVersion ||
			(c.Memo.Action != "WATCH" && c.Memo.Action != "ABSTAIN") || c.Memo.State != c.Memo.Action {
			return fmt.Errorf("hypothetical %s internal lineage mismatch", name)
		}
		if len(c.MemoPack.Sources) != 1 || c.MemoPack.Sources[0].SHA256 != d.EvidenceFixtureSHA256 || c.MemoPack.Sources[0].URL != "fixture://m5c/hypothetical-issuer-note" ||
			len(c.MemoPack.Facts) != 1 || c.MemoPack.Facts[0].SourceID != c.MemoPack.Sources[0].ID || c.MemoPack.Facts[0].Value != "100000000" || c.MemoPack.Facts[0].Location != "line 1" {
			return errors.New("hypothetical memo citation does not resolve to retained fixture text")
		}
		canonicalPack, err := memo.BuildPack(c.MemoPack.PackInput)
		if err != nil || canonicalPack.Hash != c.MemoPack.Hash {
			return errors.New("hypothetical memo pack failed canonical validation")
		}
		validated, err := memo.Validate(c.MemoPack, c.Memo.Draft)
		if err != nil || validated.Action != c.Memo.Action || validated.State != c.Memo.State || !reflect.DeepEqual(validated.ValidationCodes, c.Memo.ValidationCodes) || validated.ValidatorVersion != c.Memo.ValidatorVersion {
			return errors.New("hypothetical memo failed evidence validation")
		}
		classification, reasons := classifyDecision(c.Comparison, c.MemoPack, c.Memo)
		citations := []string{}
		for _, citation := range c.Memo.Draft.Citations {
			if citation.SourceID != c.MemoPack.Sources[0].ID || citation.ClaimID != c.MemoPack.Facts[0].ID || citation.URL != c.MemoPack.Sources[0].URL || citation.Location != c.MemoPack.Facts[0].Location {
				return errors.New("hypothetical memo citation mismatch")
			}
			citations = append(citations, citation.SourceID+":"+citation.ClaimID)
		}
		if c.Classification != classification || c.TradePattern != tradePattern(c.Comparison) || !reflect.DeepEqual(c.RationaleCodes, reasons) || !reflect.DeepEqual(c.Citations, citations) {
			return errors.New("hypothetical classification or rationale mismatch")
		}
	}
	return nil
}

func decisionFixture(a RunArchive) (optimizer.Input, error) {
	c := a.Package.Config
	if c.Mode != "mock" || c.IngestionBackend != "file" || c.MarketTimezone != "Europe/Moscow" || c.DecisionHorizon != "2027-12-31" || c.CommissionBPS != 4 || c.EstimatedIncomeTaxBPS != 1500 || c.StressLossBudgetBPS != 500 || c.InitialBudgetKopecks != 30000000 {
		return optimizer.Input{}, errors.New("hypothetical decision fixture does not match frozen analytical assumptions")
	}
	if a.Manifest.AsOf.UTC().Format("2006-01-02") != "2026-10-29" {
		return optimizer.Input{}, errors.New("hypothetical fixture supports only the frozen 2026-10-29 synthetic decision date")
	}
	in := optimizer.SyntheticFixture()
	in.CaptureRef = "hypothetical-fixture-not-owner-capture"
	in.PortfolioRef = "hypothetical-assumed-reconciled-fixture"
	in.CostModelRef = "hypothetical-provisional-cost-v1"
	in.Current.AsOf = a.Manifest.AsOf
	for i := range in.Instruments {
		in.Instruments[i].QuoteAsOf = a.Manifest.AsOf
		in.Instruments[i].DepthAsOf = a.Manifest.AsOf
		in.Instruments[i].Position.LiquidityAsOf = a.Manifest.AsOf
	}
	in.Deposit = &optimizer.Deposit{
		AsOf: a.Manifest.AsOf, SourceRef: "hypothetical-dated-deposit", BankRef: "hypothetical-bank",
		RateBPS: 1, Maturity: in.Current.Horizon, EarlyWithdrawalTermsRef: "hypothetical-early-withdrawal",
		OwnerBankExposureRef: "hypothetical-owner-exposure", InsuranceReviewRef: "hypothetical-insurance-review",
		AggregateTaxRef: "hypothetical-aggregate-tax", VerifiedInsuranceLimitKopecks: 50000000,
		InterestPaymentAtMaturity: true,
	}
	return in, nil
}

func decisionCaseInput(base optimizer.Input, name string) optimizer.Input {
	in := base
	in.Instruments = append([]optimizer.Instrument(nil), base.Instruments...)
	in.Current.Positions = append([]scenario.Position(nil), base.Current.Positions...)
	switch name {
	case "HELD_CARRY":
		x := &in.Instruments[0]
		x.CurrentLots, x.AvailableSellLots, x.MaxLots = 1, 1, 1
		in.Current.Positions = []scenario.Position{x.Position}
		in.Current.CashKopecks -= x.Position.CurrentValueKopecks
	case "HELD_EXIT_COUNTERFACTUAL":
		x := &in.Instruments[0]
		x.CurrentLots, x.AvailableSellLots, x.MaxLots = 1, 1, 1
		x.FuturePrincipalKopecks = 250000
		x.FutureCouponKopecks = 0
		x.FutureTaxKopecks = 0
		x.Position.FutureReceiptsKopecks = x.FuturePrincipalKopecks
		in.Current.Positions = []scenario.Position{x.Position}
		in.Current.CashKopecks -= x.Position.CurrentValueKopecks
	case "NO_BOND_ADVANTAGE":
		x := &in.Instruments[0]
		x.FutureCouponKopecks = 0
		x.FutureTaxKopecks = 0
		x.Position.FutureReceiptsKopecks = x.FuturePrincipalKopecks
	}
	return in
}

func classifyDecision(r optimizer.Result, p memo.Pack, m memo.Result) (string, []string) {
	codes := append([]string{}, r.ReasonCodes...)
	if m.State != "WATCH" || len(m.Draft.Citations) == 0 {
		return "HYPOTHETICAL_ABSTAIN_CASE", append(codes, "MEMO_EVIDENCE_NOT_VERIFIED")
	}
	unpriced := false
	for _, a := range r.Alternatives {
		if !a.Priced {
			unpriced = true
			codes = append(codes, "COMPARATOR_UNPRICED_"+a.Kind)
		}
	}
	if len(p.DossierGaps) > 0 || p.CoverageState != "COMPLETE" {
		codes = append(codes, "CREDIT_RESEARCH_INSUFFICIENT")
		if unpriced {
			return "HYPOTHETICAL_ABSTAIN_EVIDENCE_AND_COMPARATOR_GAP", codes
		}
		return "HYPOTHETICAL_ABSTAIN_EVIDENCE_GAP", codes
	}
	if unpriced {
		return "HYPOTHETICAL_ABSTAIN_COMPARATOR_GAP", codes
	}
	return "HYPOTHETICAL_ABSTAIN_CASE", append(codes, "NO_VALIDATED_DECISION_CONTRACT")
}

func tradePattern(r optimizer.Result) string {
	if len(r.Proposed.Trades) == 0 {
		if r.Current.Lots["hypothetical-corporate"] > 0 {
			return "HELD_NO_CHANGE"
		}
		return "CASH_NO_TRADE"
	}
	if len(r.Proposed.Trades) != 1 {
		return "MULTI_LEG_COUNTERFACTUAL"
	}
	return "COUNTERFACTUAL_" + string(r.Proposed.Trades[0].Side)
}

func buildSyntheticDecision(ctx context.Context, a RunArchive) (SyntheticDecision, error) {
	base, err := decisionFixture(a)
	if err != nil {
		return SyntheticDecision{}, err
	}
	textHash := fileHash([]byte(decisionEvidence))
	d := SyntheticDecision{
		Version: SyntheticDecisionVersion, ParentRunID: a.Manifest.RunID,
		ParentResultSHA256: a.Manifest.ResultSHA256, ParentPackageSHA256: a.Manifest.RunPackageSHA256,
		ParentConfigSHA256: a.Manifest.ConfigSHA256, ParentCaptureSHA256: a.Manifest.CaptureInputSHA256,
		AsOf: a.Manifest.AsOf, Horizon: a.Package.Config.DecisionHorizon,
		Assumptions:         append([]string(nil), decisionAssumptions...),
		EvidenceFixtureText: decisionEvidence, EvidenceFixtureSHA256: textHash, Synthetic: true,
		Cases: []SyntheticDecisionCase{},
	}
	for _, name := range []string{"CASH_CANDIDATE", "HELD_CARRY", "HELD_EXIT_COUNTERFACTUAL", "NO_BOND_ADVANTAGE"} {
		in := decisionCaseInput(base, name)
		comparison, err := optimizer.Evaluate(in)
		if err != nil {
			return SyntheticDecision{}, fmt.Errorf("%s optimizer: %w", name, err)
		}
		pack, err := memo.BuildPack(memo.PackInput{
			CaptureRunID: "hypothetical-m5c-capture", AsOf: a.Manifest.AsOf, IssuerRef: "hypothetical-issuer",
			InstrumentRefs: []string{"hypothetical-corporate"}, CaptureSHA256: textHash,
			ProposalSHA256: comparison.ResultSHA256, EvidenceSHA256: textHash,
			DossierVersion: "m5c-fixture-v1", ProposalVersion: optimizer.Version,
			ScreenCoverageState: "SYNTHETIC_PARTIAL", CoverageState: "SYNTHETIC_PARTIAL_EVIDENCE", ProposalState: "ABSTAIN", DossierGaps: []string{"INSUFFICIENT_CREDIT_COVERAGE"},
			Sources: []memo.Source{{ID: "hypothetical-issuer-note", URL: "fixture://m5c/hypothetical-issuer-note", SHA256: textHash, PublishedAt: a.Manifest.AsOf, EffectiveFrom: a.Manifest.AsOf, RetrievedAt: a.Manifest.AsOf, Retrievable: true, Synthetic: true}},
			Facts:   []memo.Fact{{ID: "hypothetical-cash", SourceID: "hypothetical-issuer-note", IssuerRef: "hypothetical-issuer", Kind: "FINANCIAL_CASH", Period: "fixture-2026", Value: "100000000", Unit: "RUB_KOPECKS_IFRS", Location: "line 1", PublishedAt: a.Manifest.AsOf, EffectiveFrom: a.Manifest.AsOf, RetrievedAt: a.Manifest.AsOf, Verified: true, Synthetic: true}},
		})
		if err != nil {
			return SyntheticDecision{}, err
		}
		result := memo.Generate(ctx, pack, memo.MockModel{})
		classification, codes := classifyDecision(comparison, pack, result)
		citations := []string{}
		for _, citation := range result.Draft.Citations {
			citations = append(citations, citation.SourceID+":"+citation.ClaimID)
		}
		d.Cases = append(d.Cases, SyntheticDecisionCase{Name: name, Classification: classification, TradePattern: tradePattern(comparison), RationaleCodes: codes, Citations: citations, Input: in, Comparison: comparison, MemoPack: pack, Memo: result})
	}
	d.SHA256 = decisionHash(d)
	return d, nil
}

// BuildSyntheticDecision publishes only a separate create-only hypothetical artifact.
func BuildSyntheticDecision(ctx context.Context, statePath, runID string, current config.Config) (SyntheticDecision, error) {
	a, err := LoadRun(statePath, runID)
	if err != nil {
		return SyntheticDecision{}, err
	}
	if h, err := digest(current.AnalysisSnapshot()); err != nil || h != a.Manifest.ConfigSHA256 {
		return SyntheticDecision{}, ErrConfigDrift
	}
	d, err := buildSyntheticDecision(ctx, a)
	if err != nil {
		return SyntheticDecision{}, err
	}
	if err := validateSyntheticDecision(d, a); err != nil {
		return SyntheticDecision{}, err
	}
	if existing, err := PinnedSyntheticDecision(ctx, statePath, runID); err == nil {
		if existing.SHA256 == d.SHA256 {
			return existing, nil
		}
		return SyntheticDecision{}, errors.New("hypothetical decision artifact conflicts with reproducible output")
	} else if !os.IsNotExist(err) {
		return SyntheticDecision{}, err
	}
	b, err := json.Marshal(d)
	if err != nil {
		return SyntheticDecision{}, err
	}
	path := decisionPath(statePath, runID)
	f, err := os.CreateTemp(bundleDir(statePath), ".decision-*")
	if err != nil {
		return SyntheticDecision{}, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err := f.Chmod(0600); err != nil {
		return SyntheticDecision{}, err
	}
	if _, err := f.Write(b); err != nil {
		return SyntheticDecision{}, err
	}
	if err := f.Sync(); err != nil {
		return SyntheticDecision{}, err
	}
	if err := f.Close(); err != nil {
		return SyntheticDecision{}, err
	}
	if err := os.Link(f.Name(), path); err != nil {
		if os.IsExist(err) {
			winner, readErr := PinnedSyntheticDecision(ctx, statePath, runID)
			if readErr == nil && winner.SHA256 == d.SHA256 {
				return winner, nil
			}
			if readErr != nil {
				return SyntheticDecision{}, fmt.Errorf("existing hypothetical artifact failed integrity check: %w", readErr)
			}
			return SyntheticDecision{}, errors.New("hypothetical artifact conflicts with reproducible output")
		}
		return SyntheticDecision{}, fmt.Errorf("publish hypothetical decision artifact: %w", err)
	}
	return d, nil
}

// PinnedSyntheticDecision reads archived bytes after checking parent and artifact lineage.
func PinnedSyntheticDecision(ctx context.Context, statePath, runID string) (SyntheticDecision, error) {
	if err := ctx.Err(); err != nil {
		return SyntheticDecision{}, err
	}
	a, err := LoadRun(statePath, runID)
	if err != nil {
		return SyntheticDecision{}, err
	}
	path := decisionPath(statePath, runID)
	info, err := os.Lstat(path)
	if err != nil {
		return SyntheticDecision{}, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 1<<20 {
		return SyntheticDecision{}, errors.New("hypothetical artifact unavailable or oversized")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return SyntheticDecision{}, err
	}
	var d SyntheticDecision
	if err := json.Unmarshal(b, &d); err != nil {
		return SyntheticDecision{}, err
	}
	canonical, _ := json.Marshal(d)
	if !bytes.Equal(b, canonical) || d.SHA256 != decisionHash(d) || d.EvidenceFixtureSHA256 != fileHash([]byte(d.EvidenceFixtureText)) {
		return SyntheticDecision{}, errors.New("hypothetical decision artifact checksum mismatch")
	}
	if err := validateSyntheticDecision(d, a); err != nil {
		return SyntheticDecision{}, err
	}
	return d, nil
}

// ReplaySyntheticDecision compares a version-compatible rebuild with archived bytes.
func ReplaySyntheticDecision(ctx context.Context, statePath, runID string, current config.Config) (SyntheticDecision, error) {
	d, err := PinnedSyntheticDecision(ctx, statePath, runID)
	if err != nil {
		return SyntheticDecision{}, err
	}
	a, err := LoadRun(statePath, runID)
	if err != nil {
		return SyntheticDecision{}, err
	}
	if h, err := digest(current.AnalysisSnapshot()); err != nil || h != a.Manifest.ConfigSHA256 {
		return SyntheticDecision{}, ErrConfigDrift
	}
	expected, err := buildSyntheticDecision(ctx, a)
	if err != nil {
		return SyntheticDecision{}, err
	}
	if d.SHA256 != expected.SHA256 {
		return SyntheticDecision{}, errors.New("hypothetical decision replay mismatch")
	}
	return d, nil
}
