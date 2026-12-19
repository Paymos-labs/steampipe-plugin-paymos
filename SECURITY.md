# Security Policy

## Reporting a Vulnerability

If you discover a security vulnerability in `steampipe-plugin-paymos`, please report it privately to **security@paymos.io** rather than opening a public GitHub issue.

Please include:

- Affected plugin version or commit hash
- Steps to reproduce the issue (with all API keys, API secrets, and webhook signing secrets redacted)
- Potential security impact

We acknowledge security reports promptly and coordinate responsible disclosure.

## Security Architecture

- **Environment-first atomic credentials:** Credential pairs (`api_key`/`api_secret` and `payout_api_key`/`payout_api_secret`) are resolved atomically from a single source — either both from `paymos.spc` or both from environment variables (`PAYMOS_API_KEY`/`PAYMOS_API_SECRET`, `PAYMOS_PAYOUT_API_KEY`/`PAYMOS_PAYOUT_API_SECRET`) — without trimming leading/trailing whitespace or mixing partial HCL values with ambient environment variables.
- **Read-only SQL surface:** All six Steampipe tables perform strictly read-only `GET` queries against the Paymos Merchant API (`GET /v1/time`, `/v1/balances`, `/v1/invoices`, `/v1/withdrawals`, `/v1/refunds`, `/v1/payment-channels`).
- **Strict key-scope separation:** Payment credentials (`pk_live_*` / `pk_test_*`) and Payout credentials (`rk_live_*` / `rk_test_*`) are validated against their target endpoints before any request is signed or transmitted.
- **Host-pinned HTTPS with zero proxy hijack & redirect refusal:** Outbound requests are pinned to `https://api.paymos.io` over TLS 1.2+ with ambient HTTP(S) proxies explicitly disabled (`Proxy: nil`), never retry TLS certificate errors, reject non-canonical or whitespace-padded `base_url` overrides fail-closed, refuse all HTTP 3xx redirects so signed `Authorization` headers are never forwarded, cap response bodies at 2 MiB, and fail closed when `max_pages` is exceeded or a pagination cursor repeats.
- **Automatic secret redaction:** Every RFC 9457 `ProblemDetails` response, error message, and log entry scrubs active credentials verbatim and applies linear `O(N)` secret redaction so API keys (`pk_*`, `rk_*`), API secrets (`sk_*`), webhook secrets (`whsec_*`), widget tokens (`wgt_*`), `Authorization: HMAC-SHA256 ...` headers, and `v1=` digests are never emitted to SQL output or logs. Cache keys use SHA-256 fingerprints rather than raw credential values.

## Supported Versions

| Version | Supported |
| :--- | :--- |
| `1.x` | Yes |
