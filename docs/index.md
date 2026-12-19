---
organization: paymos-labs
category: ["saas"]
icon_url: "https://paymos.io/favicon.svg"
og_image: "https://paymos.io/img/og/home-en.png"
brand_color: "#0F172A"
display_name: "Paymos"
short_name: "paymos"
description: "Steampipe plugin for querying Paymos merchant balances, invoices, withdrawals, refunds, payment channels, and server time using SQL."
og_description: "Query Paymos crypto payment balances, invoices, withdrawals, refunds, and payment channels with SQL. Zero-ETL, open-source Steampipe plugin."
engines: ["steampipe", "sqlite", "postgres", "export"]
---

# Paymos + Steampipe

[Paymos](https://paymos.io) is a custodial cryptocurrency payment processor with unified double-entry merchant balances per asset (kept separately in the Paymos ledger). Paymos accepts **4 stablecoins** (`USDT`, `USDC`, `USD1`, `DAI`, 2 invoice decimal places) and **gold-backed `XAUT`** (6 invoice decimal places) across **13 mainnet deposit networks** and **11 withdrawal networks** (`NEAR` and `SUI` are deposit-only), with invoicing in **45 ISO 4217 fiat currencies** or crypto. Standard incoming processing is **1.0%** (reduced down to **0.3%** on request for high-volume merchants), with **0% Paymos withdrawal commission** (disclosed subsidised network fee only), and self-serve onboarding with no KYC or KYB gating Sandbox or Production at sign-up.

[Steampipe](https://steampipe.io) is an open-source zero-ETL engine that lets you query live APIs using standard SQL.

For example, audit your merchant ledger balances and recent settled invoices directly in SQL:

```sql
select
  currency,
  asset_type,
  available,
  invoice_decimals,
  environment
from
  paymos_balance
order by
  available_numeric desc;
```

```
+----------+-------------+-----------+------------------+-------------+
| currency | asset_type  | available | invoice_decimals | environment |
+----------+-------------+-----------+------------------+-------------+
| USDT     | stablecoin  | 1250.50   | 2                | live        |
| USDC     | stablecoin  | 480.00    | 2                | live        |
| XAUT     | gold_backed | 0.250000  | 6                | live        |
+----------+-------------+-----------+------------------+-------------+
```

## Documentation

- **[Table definitions & examples →](/plugins/paymos-labs/paymos/tables)**
- **[Paymos API Overview](https://paymos.io/docs/overview)**
- **[Supported Currencies & Networks](https://paymos.io/docs/supported-currencies)**
- **[Sandbox & Testing Guide](https://paymos.io/docs/testing)**
- **[Pricing](https://paymos.io/pricing)**
- **[Error Codes (RFC 9457)](https://paymos.io/docs/errors/codes)**
- **[Webhooks & Verification](https://paymos.io/docs/webhooks/verify)**

## Tables

| Table | Endpoint | Required Key Scope | Description |
| :---- | :------- | :----------------- | :---------- |
| `paymos_server_time` | `GET /v1/time` | None (unauthenticated) | Authoritative Paymos server time and local clock skew audit. |
| `paymos_balance` | `GET /v1/balances` | Payout (`rk_live_*` / `rk_test_*`) | Available double-entry merchant ledger balances per asset. |
| `paymos_invoice` | `GET /v1/invoices`, `GET /v1/invoices/{id}` | Payment (`pk_live_*` / `pk_test_*`) | Merchant payment invoices with cursor pagination, status/project/date filters, and lazy detail hydration. |
| `paymos_withdrawal` | `GET /v1/withdrawals`, `GET /v1/withdrawals/{id}` | Payout (`rk_live_*` / `rk_test_*`) | Outgoing merchant payouts with lazy on-chain `tx_hash`/`explorer_url` hydration, network fees, and lifecycle timestamps. |
| `paymos_refund` | `GET /v1/refunds`, `GET /v1/refunds/{id}` | Payment (`pk_live_*` / `pk_test_*`) | Server-calculated `full` and `overpayment` invoice refunds. |
| `paymos_payment_channel` | `GET /v1/payment-channels`, `GET /v1/payment-channels/{id}` | Payment (`pk_live_*` / `pk_test_*`) | Permanent multi-network customer deposit channels and provisioned rail addresses. |

> **Scope note (v1.0.0):** This initial release covers the 6 core read-only Merchant API tables above. The continuous payment-channel deposit feed (`GET /v1/payment-channel-deposits`), which uses a non-terminating cursor stream rather than a finite keyset list, is outside the initial v1.0.0 table set.

## Get started

### Install

Install the Paymos plugin with Steampipe:

```bash
steampipe plugin install paymos-labs/paymos
```

### Credentials

| Item | Description |
| :--- | :---------- |
| Single API Host | Both Production (`pk_live_*` / `rk_live_*`) and Sandbox (`pk_test_*` / `rk_test_*`) use `https://api.paymos.io`. Environment selection is determined solely by the key prefix. |
| Authentication | Signed HMAC-SHA256 requests using `Authorization: HMAC-SHA256 {api_key}:{base64_sig}` and `X-Request-Timestamp: {unix_seconds}` (empty request bodies sign `""`). |
| Payment Key (`pk_*`) | Required for `paymos_invoice`, `paymos_refund`, and `paymos_payment_channel`. |
| Payout Key (`rk_*`) | Required for `paymos_balance` and `paymos_withdrawal`. |
| Unauthenticated | `paymos_server_time` requires zero credentials and can be queried immediately after installation. |

### Configuration

Installing the plugin creates `~/.steampipe/config/paymos.spc`. For production security, export credentials via environment variables rather than storing secrets in `paymos.spc`:

```bash
export PAYMOS_API_KEY="pk_test_example"
export PAYMOS_API_SECRET="sk_test_example"
export PAYMOS_PAYOUT_API_KEY="rk_test_example"
export PAYMOS_PAYOUT_API_SECRET="sk_test_example"
```

```hcl
connection "paymos" {
  plugin = "paymos-labs/paymos"

  # Optional: override environment variables directly in paymos.spc
  # (each key/secret pair is resolved atomically from either HCL or env vars)
  # api_key           = "pk_test_example"
  # api_secret        = "sk_test_example"
  # payout_api_key    = "rk_test_example"
  # payout_api_secret = "sk_test_example"

  # Strictly pinned to https://api.paymos.io
  # base_url        = "https://api.paymos.io"
  # timeout_seconds = 15
  # max_pages       = 100
}
```

#### Configuration Arguments

- `api_key` — Paymos Payment API key (`pk_live_*` or `pk_test_*`). Must be paired with `api_secret` in HCL, or omit both to use `PAYMOS_API_KEY` and `PAYMOS_API_SECRET`.
- `api_secret` — Paymos Payment API secret (`sk_live_*` or `sk_test_*`).
- `payout_api_key` — Paymos Payout API key (`rk_live_*` or `rk_test_*`). Must be paired with `payout_api_secret` in HCL, or omit both to use `PAYMOS_PAYOUT_API_KEY` and `PAYMOS_PAYOUT_API_SECRET`.
- `payout_api_secret` — Paymos Payout API secret (`sk_live_*` or `sk_test_*`).
- `base_url` — Canonical Paymos Merchant API host. Defaults to `https://api.paymos.io` and rejects non-HTTPS, whitespace-padded, or non-canonical hosts fail-closed.
- `timeout_seconds` — Bounded HTTP request timeout in seconds (`1` to `30`, default `15`).
- `max_pages` — Maximum number of keyset pages fetched per list query (`1` to `1000`, default `100`). Queries fail closed if `next_cursor` remains non-null at the cap instead of silently truncating results.
