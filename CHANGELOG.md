# Changelog

All notable changes to `steampipe-plugin-paymos` will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [1.0.0] - 2026-12-19

### Added
- Official Steampipe Plugin SDK v5 plugin (`github.com/Paymos-labs/steampipe-plugin-paymos`) for querying the [Paymos](https://paymos.io) Merchant API via SQL.
- Six read-only SQL tables:
  - `paymos_server_time` (`GET /v1/time`, unauthenticated reachability and local clock skew audit).
  - `paymos_balance` (`GET /v1/balances`, Payout `rk_*` key, top-level JSON array with `stablecoin` vs `gold_backed` classification).
  - `paymos_invoice` (`GET /v1/invoices` & `GET /v1/invoices/{id}`, Payment `pk_*` key, cursor pagination, status/project/order/date pushdown, lazy detail hydration).
  - `paymos_withdrawal` (`GET /v1/withdrawals` & `GET /v1/withdrawals/{id}`, Payout `rk_*` key, cursor pagination, status/order/date pushdown, lazy `tx_hash`/`explorer_url` hydration for completed payouts).
  - `paymos_refund` (`GET /v1/refunds` & `GET /v1/refunds/{id}`, Payment `pk_*` key, cursor pagination, invoice/status/RFC 3339 date pushdown).
  - `paymos_payment_channel` (`GET /v1/payment-channels` & `GET /v1/payment-channels/{id}`, Payment `pk_*` key, cursor pagination, status/project/external_id pushdown, canonical `pc_*` identifiers).
- Connection configuration (`config/paymos.spc`) with atomic environment variable fallback (`PAYMOS_API_KEY`/`PAYMOS_API_SECRET`, `PAYMOS_PAYOUT_API_KEY`/`PAYMOS_PAYOUT_API_SECRET`), strict HTTPS pinning to `https://api.paymos.io` with `Proxy: nil`, bounded timeouts (`1..30s`), and fail-closed `max_pages` (`1..1000`, default `100`).
- Hardened HMAC-SHA256 signing, `X-Webhook-Signature` verifier, RFC 9457 `ProblemDetails` parsing, 2 MiB response cap, redirect refusal, repeated-cursor guard, and linear-time secret redaction verified against all 20/20 Paymos SDK conformance vectors.
- Steampipe Hub documentation (`docs/index.md` and `docs/tables/paymos_*.md`), GoReleaser multi-OS build configuration (`.goreleaser.yml`), and GitHub Actions CI (`.github/workflows/ci.yml`).
