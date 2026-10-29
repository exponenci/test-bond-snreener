# M7 native synthetic analysis and replay

M7 is a **partial, read-only synthetic milestone**. It gives one owner a native no-Docker/no-PostgreSQL/no-token path to run the M1–M6 analysis chain, but the captured accounts, bonds, issuer evidence and proposed alternatives remain hypothetical. `COMPLETE_SYNTHETIC` means every synthetic stage completed and a checksum-verified local capture bundle was stored; it does **not** mean reconciled owner NAV, complete bond coverage, validated live research, a recommendation, or permission to order.

## One call and inspection

From the repository root with native Go installed:

```sh
GOCACHE=/tmp/bond-go-cache go run ./cmd/bondctl analyze -config configs/local.example.json -json
GOCACHE=/tmp/bond-go-cache go run ./cmd/bondctl analysis-status -config configs/local.example.json -json
GOCACHE=/tmp/bond-go-cache go run ./cmd/bondctl portfolio summary -config configs/local.example.json -json
GOCACHE=/tmp/bond-go-cache go run ./cmd/bondctl screener -config configs/local.example.json -json
GOCACHE=/tmp/bond-go-cache go run ./cmd/bondctl issuers -config configs/local.example.json -json
GOCACHE=/tmp/bond-go-cache go run ./cmd/bondctl proposals -config configs/local.example.json -json
```

Use `-run-id <capture_run_id>` on inspection commands to pin the same archived capture. `bondctl memo -issuer-ref <issuer_ref> -run-id <capture_run_id> -json` shows a structured synthetic WATCH/ABSTAIN memo; obtain issuer refs from `issuers`. The `analyze` text output gives the bundle path, gaps and result hash. The subsequent commands reload archived fixture bytes and verify their checksum and normalization before use. `-json` returns the same analysis structures exposed by browser APIs. `bondctl run|status` are the separate legacy M0 source-status check, not the full pipeline.

The separate pinned-run readback opens the **frozen stage outputs**, rather than rescreening an old capture with today's configuration:

```sh
go run ./cmd/bondctl analysis-runs -config configs/local.example.json
go run ./cmd/bondctl analysis-run -config configs/local.example.json -run-id <full_analysis_run_id> -json
go run ./cmd/bondctl analysis-compare -config configs/local.example.json -left-run-id <older_run_id> -right-run-id <newer_run_id> -json
go run ./cmd/bondctl analysis-replay -config configs/local.example.json -run-id <full_analysis_run_id>
```

`analysis-run` verifies the archived manifest, capture and stage package before returning it. It includes the frozen non-secret analysis configuration, explicitly synthetic owner-report fixture identity, and stage payloads; it never treats a later configuration or report as earlier evidence. `analysis-compare` shows per-stage hash changes and configuration drift, not investment performance. `analysis-replay` recomputes deterministic stages from the frozen capture and report only when the active analysis configuration exactly matches the archived one; it fails on drift or mismatch. A missing, legacy, or tampered archive fails closed; the list also fails if any listed archive is invalid, so remove no files merely to make the list appear healthy. These commands require the native mock-file mode and do not enable recommendations or orders.

M7 v1 archives cannot be silently upgraded: `LEGACY_ARCHIVE_UNSUPPORTED` means keep the old files and binary for inspection, or configure a **new state path** for a new M7b synthetic run. Do not delete or overwrite the old archive to make the error disappear.

For an isolated disposable smoke test that writes only to a test temporary directory:

```sh
GOCACHE=/tmp/bond-go-cache go test ./cmd/bondctl -run TestNativeCLIAnalyzeThenInspectPinnedRun -v
```

`serve` runs an initial full synthetic analysis and repeats the same `workflow.Service.Run` once daily at configured market-local `daily_time`. Open `http://127.0.0.1:8080/analysis` for stage progress, failure code, current and last-complete runs; use its on-demand button for the same pipeline. `/analysis/runs` lists verified archives, `/analysis/run?run_id=...` displays a pinned manifest, and `/analysis/compare?left_run_id=...&right_run_id=...` compares frozen stage hashes. Their `/api/analysis/runs`, `/api/analysis/run`, and `/api/analysis/compare` counterparts return JSON; the run API includes the frozen stage payloads. `/api/analysis` provides machine-readable current progress; POST `/api/analysis/run` requires the configured loopback Host and matching HTTP Origin. The browser's default portfolio, screener, issuer, proposal and memo views use verified archived stages; custom screener filters and bond/source drilldowns are clearly labeled current-engine recalculations or checksum-verified fixture access, not frozen run outputs. Archives are restored on restart. The home page and `/api/status` explicitly distinguish the legacy M0 check from full-analysis status. Stop the server with Ctrl+C.

The stage sequence is capture → portfolio → screener → issuer dossiers → proposal gates → all issuer memos. One run ID/capture ID pins every stage. The manifest writes `RUNNING` and stage progress before each completion, then `COMPLETE_SYNTHETIC` only after all stages and the synthetic-only bundle are persisted. A create-only per-run `.published.json` marker is the final commit point; an interrupted archive without it remains unpublished after later cycles. A failed stage records a sanitized code and preserves or recovers the previous verified completion. A missing or tampered bundle appears as `CORRUPT_BUNDLE`/integrity failure, not an inspectable completed run. Files under `state_path.analysis-runs/` and the latest/last-complete manifests have restrictive permissions and contain only explicit fixture data; they must not be repurposed for real account payloads. Local logs carry run IDs, stage codes and hashes, not tokens or personal data.

## Pause, diagnostics and recovery

`bondctl analysis-pause -config ...` creates a local marker that prevents **new native mock-file** analysis cycles; existing read-only results remain viewable. `bondctl analysis-resume -config ...` clears it. PostgreSQL-backed M0/partial analysis does not use this marker, so these commands reject that backend. A native run already in flight is not interrupted by the marker; stop `serve` with Ctrl+C to cancel it. There is no order submission path to kill. A failed daily/on-demand run is visible at `/analysis` and in `analysis-status`; investigate the stage code and local structured logs, then correct the fixture/configuration and rerun. Never interpret an M0 `MOCK_ONLY` status as success of the full chain.

For a local restore drill, stop the server, copy the local `state_path.analysis-runs/` directory (including capture, manifest, stage-package, and per-run `.published.json` marker files) and `state_path.analysis-complete.json` to an isolated backup location, then restore into a disposable state directory with a config pointing at that state path. Run `bondctl analysis-status -json` and `bondctl analysis-run -run-id ... -json` to verify the frozen package and checksums. An archive lacking its publication marker is interrupted, not complete; a corrupted/missing bundle or package must fail closed. This is a **synthetic-only manual drill**, not encrypted production backup or retention policy; real owner data will require encrypted backups, tested restore objectives and access controls before promotion.

## Frozen hypothetical replay

```sh
GOCACHE=/tmp/bond-go-cache go run ./cmd/bondctl backtest -config configs/local.example.json -synthetic-fixture -from 2026-11-02 -to 2027-06-30 -json
```

Only this frozen hypothetical window is supported. The report is `INSUFFICIENT_EVIDENCE`, not a validated walk-forward result. It includes a full fixture universe with matured, delisted, defaulted and illiquid categories; these final lifecycle labels are for audit completeness, **not** point-in-time investable status at every decision. The replay uses dated lifecycle events for decisions. It applies publication/effective/retrieval gates; bid/ask and capacity-based fills/misses/latency/lots; provisional fees, tax, slippage and recovery; cash, duration-constrained OFZ and unchanged benchmarks; source/assumption hashes. Quote-based NAV is hypothetical immediate full liquidation at bid subject to depth/turnover. Cash yield is zero in the fixture; unsupported nonzero cash yield is blocked. Recovery is source-dated, and absent by-horizon recovery is not credited. Sparse-observation volatility, expected shortfall, downside capture, calibration and statistical uncertainty are `UNDEFINED`, not zero. The annualized mark and observed-snapshot drawdown are illustrative only.

Open gates: actual all-account reconciliation and historical operations; real point-in-time provider universe including corporate actions and identifier corrections; taxes, accrued interest and settlement calendars; partial amortization/additional tax lots; dated source rights and market capacity; frozen unseen walk-forward windows and sensitivity breadth; live shadow evaluation, drift/freshness monitoring, release rollback and encrypted restore drills. These prevent profitability or promotion claims and keep all recommendations/orders disabled. Docker support on a different machine remains untested here; native PostgreSQL integration also remains unrun.
