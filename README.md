# Paymos Plugin for Steampipe

Use SQL to query merchant balances, invoices, withdrawals, refunds, payment channels, and server clock skew from [Paymos](https://paymos.io) using [Steampipe](https://steampipe.io).

[Paymos](https://paymos.io) is a custodial cryptocurrency payment processor with unified double-entry merchant balances per asset (kept separately in the Paymos ledger). Paymos accepts **4 stablecoins** (`USDT`, `USDC`, `USD1`, `DAI`, 2 invoice decimal places) and **gold-backed `XAUT`** (6 invoice decimal places) across **13 mainnet deposit networks** and **11 withdrawal networks** (`NEAR` and `SUI` are deposit-only), with invoicing in **45 ISO 4217 fiat currencies** or crypto. Standard incoming processing is **1.0%** (reduced down to **0.3%** on request for high-volume merchants), with **0% Paymos withdrawal commission** (disclosed subsidised network fee only), and self-serve onboarding with no KYC or KYB gating Sandbox or Production at sign-up.

- **[Paymos API Overview →](https://paymos.io/docs/overview)**
- **[Supported Currencies & Networks →](https://paymos.io/docs/supported-currencies)**
- **[Sandbox Testing →](https://paymos.io/docs/testing)**
- **[Pricing →](https://paymos.io/pricing)**
- **[Webhooks & Verification →](https://paymos.io/docs/webhooks/verify)**
- **[Error Codes (RFC 9457) →](https://paymos.io/docs/errors/codes)**
- **[Server SDKs →](https://paymos.io/docs/server-sdks)**
- **[Merchant MCP →](https://paymos.io/docs/mcp)**

## Quick Start

Install the plugin with [Steampipe](https://steampipe.io):

```bash
steampipe plugin install paymos-labs/paymos
```

Export your scoped Paymos API credentials (recommended over storing secrets in `paymos.spc`):

```bash
# Payment key (pk_live_* or pk_test_*) for invoices, refunds, and payment channels
export PAYMOS_API_KEY="pk_test_example"
export PAYMOS_API_SECRET="sk_test_example"

# Payout key (rk_live_* or rk_test_*) for balances and withdrawals
export PAYMOS_PAYOUT_API_KEY="rk_test_example"
export PAYMOS_PAYOUT_API_SECRET="sk_test_example"
```

Run a query:

```sql
select server_timestamp, clock_skew_seconds, base_url from paymos_server_time;
select currency, asset_type, available, invoice_decimals, environment from paymos_balance;
select invoice_id, status, amount, currency, network, created_at from paymos_invoice limit 20;
```

## Tables

| Table | API Route | Key Scope | Documentation |
| :---- | :-------- | :-------- | :------------ |
| `paymos_server_time` | `GET /v1/time` | None (unauthenticated) | [docs/tables/paymos_server_time.md](docs/tables/paymos_server_time.md) |
| `paymos_balance` | `GET /v1/balances` | Payout (`rk_live_*` / `rk_test_*`) | [docs/tables/paymos_balance.md](docs/tables/paymos_balance.md) |
| `paymos_invoice` | `GET /v1/invoices`, `GET /v1/invoices/{id}` | Payment (`pk_live_*` / `pk_test_*`) | [docs/tables/paymos_invoice.md](docs/tables/paymos_invoice.md) |
| `paymos_withdrawal` | `GET /v1/withdrawals`, `GET /v1/withdrawals/{id}` | Payout (`rk_live_*` / `rk_test_*`) | [docs/tables/paymos_withdrawal.md](docs/tables/paymos_withdrawal.md) |
| `paymos_refund` | `GET /v1/refunds`, `GET /v1/refunds/{id}` | Payment (`pk_live_*` / `pk_test_*`) | [docs/tables/paymos_refund.md](docs/tables/paymos_refund.md) |
| `paymos_payment_channel` | `GET /v1/payment-channels`, `GET /v1/payment-channels/{id}` | Payment (`pk_live_*` / `pk_test_*`) | [docs/tables/paymos_payment_channel.md](docs/tables/paymos_payment_channel.md) |

> **Scope note (v1.0.0):** The initial v1.0.0 release provides read-only SQL access to the 6 core Merchant API resources above. Payment channel deposits (`GET /v1/payment-channel-deposits`), which operate as a continuous non-terminating cursor feed, are outside the initial v1.0.0 table set.

## Configuration

Copy [`config/paymos.spc`](config/paymos.spc) to `~/.steampipe/config/paymos.spc`:

```hcl
connection "paymos" {
  plugin = "paymos-labs/paymos"

  # Credentials fall back atomically to PAYMOS_API_KEY/PAYMOS_API_SECRET and
  # PAYMOS_PAYOUT_API_KEY/PAYMOS_PAYOUT_API_SECRET when omitted from HCL.
  # Both Production and Sandbox use https://api.paymos.io.
  # base_url        = "https://api.paymos.io"
  # timeout_seconds = 15
  # max_pages       = 100
}
```

## Security & Protocol Conformance

- **Single shared HTTPS host & zero proxy hijack:** Strictly pinned to `https://api.paymos.io` over TLS 1.2+ with ambient HTTP(S) proxies explicitly disabled (`Proxy: nil`), zero TLS error retries, and fail-closed refusal of non-canonical `base_url` values and HTTP 3xx redirects.
- **Canonical HMAC-SHA256 signing:** Signs `Authorization: HMAC-SHA256 {api_key}:{base64_sig}` + `X-Request-Timestamp: {unix_seconds}` with RFC 3986 sorted queries and empty-string (`""`) body hash for body-less requests. Verified against all **20/20** Paymos conformance vectors (`internal/paymos/testdata/contract.json`), including `X-Webhook-Signature` verification.
- **Strict key-scope isolation & atomic pairs:** Payment keys (`pk_*`) cannot query payout endpoints (`paymos_balance`, `paymos_withdrawal`) and Payout keys (`rk_*`) cannot query payment endpoints (`paymos_invoice`, `paymos_refund`, `paymos_payment_channel`). Each credential pair resolves atomically from a single source (HCL or environment variables).
- **Fail-closed pagination & RFC 9457 redaction:** Parses `application/problem+json` error envelopes, caps responses at 2 MiB, fails closed if `max_pages` is exceeded or a cursor repeats (never silently truncating SQL results), and scrubs active credentials, API keys, API secrets, and signatures from all errors and logs.

## Developing

Prerequisites: Go 1.26+ and [Steampipe](https://steampipe.io/downloads).

```bash
git clone https://github.com/Paymos-labs/steampipe-plugin-paymos.git
cd steampipe-plugin-paymos
make
cp config/paymos.spc ~/.steampipe/config/paymos.spc
steampipe query "select * from paymos_server_time"
```

Run checks and tests:

```bash
go vet ./...
go test -race -count=1 -v ./...
go build .
```

## Support & Legal

- Maintainer: Alex Volkov (`alex@paymos.io`) — [Paymos Labs](https://github.com/Paymos-labs)
- Support: `support@paymos.io`
- Security disclosures: [SECURITY.md](SECURITY.md) (`security@paymos.io`)
- Legal: [Terms of Service](https://paymos.io/terms) · [Privacy Policy](https://paymos.io/privacy)

## License

Licensed under the [Apache License 2.0](LICENSE).
