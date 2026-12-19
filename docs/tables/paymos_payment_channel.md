---
title: "Steampipe Table: paymos_payment_channel - Query Paymos Payment Channels using SQL"
description: "Query permanent multi-network Paymos customer deposit channels, provisioning status, and enabled network addresses using SQL."
---

# Table: paymos_payment_channel - Query Paymos Payment Channels using SQL

[Paymos](https://paymos.io) Payment Channels assign each customer (`external_id`) permanent, non-expiring deposit addresses across enabled mainnet networks for **4 stablecoins** (`USDT`, `USDC`, `USD1`, `DAI`) and **gold-backed `XAUT`**.

## Table Usage Guide

The `paymos_payment_channel` table queries `GET /v1/payment-channels` (cursor pagination) and `GET /v1/payment-channels/{id}` (single-row lookup by `id`, format `pc_*`). It requires a **Payment API key** (`pk_live_*` or `pk_test_*`) configured via `api_key` / `api_secret` or `PAYMOS_API_KEY` / `PAYMOS_API_SECRET`.

Filters on `status` (`active`, `blocked`, `provisioning`), `project_id`, and `external_id` are pushed down directly to the Paymos API. Inspect the `networks` JSON column to audit provisioned deposit addresses and live minimum deposit thresholds per token. See [Supported Currencies](https://paymos.io/docs/supported-currencies) and [Webhooks](https://paymos.io/docs/webhooks).

## Examples

### List active payment channels

```sql+postgres
select
  id,
  project_id,
  external_id,
  status,
  is_accepting_payments,
  is_fully_provisioned,
  applied_fee_percent,
  customer_fee_percent,
  created_at
from
  paymos_payment_channel
where
  status = 'active'
limit
  20;
```

```sql+sqlite
select
  id,
  project_id,
  external_id,
  status,
  is_accepting_payments,
  is_fully_provisioned,
  applied_fee_percent,
  customer_fee_percent,
  created_at
from
  paymos_payment_channel
where
  status = 'active'
limit
  20;
```

### Inspect provisioned deposit addresses per network (Postgres JSONB)

```sql+postgres
select
  c.id as channel_id,
  c.external_id,
  n ->> 'network' as network,
  n ->> 'status' as network_status,
  n ->> 'address' as deposit_address
from
  paymos_payment_channel as c,
  jsonb_array_elements(c.networks) as n
where
  c.project_id = 'prj_your_project';
```

```sql+sqlite
select
  id,
  external_id,
  status,
  networks
from
  paymos_payment_channel
where
  project_id = 'prj_your_project';
```

### Find blocked or partially provisioned channels

```sql+postgres
select
  id,
  project_id,
  external_id,
  status,
  is_accepting_payments,
  is_fully_provisioned,
  updated_at
from
  paymos_payment_channel
where
  status in ('blocked', 'provisioning')
order by
  updated_at desc;
```

```sql+sqlite
select
  id,
  project_id,
  external_id,
  status,
  is_accepting_payments,
  is_fully_provisioned,
  updated_at
from
  paymos_payment_channel
where
  status in ('blocked', 'provisioning')
order by
  updated_at desc;
```
