# M1m sandbox-only read probe

`bondctl sandbox-probe` is a one-shot diagnostic, not analysis. It sends one HTTPS POST to the sandbox `SandboxService/GetSandboxAccounts` method with `ACCOUNT_STATUS_ALL` only after `-allow-network`. It cannot use a caller-supplied host and does not call an order, account creation, payment or account-closing method. Omitting the command disables the feature. It does not run on the daily server schedule or from the browser.

For a private local `.env` containing a literal `SANDBOX_TINVEST_TOKEN=...` assignment:

```sh
go run ./cmd/bondctl sandbox-probe -allow-network -env-file .env
```

Alternatively, provide `SANDBOX_TINVEST_TOKEN` through the process environment and omit `-env-file`. Do not put the value in a command argument, shell history, config, issue, test, or commit. If both sources are set, the command refuses ambiguity. The file must be regular, owned by the current user, no more than 16 KiB and mode 0600 or stricter; symlinks, shell syntax, duplicate assignments and group/other access are rejected. The file is parsed as literal data and never sourced. `SANDBOX_TINVEST_TOKEN` is a sandbox credential only; the production read adapter remains disabled. Rotate a token if it has been exposed.

The command writes one JSON diagnostic to stdout. `SANDBOX_READ_ONLY_OBSERVED` means the response had an `accounts` array and reports only its count. `SCHEMA_UNVERIFIED` means the array was absent/null; that is **not** zero accounts. `AUTH_UNAVAILABLE`, `RATE_LIMITED` and `HTTP_UNAVAILABLE` are sanitized remote status categories. Transport, invalid token, unsafe/malformed or oversized response errors return a generic local error. No account ID, account name, token, raw body, redirect target or raw server error is output or persisted. There are no retries, redirects, proxies or owner-state writes. The five-second deadline, 16 KiB response-header and 128 KiB success-body caps are protective bounds, not observed provider quotas.

Acceptance tests use a fake transport and mock token to assert the exact HTTPS sandbox origin, path, POST method/body, bearer redaction, disabled proxy/redirect behavior, response bounds, schema categories, parser attacks and no local state. No real token or provider request was used during implementation. The [official protocol page](https://developer.tbank.ru/invest/intro/developer/protocols/) specifies the sandbox REST origin; the [method page](https://developer.tbank.ru/invest/api/sandbox-service-get-sandbox-accounts) specifies `GetSandboxAccounts`, POST, the status enum and response field. The method page's example URL uses the production origin, so endpoint choice follows the separate sandbox protocol page.

This probe does not verify an ordinary brokerage account, token scope for the real owner, historical operations, bond inventory, investment eligibility, publication time, 0.04% actual commission, 15% actual tax treatment, or analysis quality. Sandbox accounts are virtual and the [official sandbox guide](https://developer.tbank.ru/invest/intro/developer/sandbox) documents different eligibility and portfolio behavior. `DecisionReady` remains false; live owner capture, recommendations and trades stay disabled. There is no migration or protobuf contract change.
