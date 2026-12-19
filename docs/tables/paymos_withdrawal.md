---
title: "Steampipe Table: paymos_withdrawal - Query Paymos Withdrawals using SQL"
description: "Query Paymos merchant payouts, network fees, destination addresses, and on-chain transaction hashes using SQL."
---

# Table: paymos_withdrawal - Query Paymos Withdrawals using SQL

[Paymos](https://paymos.io) supports payouts across **11 mainnet withdrawal networks** (`TRC20`, `ERC20`, `BEP20`, `POLYGON`, `ARBITRUM`, `OPTIMISM`, `BASE`, `TON`, `AVAX`, `SOL`, `PLASMA`; `NEAR` and `SUI` are deposit-only). Paymos charges **0% Paymos withdrawal commission** — only the disclosed subsidised network fee applies.

## Table Usage Guide

The `paymos_withdrawal` table queries `GET /v1/withdrawals` (keyset cursor pagination) and `GET /v1/withdrawals/{id}` (single-row lookup by `withdrawal_id`). It requires a **Payout API key** (`rk_live_*` or `rk_test_*`) configured via `payout_api_key` / `payout_api_secret` or `PAYMOS_PAYOUT_API_KEY` / `PAYMOS_PAYOUT_API_SECRET`.

Filters on `status` (`created`, `pending_review`, `signed`, `cancelling`, `completed`, `failed`, `cancelled`), `external_order_id`, and `created_at` (`=`, `>`, `>=`, `<`, `<=`) are pushed down to the API. Because `GET /v1/withdrawals` omits `tx_hash` and `explorer_url`, those two columns are lazily hydrated via `GET /v1/withdrawals/{id}` (bounded to 8 concurrent calls) only when selected on list queries for `completed` withdrawals. See [Pricing](https://paymos.io/pricing) and [Supported Currencies](https://paymos.io/docs/supported-currencies).

## Examples

### List recent withdrawals with transaction hashes

```sql+postgres
select
  withdrawal_id,
  external_order_id,
  status,
  amount,
  fee,
  currency,
  network,
  tx_hash,
  created_at,
  completed_at
from
  paymos_withdrawal
limit
  20;
```

```sql+sqlite
select
  withdrawal_id,
  external_order_id,
  status,
  amount,
  fee,
  currency,
  network,
  tx_hash,
  created_at,
  completed_at
from
  paymos_withdrawal
limit
  20;
```

### Find in-flight or failed withdrawals

```sql+postgres
select
  withdrawal_id,
  external_order_id,
  status,
  amount,
  currency,
  network,
  destination_address,
  created_at,
  failed_at
from
  paymos_withdrawal
where
  status in ('pending_review', 'signed', 'failed')
order by
  created_at desc;
```

```sql+sqlite
select
  withdrawal_id,
  external_order_id,
  status,
  amount,
  currency,
  network,
  destination_address,
  created_at,
  failed_at
from
  paymos_withdrawal
where
  status in ('pending_review', 'signed', 'failed')
order by
  created_at desc;
```

### Retrieve a single withdrawal by ID

```sql+postgres
select
  withdrawal_id,
  status,
  amount,
  fee,
  currency,
  network,
  destination_address,
  tx_hash,
  explorer_url
from
  paymos_withdrawal
where
  withdrawal_id = 'wdr_your_withdrawal';
```

```sql+sqlite
select
  withdrawal_id,
  status,
  amount,
  fee,
  currency,
  network,
  destination_address,
  tx_hash,
  explorer_url
from
  paymos_withdrawal
where
  withdrawal_id = 'wdr_your_withdrawal';
```
