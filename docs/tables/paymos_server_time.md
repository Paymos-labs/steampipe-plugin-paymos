---
title: "Steampipe Table: paymos_server_time - Query Paymos Server Time and Clock Skew using SQL"
description: "Query the authoritative Paymos Merchant API server clock and audit local clock skew for HMAC-SHA256 request signing."
---

# Table: paymos_server_time - Query Paymos Server Time using SQL

[Paymos](https://paymos.io) signs authenticated Merchant API requests with `X-Request-Timestamp` Unix epoch seconds. The public `GET /v1/time` endpoint on `https://api.paymos.io` returns the authoritative server time so operators and finance teams can verify connectivity and local clock skew without configuring credentials.

## Table Usage Guide

The `paymos_server_time` table queries `GET /v1/time` without authentication headers and computes both signed (`clock_skew_seconds`) and absolute (`abs_clock_skew_seconds`) drift against the local host clock. Use it as a zero-credential health check or to catch NTP drift before HMAC-SHA256 timestamp validation fails. See the [Paymos API Overview](https://paymos.io/docs/overview) and [Error Codes](https://paymos.io/docs/errors/codes).

## Examples

### Check Paymos API reachability and clock skew

```sql+postgres
select
  server_time,
  server_timestamp,
  local_timestamp,
  clock_skew_seconds,
  abs_clock_skew_seconds,
  base_url
from
  paymos_server_time;
```

```sql+sqlite
select
  server_time,
  server_timestamp,
  local_timestamp,
  clock_skew_seconds,
  abs_clock_skew_seconds,
  base_url
from
  paymos_server_time;
```

### Alert when local clock drift exceeds 30 seconds

```sql+postgres
select
  server_timestamp,
  local_timestamp,
  clock_skew_seconds,
  case
    when abs_clock_skew_seconds > 30 then 'WARN_CLOCK_SKEW'
    else 'OK'
  end as clock_health
from
  paymos_server_time;
```

```sql+sqlite
select
  server_timestamp,
  local_timestamp,
  clock_skew_seconds,
  case
    when abs_clock_skew_seconds > 30 then 'WARN_CLOCK_SKEW'
    else 'OK'
  end as clock_health
from
  paymos_server_time;
```
