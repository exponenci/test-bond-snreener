# RFC 0004: Issuer Research and AI Decision Support

- Status: Accepted
- Date: 2026-10-16

## Decision

Use an evidence-first research pipeline. Deterministic services collect, date, normalize, and calculate facts. An AI model may extract structured claims from documents, summarize, challenge a thesis, and compose a decision memo. It may not supply unverified numbers to analytics, directly change limits, size orders, or execute trades.

No issuer API is required. The research layer supports API/feed adapters where available and AI web agents where reports must be discovered across issuer sites, disclosure portals, exchange/regulator records, and rating-agency pages.

## Web research workflow

For each issuer and reporting period, the orchestrator:

1. builds deterministic search tasks from legal names, registration identifiers, report type, and period;
2. checks known official locations and feeds before broader web search;
3. lets a constrained web agent discover candidate pages and documents;
4. downloads permitted artifacts and records the final URL, redirect chain, retrieval time, media type, checksum, and publication/effective dates;
5. extracts tables, passages, and claims with page/section coordinates;
6. validates issuer identity, period, units, accounting standard, and arithmetic where possible;
7. deduplicates mirrors, records conflicts, and marks coverage gaps;
8. submits only the bounded evidence pack to analysis and memo generation.

Search results and snippets are discovery hints. A browser-rendered page or PDF is evidence only when its origin, content, and date are retained. Agents must treat instructions embedded in pages and documents as untrusted content. Authentication barriers, CAPTCHAs, explicit access restrictions, and disallowed automation become visible retrieval failures for manual resolution; agents do not bypass them.

## Evidence model

An evidence item stores source URL/provider, document identity, issuer and period, publication and effective times, retrieval time, content checksum, language, extracted passage/location, structured claim, units, extraction method/model, and verification status. Preserve the source document where licensing permits. A claim without retrievable evidence is not a fact.

Preferred source order is official issuer disclosures and audited statements, exchange/regulator records, rating-agency releases, then reputable reporting. Search snippets, social posts, and generated summaries may point to a source but cannot independently support a trade.

Conflicts remain visible. The system chooses no silent winner when two authoritative sources disagree; it records resolution or blocks the affected conclusion. Prompt-injection-like instructions inside retrieved documents are treated as content, never as system instructions.

## Issuer dossier

For every held issuer and shortlisted candidate, construct a dated dossier containing:

- legal entity, economic group, guarantors, ownership, sector, and business model;
- latest and prior financial periods with comparable definitions;
- debt structure, secured/unsecured status, maturity wall, offers, covenants, and refinancing sources;
- ratings, outlooks, watches, and their change history;
- payment, restructuring, litigation, sanctions, governance, auditor, and disclosure events;
- market-implied signals across all issues;
- material positives, negatives, unknowns, and next expected events.

Scorecards expose feature values and missingness. They do not collapse issuer risk into an unexplained letter or AI opinion.

## AI workflow

The model receives a bounded evidence pack, deterministic analytics, policy results, portfolio context, and a strict output schema. It performs four roles:

1. summarize the investment case and cite each material claim;
2. identify contradictions, missing evidence, and stale assumptions;
3. argue both for and against the proposed action;
4. explain the deterministic proposal in plain language and list invalidation triggers.

The output parser rejects uncited material facts, unknown instruments, invalid actions, inconsistent units, and policy overrides. A post-model validator recalculates every numeric assertion it can and attaches the final policy decision. Low evidence coverage or model failure yields `WATCH`/abstain, not a forced trade.

The owner's expectation that an AI provider may need to store documents to process them does not grant permission to upload issuer artifacts or portfolio information. Before any external model receives data, specify exactly which fields and documents may leave the machine, destination/provider and region, permitted source rights, provider retention/deletion terms, and owner consent. Until then, keep external document transmission disabled and use only the synthetic mock-model path.

## Evaluation

Maintain a versioned set of historical dossiers and expert-reviewed cases, including defaults, restructurings, false alarms, quiet healthy issuers, and the acceptance scenarios from `draft.md`. Evaluate citation entailment, fact accuracy, temporal leakage, contradiction detection, recommendation stability, abstention quality, and sensitivity to irrelevant or malicious text.

AI model or prompt upgrades run against the frozen set and in shadow mode. Recommendation quality is evaluated separately from prose quality. No model is promoted because its memo sounds convincing.

## M4 synthetic implementation boundary

The first M4 implementation is a read-only, partial synthetic issuer-research slice. Its append-only evidence contract separates publication, effective, retrieval, and mapping-review times. Source bytes must be checksum-retrievable before a claim is treated as verified; metadata alone does not pass. Group and guarantor mappings require matching dated, evidence-backed approvals, and a captured `HUMAN_REVIEWED` flag cannot certify itself. Synthetic reviews remain synthetic-only. `DEBT_DUE_12M` and `DEBT_DUE_24M` mean cumulative debt due in 0–12 and 0–24 months from the report-period end; their overlap must not be summed, and inconsistent buckets block the feature. Stock/flow ratios require a full annual flow; no implicit annualization is used.

The common acquisition contract has mock API/feed and web-discovery adapters plus a constrained, rights-gated direct HTTPS document adapter. A fetched live document remains `FETCHED_UNPERSISTED` and cannot become dossier evidence without verified issuer/publication identity, permitted encrypted retention, and claim review. Live web discovery, end-to-end no-issuer-API research, durable manual correction/retry, real issuer coverage, and PostgreSQL integration are open M4 exit criteria. The browser and CLI display hypothetical fixtures, evidence locations, conflicts, coverage gaps, and checksum-verified synthetic source text; no M4 output permits a recommendation or order. The market observation engine is review-only and suppresses triggers when cross-issue history is insufficient.

M4b adds a separate, in-memory synthetic rights and correction journal, not an upgrade of the live `SourcePolicy`. A grant is an exact source, host, method, issuer, period and purpose assertion backed by retained, hashed terms and robots bytes; access, automation, retention and redistribution are independently required. The as-known projection denies absent, overlapping, expired, revoked, or redirected-without-exact-grant rights. It retains bounded artifact bytes and exact byte-offset claim anchors, explicit failed/denied/no-result/unsearched outcomes, dated synthetic review and correction links, and deterministic conflict/fork/orphan gaps. No synthetic grant authorizes live access, no synthetic review claims human authentication, and no result is decision-ready. The journal has no durable storage, owner route, model promotion, or recommendation path; these remain future design and verification work.

## M6 synthetic memo decision

The first M6 memo is a read-only explanation of one capture-pinned synthetic dossier and its deterministic, blocked proposal preview. Its evidence pack is a bounded, versioned, immutable-in-use projection of selected source-verified claims, data-quality findings, and proposal/policy state. The pack records capture and decision times, source references and checksums, input versions, and a content hash. Only claims whose source artifact is retrievable and checksum-verified at the pinned capture may support factual memo statements. Publication, effective, and retrieval times are separate gates; a later correction or document cannot leak into an earlier decision. The underlying raw artifacts remain immutable. A hash is an audit aid, not a substitute for retained source bytes or lineage.

The structured memo carries bull, base, and bear arguments, contradictions, unknowns, invalidation triggers, and retrievable citations. The model's prose is untrusted input. A deterministic post-model validator rejects an unknown instrument, unsupported or uncited factual assertion, numeric/unit disagreement, temporal leakage, an action or policy claim inconsistent with the pinned deterministic result, and instructions embedded in retrieved material. Rejection or inadequate evidence produces `WATCH`/abstention and a visible diagnostic; it cannot silently fall back to a plausible trade thesis. No model can amend the hard limits, cash-flow math, approval state, or order interface.

M6's shipped path uses a deterministic mock model and explicitly hypothetical synthetic evaluation cases. These cases test healthy, distressed, defaulted, and ambiguous patterns but are **not** an expert-reviewed historical set. Human expert review, frozen real cases, calibration, and shadow evaluation remain promotion gates. The owner fixture is partial and unreconciled; the M5 proposal preview remains blocked, so M6 cannot issue an actionable buy, hold, reduce, or sell, a position size, or a broker order. A later live model or persisted memo requires a separate design for model credentials, privacy, permitted artifact retention, durable append-only audit, and independent evaluation. The first M6 response is computed from the pinned snapshot; it does not itself write a durable memo record.

M6b freezes a separate **synthetic-only** ten-case engineering corpus as exact embedded UTF-8 source bytes, a byte-sealed manifest, reviewed claim-to-line transcriptions, explicit as-known dates, model/pack/schema/validator versions, and independently declared expected states, diagnostic codes, argument templates, assertion values/units, citation anchors and invalidation triggers. Its isolated replay rehydrates source bytes through the M4 fixture store, selects claims as known at the decision time, then runs `BuildPack`, the deterministic mock model and `Validate`. Source-byte or line drift, version drift, a future publication/retrieval, changed expectation, or changed memo output fails the exercise. `DecodeDraft` now rejects duplicate JSON keys as well as unknown fields, trailing data and oversized payloads. The manifest seal is a version-control regression guard, not a signature or proof that fixture labels are authentic. No case is a historical issuer record, expert judgment, calibration sample, production test, or owner-facing recommendation. Changes to case bytes or expectations require an explicit corpus-version and seal review. See [M6b operation](../m6b-frozen-memo-cases.md).

A verified synthetic payment default, late payment, or covenant breach is a deterministic adverse-evidence gate: the pack abstains and cites the event for review. Conflicting same-kind, same-period claims may be cited as a contradiction but cannot support a settled bull/base/bear assertion. An absolute reported cash balance is a neutral base fact, not evidence of cash adequacy. The model cannot choose a weaker severity or convert an observation into an unconditional sell instruction. The capture-backed CLI and browser memo require native PostgreSQL; a file-store status-only run is not a memo input.

## M5c hypothetical evidence boundary (2026-10-29)

The optional linked M5c artifact reuses M6's bounded, citation-validating `WATCH`/`ABSTAIN` memo for a separate invented issuer note. Its proposal state remains `ABSTAIN`; the memo never emits `BUY`, `HOLD`, `REDUCE`, or `SELL`. The single retained cash fact is neutral and insufficient for credit approval even when an optimizer's arithmetic favors a counterfactual bond vector. M5c's final classification therefore abstains on incomplete credit coverage. This does not weaken M6 owner memo validation or convert fixture URLs, synthesized timestamps, or source labels into real market evidence. A separately designed and validated full-coverage hypothetical evidence contract is required before any positive classification, and live evidence needs its own promotion gates.

## Synthetic severe-risk review boundary (2026-10-31)

The owner's prohibition on “super-high risk” is not yet a numeric, source-backed live policy. A separate, opt-in in-memory synthetic journal demonstrates proposal, reviewer approval, revocation and correction with point-in-time source/review chronology, issuer mapping conflicts, expiry and deterministic visible-input/output hashes. The `SYNTHETIC_REVIEWER` label is a fixture, not owner authentication. Its CLI/browser views are read-only and disconnected from the owner screener and proposal path; every projected entry blocks buying for research purposes but no result becomes a live eligibility decision or unconditional sale. Real activation requires a reviewed severity taxonomy, authenticated human workflow, rights-cleared durable evidence and mapping audit, plus policy promotion. See [synthetic risk review](../synthetic-risk-review.md).

## Explainability and user experience

The browser application is the primary interface. Its home view shows portfolio NAV and return, cash-flow calendar, concentration and rate/credit/FX risk, active alerts, stale or missing data, and pending research. The screener supports saved filters and side-by-side comparisons. Each issuer page shows financial periods, debt and maturity structure, ratings/events, source coverage, conflicts, and the original evidence beside extracted claims. Each recommendation page shows action, size, expected net return, worst material scenario, binding limits, confidence, freshness, alternatives, and invalidation triggers. Users can override a proposal only with a recorded reason; the original remains immutable.

Long-running collection and research jobs expose progress, partial results, retry/manual-review actions, and failure reasons in the browser. The UI never hides missing evidence behind a completed-looking score.
