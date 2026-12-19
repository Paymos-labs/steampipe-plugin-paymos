package paymos

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	paymosapi "github.com/Paymos-labs/steampipe-plugin-paymos/internal/paymos"
	"github.com/hashicorp/go-hclog"
	"github.com/turbot/steampipe-plugin-sdk/v6/plugin"
	"github.com/turbot/steampipe-plugin-sdk/v6/plugin/context_key"
	"github.com/turbot/steampipe-plugin-sdk/v6/plugin/transform"
)

var (
	testOptsMu        sync.RWMutex
	testClientOptions []paymosapi.ClientOption
	testOptsGen       atomic.Uint64

	clientBuildLocksMu sync.Mutex
	clientBuildLocks   = make(map[string]*sync.Mutex)

	queryLocksMu sync.Mutex
	queryLocks   = make(map[*plugin.QueryContext]*refCountedMutex)
)

type refCountedMutex struct {
	mu   sync.Mutex
	refs int
}

// lockQueryExecution serializes SDK v5 doListForQualValues fan-out goroutines that share
// the same QueryContext/queryStatus pointer, keeping d.RowsRemaining(ctx) and d.StreamListItem
// race-free and ensuring shared SQL LIMIT halts subsequent IN(...) branches before HTTP calls.
func lockQueryExecution(d *plugin.QueryData) func() {
	if d == nil || d.QueryContext == nil {
		return func() {}
	}
	key := d.QueryContext
	queryLocksMu.Lock()
	entry, ok := queryLocks[key]
	if !ok {
		entry = &refCountedMutex{}
		queryLocks[key] = entry
	}
	entry.refs++
	queryLocksMu.Unlock()

	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		queryLocksMu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(queryLocks, key)
		}
		queryLocksMu.Unlock()
	}
}

// setTestClientOptions is used exclusively by unit tests in package paymos to direct
// HTTP requests to a local httptest.NewTLSServer without weakening production base_url validation.
func setTestClientOptions(opts ...paymosapi.ClientOption) func() {
	testOptsMu.Lock()
	prev := testClientOptions
	copied := make([]paymosapi.ClientOption, len(opts))
	copy(copied, opts)
	testClientOptions = copied
	testOptsGen.Add(1)
	testOptsMu.Unlock()
	return func() {
		testOptsMu.Lock()
		testClientOptions = prev
		testOptsGen.Add(1)
		testOptsMu.Unlock()
	}
}

func appendTestClientOptions(opts []paymosapi.ClientOption) []paymosapi.ClientOption {
	testOptsMu.RLock()
	extra := testClientOptions
	testOptsMu.RUnlock()
	if len(extra) == 0 {
		return opts
	}
	out := make([]paymosapi.ClientOption, 0, len(opts)+len(extra))
	out = append(out, opts...)
	out = append(out, extra...)
	return out
}

func lockForClientKey(key string) *sync.Mutex {
	clientBuildLocksMu.Lock()
	defer clientBuildLocksMu.Unlock()
	mu, ok := clientBuildLocks[key]
	if !ok {
		// Prevent unbounded map growth across dynamic credential rotations.
		if len(clientBuildLocks) > 256 {
			clientBuildLocks = make(map[string]*sync.Mutex)
		}
		mu = &sync.Mutex{}
		clientBuildLocks[key] = mu
	}
	return mu
}

// clientCacheKey derives a non-secret SHA-256 fingerprint for ConnectionCache so config
// updates or env var changes never serve a stale client and raw secrets never enter cache keys.
func clientCacheKey(role string, resolved resolvedConfig, apiKey, apiSecret string) string {
	h := sha256.New()
	writeField := func(v string) {
		_, _ = h.Write([]byte(strconv.Itoa(len(v))))
		_, _ = h.Write([]byte{':'})
		_, _ = h.Write([]byte(v))
		_, _ = h.Write([]byte{'|'})
	}
	writeField(role)
	writeField(resolved.baseURL)
	writeField(resolved.timeout.String())
	writeField(strconv.Itoa(resolved.maxPages))
	writeField(strconv.FormatUint(testOptsGen.Load(), 10))
	writeField(apiKey)
	writeField(apiSecret)
	return "paymos_client_" + role + "_" + hex.EncodeToString(h.Sum(nil))
}

func getOrBuildClient(
	ctx context.Context,
	d *plugin.QueryData,
	cacheKey string,
	build func() (*paymosapi.Client, error),
) (*paymosapi.Client, error) {
	if d.ConnectionCache != nil {
		if cached, ok := d.ConnectionCache.Get(ctx, cacheKey); ok {
			if client, ok := cached.(*paymosapi.Client); ok && client != nil {
				return client, nil
			}
		}
	}

	mu := lockForClientKey(cacheKey)
	mu.Lock()
	defer mu.Unlock()

	if d.ConnectionCache != nil {
		if cached, ok := d.ConnectionCache.Get(ctx, cacheKey); ok {
			if client, ok := cached.(*paymosapi.Client); ok && client != nil {
				return client, nil
			}
		}
	}

	client, err := build()
	if err != nil {
		return nil, sanitizeError(err)
	}
	if d.ConnectionCache != nil {
		if err := d.ConnectionCache.Set(ctx, cacheKey, client); err != nil {
			logError(ctx, "paymos.connectionCache", "set_error", err)
		}
	}
	return client, nil
}

func getUnauthenticatedClient(ctx context.Context, d *plugin.QueryData) (*paymosapi.Client, error) {
	resolved, err := resolveConfig(GetConfig(d.Connection))
	if err != nil {
		return nil, sanitizeError(err)
	}
	cacheKey := clientCacheKey("public", resolved, "", "")
	return getOrBuildClient(ctx, d, cacheKey, func() (*paymosapi.Client, error) {
		opts := appendTestClientOptions([]paymosapi.ClientOption{
			paymosapi.WithBaseURL(resolved.baseURL),
			paymosapi.WithTimeout(resolved.timeout),
		})
		return paymosapi.NewUnauthenticatedClient(opts...)
	})
}

func getPaymentClient(ctx context.Context, d *plugin.QueryData) (*paymosapi.Client, int, error) {
	resolved, err := resolveConfig(GetConfig(d.Connection))
	if err != nil {
		return nil, 0, sanitizeError(err)
	}
	apiKey, apiSecret, err := resolved.paymentCredentials()
	if err != nil {
		return nil, 0, sanitizeError(err)
	}
	cacheKey := clientCacheKey("payment", resolved, apiKey, apiSecret)
	client, err := getOrBuildClient(ctx, d, cacheKey, func() (*paymosapi.Client, error) {
		opts := appendTestClientOptions([]paymosapi.ClientOption{
			paymosapi.WithBaseURL(resolved.baseURL),
			paymosapi.WithTimeout(resolved.timeout),
		})
		return paymosapi.NewClient(apiKey, apiSecret, opts...)
	})
	return client, resolved.maxPages, err
}

func getPayoutClient(ctx context.Context, d *plugin.QueryData) (*paymosapi.Client, int, error) {
	resolved, err := resolveConfig(GetConfig(d.Connection))
	if err != nil {
		return nil, 0, sanitizeError(err)
	}
	apiKey, apiSecret, err := resolved.payoutCredentials()
	if err != nil {
		return nil, 0, sanitizeError(err)
	}
	cacheKey := clientCacheKey("payout", resolved, apiKey, apiSecret)
	client, err := getOrBuildClient(ctx, d, cacheKey, func() (*paymosapi.Client, error) {
		opts := appendTestClientOptions([]paymosapi.ClientOption{
			paymosapi.WithBaseURL(resolved.baseURL),
			paymosapi.WithTimeout(resolved.timeout),
		})
		return paymosapi.NewClient(apiKey, apiSecret, opts...)
	})
	return client, resolved.maxPages, err
}

// isNotFoundError returns true for Paymos HTTP 404 responses and HTTP 400 field_invalid_format
// on a primary ID so Get queries return 0 rows cleanly instead of failing.
func isNotFoundError(_ context.Context, _ *plugin.QueryData, _ *plugin.HydrateData, err error) bool {
	return paymosapi.IsNotFoundError(err) || paymosapi.IsInvalidPrimaryIDError(err, "invoice_id", "withdrawal_id", "payment_channel_id", "id")
}

// sanitizeError ensures no raw API keys, secrets, or control sequences ever escape into SQL errors.
func sanitizeError(err error) error {
	if err == nil {
		return nil
	}
	var apiErr *paymosapi.APIError
	if errors.As(err, &apiErr) {
		// APIError fields are already scrubbed through RedactSecrets + ScrubTerminalText.
		return apiErr
	}
	if errors.Is(err, paymosapi.ErrMaxPagesExceeded) {
		return err
	}
	clean := paymosapi.ScrubTerminalText(paymosapi.RedactSecrets(err.Error()))
	if clean == "" {
		return errors.New("Paymos plugin error")
	}
	return errors.New(clean)
}

func logError(ctx context.Context, name string, key string, err error) {
	if err == nil || ctx == nil {
		return
	}
	if logger, ok := ctx.Value(context_key.Logger).(hclog.Logger); ok && logger != nil {
		logger.Error(name, key, paymosapi.ScrubTerminalText(paymosapi.RedactSecrets(err.Error())))
	}
}

// unixSecondsToTime converts an int64 or *int64 Unix epoch seconds field into a UTC time.Time.
func unixSecondsToTime(_ context.Context, d *transform.TransformData) (interface{}, error) {
	if d == nil || d.Value == nil {
		return nil, nil
	}
	switch v := d.Value.(type) {
	case int64:
		if v <= 0 {
			return nil, nil
		}
		return time.Unix(v, 0).UTC(), nil
	case *int64:
		if v == nil || *v <= 0 {
			return nil, nil
		}
		return time.Unix(*v, 0).UTC(), nil
	default:
		return nil, nil
	}
}

// decimalStringToFloat converts a decimal string (e.g. "1250.50") to float64 for SQL aggregations.
func decimalStringToFloat(_ context.Context, d *transform.TransformData) (interface{}, error) {
	if d == nil || d.Value == nil {
		return nil, nil
	}
	var raw string
	switch v := d.Value.(type) {
	case string:
		raw = strings.TrimSpace(v)
	case *string:
		if v != nil {
			raw = strings.TrimSpace(*v)
		}
	}
	if raw == "" {
		return nil, nil
	}
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return nil, nil
	}
	return f, nil
}

// hasRowsRemaining checks Steampipe's shared query-wide RowsRemaining(ctx) counter so LIMIT 0
// and concurrent IN (...) fan-outs stop cleanly across goroutines.
func hasRowsRemaining(ctx context.Context, d *plugin.QueryData) bool {
	if ctx.Err() != nil {
		return false
	}
	if d == nil {
		return true
	}
	return d.RowsRemaining(ctx) > 0
}

// pageLimit returns the requested API page size (1..100), capped by Steampipe's shared
// d.RowsRemaining(ctx). Returns 0 when no rows remain (e.g. LIMIT 0 or satisfied LIMIT).
func pageLimit(ctx context.Context, d *plugin.QueryData) int {
	if ctx.Err() != nil {
		return 0
	}
	limit := paymosapi.MaxListLimit
	if d != nil {
		rem := d.RowsRemaining(ctx)
		if rem <= 0 {
			return 0
		}
		if rem < int64(limit) {
			limit = int(rem)
		}
	}
	return limit
}

// extractIntersectedStringQuals parses all "=" qualifiers on column without trimming whitespace.
// Values inside one Qual's ListValue are OR'd (SQL IN), while multiple Qual entries on the same
// column are AND-intersected. Returns empty=true when the predicate is unsatisfiable.
func extractIntersectedStringQuals(d *plugin.QueryData, column string) (values []string, present bool, empty bool) {
	if d == nil {
		return nil, false, false
	}
	var intersection map[string]struct{}

	if qualList, ok := d.Quals[column]; ok && qualList != nil {
		for _, q := range qualList.Quals {
			if q == nil || q.Value == nil || q.Operator != "=" {
				continue
			}
			present = true
			cur := make(map[string]struct{})
			if lv := q.Value.GetListValue(); lv != nil {
				for _, item := range lv.Values {
					if item != nil {
						cur[item.GetStringValue()] = struct{}{}
					}
				}
			} else {
				cur[q.Value.GetStringValue()] = struct{}{}
			}
			if len(cur) == 0 {
				return nil, true, true
			}
			if intersection == nil {
				intersection = cur
			} else {
				for k := range intersection {
					if _, keep := cur[k]; !keep {
						delete(intersection, k)
					}
				}
				if len(intersection) == 0 {
					return nil, true, true
				}
			}
		}
	}

	if !present {
		if q := d.EqualsQuals[column]; q != nil {
			present = true
			intersection = map[string]struct{}{q.GetStringValue(): {}}
		}
	}

	if !present {
		return nil, false, false
	}
	if len(intersection) == 0 {
		return nil, true, true
	}

	out := make([]string, 0, len(intersection))
	for k := range intersection {
		out = append(out, k)
	}
	sort.Strings(out)
	return out, true, false
}

// extractExactStringQual extracts a scalar "=" string qualifier without trimming whitespace.
// Contradictory AND quals (e.g. col = 'a' AND col = 'b') or an exact "" value return empty=true
// so the caller short-circuits to 0 rows instead of falling back to an unfiltered full scan.
func extractExactStringQual(d *plugin.QueryData, column string) (value string, present bool, empty bool) {
	vals, hasQual, isEmpty := extractIntersectedStringQuals(d, column)
	if !hasQual {
		return "", false, false
	}
	if isEmpty || len(vals) == 0 {
		return "", true, true
	}
	if len(vals) == 1 {
		if vals[0] == "" {
			return "", true, true
		}
		return vals[0], true, false
	}
	// Multiple values remain from an IN (...) list on a scalar filter column.
	// If every candidate is empty, the predicate is impossible; otherwise let Postgres post-filter.
	for _, v := range vals {
		if v != "" {
			return "", false, false
		}
	}
	return "", true, true
}

// filterCanonicalStatuses intersects extracted status qualifiers with canonical Paymos values.
// If the query filtered on status and zero valid statuses remain, empty=true signals 0 rows.
func filterCanonicalStatuses(d *plugin.QueryData, isValid func(string) bool) (statuses []string, empty bool) {
	raw, present, isEmpty := extractIntersectedStringQuals(d, "status")
	if !present {
		return nil, false
	}
	if isEmpty {
		return nil, true
	}
	valid := make([]string, 0, len(raw))
	for _, s := range raw {
		if isValid(s) {
			valid = append(valid, s)
		}
	}
	if len(valid) == 0 {
		return nil, true
	}
	return valid, false
}

// extractTimeBounds translates Steampipe timestamp qualifiers on created_at ("=", ">", ">=", "<", "<=")
// into Paymos inclusive created_from and exclusive created_to bounds.
// Returns emptyRange=true when the qualifiers contradict each other (e.g. from >= to).
func extractTimeBounds(d *plugin.QueryData, column string) (from *time.Time, to *time.Time, emptyRange bool) {
	if d == nil || d.Quals == nil {
		return nil, nil, false
	}
	qualList, ok := d.Quals[column]
	if !ok || qualList == nil {
		return nil, nil, false
	}
	tightenFrom := func(candidate time.Time) {
		if from == nil || candidate.After(*from) {
			c := candidate
			from = &c
		}
	}
	tightenTo := func(candidate time.Time) {
		if to == nil || candidate.Before(*to) {
			c := candidate
			to = &c
		}
	}

	for _, q := range qualList.Quals {
		if q == nil || q.Value == nil {
			continue
		}
		tsProto := q.Value.GetTimestampValue()
		if tsProto == nil {
			continue
		}
		ts := tsProto.AsTime().UTC()
		floored := time.Unix(ts.Unix(), 0).UTC()
		switch q.Operator {
		case "=":
			// Paymos timestamps have 1-second resolution: push [floor(ts), floor(ts)+1s).
			tightenFrom(floored)
			tightenTo(floored.Add(time.Second))
		case ">=":
			tightenFrom(floored)
		case ">":
			// Paymos created_from is inclusive; keeping >= floor(ts) lets Postgres enforce strict >.
			tightenFrom(floored)
		case "<":
			candidate := floored
			if ts.Nanosecond() > 0 {
				candidate = floored.Add(time.Second)
			}
			tightenTo(candidate)
		case "<=":
			// Paymos created_to is exclusive; add 1s to include exact-second matches.
			tightenTo(floored.Add(time.Second))
		}
	}
	if from != nil && to != nil && !from.Before(*to) {
		return nil, nil, true
	}
	return from, to, false
}

// extractUnixTimeBounds converts created_at quals into Paymos Unix-second bounds clamped to
// [0, MaxPaymosUnixTimestamp]. Out-of-range impossible bounds return emptyRange=true (0 rows).
func extractUnixTimeBounds(d *plugin.QueryData, column string) (from *int64, to *int64, emptyRange bool) {
	fromTime, toTime, empty := extractTimeBounds(d, column)
	if empty {
		return nil, nil, true
	}
	if fromTime != nil {
		sec := fromTime.Unix()
		if sec > paymosapi.MaxPaymosUnixTimestamp {
			return nil, nil, true
		}
		if sec >= 0 {
			from = &sec
		}
		// sec < 0 clamps to unbounded lower bound.
	}
	if toTime != nil {
		sec := toTime.Unix()
		if sec <= 0 {
			return nil, nil, true
		}
		if sec <= paymosapi.MaxPaymosUnixTimestamp {
			to = &sec
		}
		// sec > MaxPaymosUnixTimestamp clamps to unbounded upper bound.
	}
	if from != nil && to != nil && *from >= *to {
		return nil, nil, true
	}
	return from, to, false
}

// extractRFC3339TimeBounds converts created_at quals into clamped RFC 3339 UTC bounds for GET /v1/refunds.
func extractRFC3339TimeBounds(d *plugin.QueryData, column string) (from string, to string, emptyRange bool) {
	fromSec, toSec, empty := extractUnixTimeBounds(d, column)
	if empty {
		return "", "", true
	}
	if fromSec != nil {
		from = time.Unix(*fromSec, 0).UTC().Format(time.RFC3339)
	}
	if toSec != nil {
		to = time.Unix(*toSec, 0).UTC().Format(time.RFC3339)
	}
	return from, to, false
}
