---
title: "Steampipe Table: paymos_refund - Query Paymos Invoice Refunds using SQL"
description: "Query Paymos server-calculated full and overpayment invoice refunds using SQL."
---

# Table: paymos_refund - Query Paymos Invoice Refunds using SQL

[Paymos](https://paymos.io) invoice refunds are server-calculated (`full` or `overpayment` mode) and returned to the first recorded sender address (`first_sender`) of the refunded invoice. Refund identifiers share the `withdrawal_id` (`wdr_*`) namespace, while remaining strictly separated from ordinary merchant withdrawals.

## Table Usage Guide

The `paymos_refund` table queries `GET /v1/refunds` (cursor pagination) and `GET /v1/refunds/{id}` (single-row lookup by `withdrawal_id`). It requires a **Payment API key** (`pk_live_*` or `pk_test_*`) configured via `api_key` / `api_secret` or `PAYMOS_API_KEY` / `PAYMOS_API_SECRET`.

Filters on `invoice_id`, `status`, and `created_at` (encoded as RFC 3339 UTC timestamps for `created_from` and `created_to`) are pushed down directly to the Paymos API. See the [Paymos API Overview](https://paymos.io/docs/overview) and [Webhooks](https://paymos.io/docs/webhooks).

## Examples

### List recent refunds

```sql+postgres
select
  withdrawal_id,
  invoice_id,
  mode,
  status,
  amount,
  currency,
  network,
  first_sender,
  created_at,
  completed_at
from
  paymos_refund
limit
  20;
```

```sql+sqlite
select
  withdrawal_id,
  invoice_id,
  mode,
  status,
  amount,
  currency,
  network,
  first_sender,
  created_at,
  completed_at
from
  paymos_refund
limit
  20;
```

### Find all refunds for a specific invoice

```sql+postgres
select
  withdrawal_id,
  invoice_id,
  external_order_id,
  mode,
  status,
  amount,
  currency,
  tx_hash
from
  paymos_refund
where
  invoice_id = 'inv_74BPZFhr9qy9Uz2fbRkdJX';
```

```sql+sqlite
select
  withdrawal_id,
  invoice_id,
  external_order_id,
  mode,
  status,
  amount,
  currency,
  tx_hash
from
  paymos_refund
where
  invoice_id = 'inv_74BPZFhr9qy9Uz2fbRkdJX';
```

### Audit completed overpayment refunds in a time window

```sql+postgres
select
  withdrawal_id,
  invoice_id,
  amount,
  currency,
  network,
  completed_at
from
  paymos_refund
where
  status = 'completed'
  and created_at >= current_timestamp - interval '7 days'
order by
  created_at desc;
```

```sql+sqlite
select
  withdrawal_id,
  invoice_id,
  amount,
  currency,
  network,
  completed_at
from
  paymos_refund
where
  status = 'completed'
  and created_at >= datetime('now', '-7 days')
order by
  created_at desc;
```
