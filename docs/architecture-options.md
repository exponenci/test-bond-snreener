# Architecture Options and Tradeoffs

- Status: Proposed for owner selection
- Researched: 2026-10-16

## Constraints found in current official sources

T-Invest exposes gRPC and REST interfaces for accounts, portfolios, positions, paginated operations, instruments, bond coupons/events, market data, and orders. Limits are dynamic; the published guidance recommends staying below 50 requests per second in total, while broad instrument-list calls are limited more tightly. The connector therefore needs rate awareness, pagination, checkpoints, and `GetUserTariff`-driven limits rather than fixed concurrency.

T-Invest cannot be the backtest engine by itself. Its sandbox does not accrue coupons or calculate taxes, uses a fixed commission, and simplifies order fills and liquidity. It is useful for connector and order-state tests, not profitability evidence. Historical trading schedules are also unavailable through the documented schedule method, so calendars must be archived locally or sourced elsewhere.

MOEX ISS exposes current and historical market data, trades, order books, candles, listing history, and the exchange zero-coupon curve. The Bank of Russia publishes OFZ zero-coupon curve history from 2003. Together these are suitable benchmark and exchange-history inputs, subject to a Phase 0 check of completeness, terms, redistribution rights, and point-in-time behavior.

Official references:

- [T-Invest API overview](https://developer.tbank.ru/invest/intro/intro/)
- [T-Invest limits](https://developer.tbank.ru/invest/intro/intro/limits)
- [T-Invest instruments service](https://developer.tbank.ru/invest/api/instruments-service)
- [T-Invest operations service](https://developer.tbank.ru/invest/api/operations-service)
- [T-Invest sandbox behavior](https://developer.tbank.ru/invest/intro/developer/sandbox)
- [MOEX ISS developer manual](https://www.moex.com/files/4be999zbzp80bx2bgmwayrtyx0)
- [Bank of Russia OFZ zero-coupon curve](https://www.cbr.ru/hd_base/zcyc_params/)

## Solution 1: Local modular monolith

```text
 T-Invest       MOEX/CBR       issuer sources
     |              |               |
     +-------- scheduled collectors-+
                       |
                [ Go application ]
        +--------------+---------------+
        | ledger | analytics | research|
        | policy | optimizer | API/jobs|
        +--------------+---------------+
                       |
                  PostgreSQL
                  + raw blobs
                       |
              Browser UI + CLI
```

One Go process contains modules and background jobs; PostgreSQL stores canonical and analytical data. Raw documents may begin in PostgreSQL and move to object storage when size warrants it.

Tradeoffs:

| Advantage | Cost or limitation |
|---|---|
| Fastest route to a trustworthy personal tool | Long research jobs can compete with interactive requests unless queues and resource limits are disciplined |
| One deployment, transaction boundary, and schema | Scaling is mostly vertical at first |
| Easy local development and replay | Multi-user isolation must be deliberately added before sharing |
| Modules can later be extracted | Poor package boundaries can turn it into a tightly coupled application |

Best fit: one owner, daily/hourly screening, modest universe, a local browser interface, and manual execution. This is the recommended starting point.

## Solution 2: Monolith plus worker queue

```text
 sources ---> [collector workers] ----+
                  ^                   |
                  |                   v
 UI/API ---> [Go control plane] --> PostgreSQL
                  |                   ^
                  v                   |
              durable queue ----------+
               |      |       |
          analytics research backtest workers
```

The API/control plane and worker processes share code and PostgreSQL; a durable queue isolates collection, document parsing, AI research, and backtests.

Tradeoffs:

| Advantage | Cost or limitation |
|---|---|
| Slow and retryable work cannot block the UI | Queue operation, idempotency, leases, and dead-letter handling add complexity |
| Workers scale independently and failures are isolated | Cross-job debugging requires correlation IDs and better observability |
| Natural path to multi-user workloads | Shared database can still become a contention point |
| Same domain code as Solution 1 | Premature if only one daily portfolio run exists |

Best fit: early external users, many issuer documents, frequent refresh, or compute-heavy backtests. Adopt by extracting jobs from Solution 1 when measured latency or reliability justifies it.

## Solution 3: Event-driven services

```text
              +--> instrument service --+
 providers -->|--> market service -------|--> event log
              +--> portfolio service ----+      |
                                                  +--> analytics
                                                  +--> research
                                                  +--> optimizer
                                                  +--> execution
                                                         |
                                                     API / UI
```

Each bounded context owns storage and communicates through versioned events.

Tradeoffs:

| Advantage | Cost or limitation |
|---|---|
| Strong service ownership and independent scaling | Highest operational and development cost |
| Natural immutable event history | Event versioning, replay, ordering, and eventual consistency are hard financial-data problems |
| Failure isolation at large scale | Portfolio snapshots spanning services are harder to make internally consistent |
| Useful when teams own separate domains | Provides little benefit to one developer and delays financial validation |

Best fit: a mature product with multiple teams and demonstrated workload boundaries. It is not appropriate for the initial build.

## Data-source strategies

### A. T-Invest only

Lowest integration effort and directly matches tradability through the broker. Historical depth, sandbox realism, issuer evidence, benchmark independence, and delisted/defaulted universe coverage are likely insufficient for serious evaluation. Suitable only for a portfolio viewer prototype.

### B. T-Invest + MOEX + CBR + official issuer evidence

Adds reconciliation and point-in-time market/curve history while keeping licensing costs low. Entity matching and source conflicts become real work; issuer documents are heterogeneous. This is the recommended MVP strategy after Phase 0 validates terms and coverage.

### C. Commercial normalized data plus broker adapter

Can provide cleaner corporate actions, ratings, financials, and history. It costs money, creates vendor dependency, and redistribution rights may still block a public product. Reconsider when manual normalization becomes a bottleneck or before supporting paying users.

## Deployment strategies

1. Local Docker Compose: cheapest and keeps brokerage credentials local; uptime, backups, and remote access depend on the owner machine.
2. Single private server: always-on scheduling and simpler remote access; requires secret management, patching, backups, and hardening.
3. Managed cloud: best operational primitives and scaling; higher recurring cost and more sensitive-data/legal decisions.

Start local unless always-on alerts are an MVP requirement. Keep containers and migrations portable so deployment can change without redesigning the domain.

## Recommended decision

Choose Solution 1 with data strategy B and local deployment. Preserve module boundaries, use a database-backed job table from the beginning, and implement an immutable raw/canonical/derived data flow. Move to Solution 2 when external users, job latency, or reliability produce a measured need. Do not adopt Solution 3 before separate teams and service-level scaling needs exist.
