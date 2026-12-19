---
title: "Steampipe Table: paymos_balance - Query Paymos Merchant Balances using SQL"
description: "Query available Paymos merchant double-entry ledger balances per asset across stablecoins and gold-backed XAUT."
---

# Table: paymos_balance - Query Paymos Merchant Balances using SQL

[Paymos](https://paymos.io) maintains unified double-entry merchant balances per asset (kept separately in the Paymos ledger) across **4 stablecoins** (`USDT`, `USDC`, `USD1`, `DAI`, 2 invoice decimal places) and **gold-backed `XAUT`** (6 invoice decimal places). Deposits received across any of the 13 supported mainnet deposit networks credit the same unified asset balance.

## Table Usage Guide

The `paymos_balance` table calls `GET /v1/balances` and requires a **Payout API key** (`rk_live_*` or `rk_test_*`) configured via `payout_api_key` / `payout_api_secret` or `PAYMOS_PAYOUT_API_KEY` / `PAYMOS_PAYOUT_API_SECRET`. Payment keys (`pk_*`) are rejected fail-closed.

Use `available` when exact lossless decimal precision is required for accounting reconciliation, and `available_numeric` for SQL sorting or threshold comparisons. See [Supported Currencies](https://paymos.io/docs/supported-currencies) and [Pricing](https://paymos.io/pricing).

## Examples

### List all available merchant balances

```sql+postgres
select
  currency,
  asset_type,
  available,
  invoice_decimals,
  environment
from
  paymos_balance
order by
  currency;
```

```sql+sqlite
select
  currency,
  asset_type,
  available,
  invoice_decimals,
  environment
from
  paymos_balance
order by
  currency;
```

### Total stablecoin liquidity separately from gold-backed XAUT

```sql+postgres
select
  asset_type,
  count(*) as asset_count,
  sum(available_numeric) as total_units
from
  paymos_balance
group by
  asset_type
order by
  asset_type;
```

```sql+sqlite
select
  asset_type,
  count(*) as asset_count,
  sum(available_numeric) as total_units
from
  paymos_balance
group by
  asset_type
order by
  asset_type;
```

### Check assets below a liquidity floor

```sql+postgres
select
  currency,
  available,
  environment
from
  paymos_balance
where
  asset_type = 'stablecoin'
  and available_numeric < 500.00
order by
  available_numeric asc;
```

```sql+sqlite
select
  currency,
  available,
  environment
from
  paymos_balance
where
  asset_type = 'stablecoin'
  and available_numeric < 500.00
order by
  available_numeric asc;
```
