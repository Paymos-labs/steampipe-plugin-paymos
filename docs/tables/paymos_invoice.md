---
title: "Steampipe Table: paymos_invoice - Query Paymos Invoices using SQL"
description: "Query Paymos merchant invoices with status, project, order, and time range pushdown filters plus full payment detail hydration."
---

# Table: paymos_invoice - Query Paymos Invoices using SQL

[Paymos](https://paymos.io) invoices let merchants accept **4 stablecoins** (`USDT`, `USDC`, `USD1`, `DAI`) and **gold-backed `XAUT`** across **13 mainnet deposit networks**, priced in any of **45 ISO 4217 fiat currencies** or crypto. Each invoice progresses through 9 canonical statuses: `awaiting_client`, `awaiting_payment`, `confirming`, `underpaid_waiting`, `paid`, `paid_over`, `underpaid`, `expired`, and `cancelled`.

## Table Usage Guide

The `paymos_invoice` table calls `GET /v1/invoices` for list queries (with automatic keyset cursor pagination) and `GET /v1/invoices/{id}` for single-row lookups (`WHERE invoice_id = '...'`). It requires a **Payment API key** (`pk_live_*` or `pk_test_*`) configured via `api_key` / `api_secret` or `PAYMOS_API_KEY` / `PAYMOS_API_SECRET`.

Filters on `status`, `project_id`, `external_order_id`, and `created_at` (`=`, `>`, `>=`, `<`, `<=`) are pushed down directly to the Paymos API. Detail-only columns (`payment_url`, `updated_at`, `payment_*`, `payment`, `products`) are lazily hydrated (bounded to 8 concurrent calls) only when selected in your SQL statement. See the [Paymos API Overview](https://paymos.io/docs/overview) and [Sandbox Testing](https://paymos.io/docs/testing).

## Examples

### List the 20 most recent invoices

```sql+postgres
select
  invoice_id,
  project_id,
  external_order_id,
  status,
  amount,
  currency,
  network,
  created_at
from
  paymos_invoice
limit
  20;
```

```sql+sqlite
select
  invoice_id,
  project_id,
  external_order_id,
  status,
  amount,
  currency,
  network,
  created_at
from
  paymos_invoice
limit
  20;
```

### Filter settled and overpaid invoices for a project

```sql+postgres
select
  invoice_id,
  external_order_id,
  status,
  amount,
  currency,
  completed_at
from
  paymos_invoice
where
  project_id = 'prj_your_project'
  and status in ('paid', 'paid_over')
order by
  created_at desc;
```

```sql+sqlite
select
  invoice_id,
  external_order_id,
  status,
  amount,
  currency,
  completed_at
from
  paymos_invoice
where
  project_id = 'prj_your_project'
  and status in ('paid', 'paid_over')
order by
  created_at desc;
```

### Fetch full payment allocation and checkout URL by invoice ID

```sql+postgres
select
  invoice_id,
  status,
  payment_url,
  payment_currency,
  payment_network,
  payment_address,
  payment_expected,
  payment_paid,
  payment_fee,
  payment_net
from
  paymos_invoice
where
  invoice_id = 'inv_74BPZFhr9qy9Uz2fbRkdJX';
```

```sql+sqlite
select
  invoice_id,
  status,
  payment_url,
  payment_currency,
  payment_network,
  payment_address,
  payment_expected,
  payment_paid,
  payment_fee,
  payment_net
from
  paymos_invoice
where
  invoice_id = 'inv_74BPZFhr9qy9Uz2fbRkdJX';
```

### Audit late-paid closed invoices

```sql+postgres
select
  invoice_id,
  external_order_id,
  status,
  amount,
  currency,
  paid_late_at
from
  paymos_invoice
where
  status in ('expired', 'underpaid')
  and paid_late_at is not null
order by
  paid_late_at desc;
```

```sql+sqlite
select
  invoice_id,
  external_order_id,
  status,
  amount,
  currency,
  paid_late_at
from
  paymos_invoice
where
  status in ('expired', 'underpaid')
  and paid_late_at is not null
order by
  paid_late_at desc;
```
