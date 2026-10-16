# RFC 0004: Issuer Research and AI Decision Support

- Status: Accepted
- Date: 2026-10-16

## Decision

Use an evidence-first research pipeline. Deterministic services collect, date, normalize, and calculate facts. An AI model may extract structured claims from documents, summarize, challenge a thesis, and compose a decision memo. It may not supply unverified numbers to analytics, directly change limits, size orders, or execute trades.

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

## Evaluation

Maintain a versioned set of historical dossiers and expert-reviewed cases, including defaults, restructurings, false alarms, quiet healthy issuers, and the acceptance scenarios from `draft.md`. Evaluate citation entailment, fact accuracy, temporal leakage, contradiction detection, recommendation stability, abstention quality, and sensitivity to irrelevant or malicious text.

AI model or prompt upgrades run against the frozen set and in shadow mode. Recommendation quality is evaluated separately from prose quality. No model is promoted because its memo sounds convincing.

## Explainability and user experience

The primary screen shows action, size, expected net return, worst material scenario, binding limits, confidence, and freshness. Expanding it reveals cash flows, peers, evidence, assumptions, counterargument, and model/version history. Users can override a proposal only with a recorded reason; the original remains immutable.
