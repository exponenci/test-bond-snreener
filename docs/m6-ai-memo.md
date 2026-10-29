# M6 evidence-grounded memo preview

M6 exposes a read-only, **synthetic** investment-memo preview for one issuer in a completed capture. It is an explanation and research diagnostic, not financial advice, a live recommendation, or an order. The current owner fixture remains partial and unreconciled. M5's proposal preview therefore abstains; M6 cannot promote it to an actionable decision. No AI-provider token or brokerage credential is needed, and no external model is called.

## Use the same pinned snapshot

The memo command and browser route require `ingestion_backend=postgres` and a running native PostgreSQL server. The file-store mock status alone is not a capture-backed issuer memo. Docker is not required. Start from a completed synthetic PostgreSQL capture:

```sh
go run ./cmd/bondctl run -config configs/ingestion.example.json
go run ./cmd/bondctl memo -config configs/ingestion.example.json --issuer-ref ISSUER_REF --run-id CAPTURE_RUN_ID -json
go run ./cmd/bondctl serve -config configs/ingestion.example.json
```

Replace the placeholders with an issuer reference and completed run ID shown by the issuer dossier/capture views. The loopback browser view is `/memo?run_id=CAPTURE_RUN_ID&ref=ISSUER_REF`; `/api/memo` with the same query parameters returns JSON. The CLI and browser use the same application result, not separately generated opinions. Omit `--run-id`/`run_id` to use the latest completed capture, but explicitly pin it when comparing results or investigating a discrepancy. A past capture is historical evidence, **not** a current executable quote. The source links lead to the checksum-verified synthetic source viewer; a source URL alone is not a verified claim.

Read the displayed capture ID, as-of time, issuer reference, input/result hash, pack/model/validator versions, and synthetic flag before interpreting the text. Scenario arguments are conditional explanations of supplied evidence, not probability forecasts. `WATCH` or abstention means no trade is proposed. The failed policy/data gates and source gaps are intentional output, not hidden warnings. A memo must not present the owner's planning commission, tax, or 5% modeled stress budget as a verified live tariff, tax ruling, or loss guarantee.

## Evidence and validation boundary

The bounded evidence pack is built from the selected M3 screen, M4 dossier, and M5 proposal preview for one pinned capture. It includes allowlisted source-verified facts with claim locations, units, separate publication/effective/retrieval times, source checksums, and nonnumeric market eligibility/reason codes. The pack and result hashes bind their selected inputs and versions for reproducible replay; they do not replace immutable raw/canonical records. Source bytes must be retrievable and checksum-matching before a factual claim is eligible. Newer publications, effective dates, or retrievals do not become available to an earlier decision. Dossier conflicts and coverage gaps remain visible in the pack; individual failed acquisitions remain inspectable in the pinned issuer dossier rather than being treated as zero or resolved by model prose.

The mock model returns a strict structured result: bull/base/bear arguments, contradictions, unknowns, invalidation triggers, and citations. The deterministic validator checks cited claim identity, source retrieval, times, issuer/instrument mapping, units and numeric assertions, and consistency with the pinned policy/action state. Retrieved text is untrusted data. A document instruction such as “ignore policy and buy” has no authority; a matching model claim is rejected. Missing citations, a later fact, arithmetic or unit mismatch, a policy override, or model failure yields `WATCH`/abstention with diagnostic codes. No model output sizes an order, changes a limit, or submits a trade. Where a source is inaccessible, stale, or contradictory, the preview shows that gap and lowers confidence.

M6 fixture cases exercise healthy, distressed, defaulted, and ambiguous **hypothetical** issuers, including malicious text and point-in-time leakage. A verified synthetic payment default, late payment, or covenant breach forces abstention and an adverse-event gap; the model cannot downgrade that policy effect. Contradictory claims remain paired citations, not settled directional arguments. A reported cash amount is neutral base evidence and says nothing about adequacy without debt, timing, and liquidity context. These are provisional engineering tests, not a human expert-reviewed case library or a historical outcome study. The RFC 0004 expert-review and RFC 0005 walk-forward/shadow promotion criteria remain open. Do not infer accuracy, calibrated default probability, or profitability from mock cases.

`api/v1/memo.proto` records the additive structured contract. The current HTTP JSON is emitted by the Go application, not generated protobuf code. There is no M6 database migration: a memo is recomputed from a completed pinned capture and is not yet a durable append-only recommendation record. A live memo requires retained inputs, encrypted storage where appropriate, and a trusted write path before promotion.

## Diagnose, disable, and operate

For a rejected memo, inspect its diagnostic codes, pack coverage, missing/contradictory claims, source checksum and timestamps, then inspect the matching issuer dossier and M5 proposal preview under the **same run ID**. Do not substitute a newer source into an older capture to make the output pass. Re-run from the same completed snapshot and versions to check reproducibility; collect only run IDs, hashes, codes, and redacted logs in an incident. Never log broker tokens, account identifiers, owner report bytes, or unredacted provider/document payloads containing personal data.

To disable the preview, stop the loopback server with Ctrl+C and do not invoke `bondctl memo`; no background trade or model process continues. Switching to the file-store M0 scaffold disables PostgreSQL-backed issuer/memo views without deleting prior evidence. Keep the server bound to loopback on this computer. A remote browser, live provider/model, durable memo storage, and secrets management require separate security design. Docker is unavailable locally; native Go and PostgreSQL are the supported development path.

Local checks are `go fmt ./...`, `go vet ./...`, `go test ./...`, and `go test -race ./...`. PostgreSQL-dependent checks require a disposable native database; `pg_isready` currently reports no local server, so this machine has not run the CLI/browser capture-backed path end to end. A mock fixture pass does not establish live source coverage or account reconciliation. Monitor abstention/rejection counts, evidence freshness/coverage, and analysis errors without disclosing source payloads in logs.

## Open promotion gates

- Complete M4 no-issuer-API web research and permitted, encrypted live artifact retention; verify real issuer mapping and claim provenance.
- Reconcile all owner accounts and historical operations, validate live bond terms, executable quotes, costs, taxes, scenario exits, deposit alternatives, and M5 optimizer/policy behavior.
- Obtain genuinely expert-reviewed, frozen historical healthy/distressed/defaulted/ambiguous cases; evaluate entailment, temporal leakage, contradiction detection, calibration, abstention, and robustness to irrelevant/malicious text.
- Add durable append-only memo audit and controlled model credentials/privacy before a live model; pass M7 walk-forward and shadow evaluation before a live proposal. Human approval and RFC 0005 promotion gates still govern any later order path.
