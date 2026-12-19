package paymos

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	defaultMaxRetries = 2
	defaultBaseDelay  = 150 * time.Millisecond
	maxBackoffDelay   = 2 * time.Second
)

// ErrMaxPagesExceeded is returned fail-closed when a paginated Paymos list query still has
// a non-empty next_cursor after reaching the configured page ceiling.
var ErrMaxPagesExceeded = errors.New("Paymos pagination exceeded maximum page limit")

// RedirectRefusedError indicates the upstream server returned a 3xx redirect, which is
// refused fail-closed so signed HMAC Authorization headers are never forwarded across redirects.
type RedirectRefusedError struct {
	StatusCode int
}

func (e *RedirectRefusedError) Error() string {
	return fmt.Sprintf("HTTP redirect refused (status %d)", e.StatusCode)
}

// ResponseTooLargeError indicates an upstream HTTP response exceeded MaxAPIResponseBytes (2 MiB).
type ResponseTooLargeError struct {
	LimitBytes int64
}

func (e *ResponseTooLargeError) Error() string {
	return fmt.Sprintf("Paymos API response exceeded %d byte safety limit", e.LimitBytes)
}

// ClientOption customizes a Paymos Merchant API client.
type ClientOption func(*Client) error

// WithTimeout configures the bounded HTTP client timeout (1..30 seconds).
func WithTimeout(timeout time.Duration) ClientOption {
	return func(c *Client) error {
		if timeout < time.Duration(MinTimeoutSeconds)*time.Second || timeout > time.Duration(MaxTimeoutSeconds)*time.Second {
			return fmt.Errorf("timeout must be between %ds and %ds", MinTimeoutSeconds, MaxTimeoutSeconds)
		}
		c.timeout = timeout
		return nil
	}
}

// WithUserAgent sets the outbound User-Agent header (must begin with "paymos-").
func WithUserAgent(ua string) ClientOption {
	return func(c *Client) error {
		ua = strings.TrimSpace(ua)
		if ua == "" || HasControlOrC1(ua) || !strings.HasPrefix(ua, "paymos-") {
			return errors.New("user-agent must start with 'paymos-' and contain no control characters")
		}
		c.userAgent = ua
		return nil
	}
}

// WithClock overrides the clock used for X-Request-Timestamp signing, Retry-After HTTP-date parsing, and skew calculation.
func WithClock(clock func() time.Time) ClientOption {
	return func(c *Client) error {
		if clock == nil {
			return errors.New("clock function must not be nil")
		}
		c.clock = clock
		return nil
	}
}

// WithRetry configures bounded retry attempts and base backoff delay.
func WithRetry(maxRetries int, baseDelay time.Duration) ClientOption {
	return func(c *Client) error {
		if maxRetries < 0 || maxRetries > 5 || baseDelay < 0 || baseDelay > maxBackoffDelay {
			return errors.New("invalid retry configuration")
		}
		c.maxRetries = maxRetries
		c.baseDelay = baseDelay
		return nil
	}
}

// WithBaseURL validates and sets the API base URL. In production mode, only the canonical
// single host https://api.paymos.io is accepted (both Production and Sandbox share this host).
func WithBaseURL(raw string) ClientOption {
	return func(c *Client) error {
		validated, err := ValidateProductionBaseURL(raw)
		if err != nil {
			return err
		}
		c.baseURL = validated
		c.allowTestLoopback = false
		return nil
	}
}

// WithTestLoopback configures an explicit loopback test server (HTTPS via httptest.NewTLSServer
// or loopback HTTP) with optional custom transport for unit tests only.
func WithTestLoopback(raw string, transport http.RoundTripper) ClientOption {
	return func(c *Client) error {
		validated, err := validateAPIBaseURL(raw, true)
		if err != nil {
			return err
		}
		c.baseURL = validated
		c.allowTestLoopback = true
		c.customTransport = transport
		return nil
	}
}

// Client is a hardened, host-pinned Paymos Merchant API client.
type Client struct {
	apiKey            string
	apiSecret         string
	keyMeta           KeyMetadata
	authenticated     bool
	baseURL           string
	allowTestLoopback bool
	userAgent         string
	timeout           time.Duration
	maxRetries        int
	baseDelay         time.Duration
	clock             func() time.Time
	customTransport   http.RoundTripper
	httpClient        *http.Client
}

// NewClient creates an authenticated Paymos Merchant API client pinned to https://api.paymos.io.
func NewClient(apiKey, apiSecret string, opts ...ClientOption) (*Client, error) {
	meta, err := ValidateCredentials(apiKey, apiSecret)
	if err != nil {
		return nil, err
	}
	c := newBaseClient()
	c.apiKey = apiKey
	c.apiSecret = apiSecret
	c.keyMeta = meta
	c.authenticated = true
	if err := c.applyOptions(opts); err != nil {
		return nil, err
	}
	return c, nil
}

// NewUnauthenticatedClient creates a Paymos client for public endpoints such as GET /v1/time.
func NewUnauthenticatedClient(opts ...ClientOption) (*Client, error) {
	c := newBaseClient()
	if err := c.applyOptions(opts); err != nil {
		return nil, err
	}
	return c, nil
}

func newBaseClient() *Client {
	return &Client{
		baseURL:    CanonicalAPIBaseURL,
		userAgent:  DefaultUserAgent,
		timeout:    time.Duration(DefaultTimeoutSeconds) * time.Second,
		maxRetries: defaultMaxRetries,
		baseDelay:  defaultBaseDelay,
		clock:      time.Now,
	}
}

func (c *Client) applyOptions(opts []ClientOption) error {
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		if err := opt(c); err != nil {
			return err
		}
	}
	validated, err := validateAPIBaseURL(c.baseURL, c.allowTestLoopback)
	if err != nil {
		return err
	}
	c.baseURL = validated
	c.httpClient = newHardenedHTTPClient(c.timeout, c.customTransport)
	return nil
}

// BaseURL returns the normalized API base URL in use by the client.
func (c *Client) BaseURL() string {
	return c.baseURL
}

// KeyMeta returns the validated key role and environment metadata for an authenticated client.
func (c *Client) KeyMeta() KeyMetadata {
	return c.keyMeta
}

// Now returns the current time using the client's configured clock.
func (c *Client) Now() time.Time {
	return c.clock()
}

// scrubText redacts the active API secret and API key verbatim before applying
// RedactSecrets and ScrubTerminalText (defense-in-depth for opaque secrets).
func (c *Client) scrubText(s string) string {
	if s == "" {
		return ""
	}
	out := s
	if c != nil {
		if c.apiSecret != "" {
			out = strings.ReplaceAll(out, c.apiSecret, redactedPlaceholder)
		}
		if c.apiKey != "" {
			out = strings.ReplaceAll(out, c.apiKey, redactedPlaceholder)
		}
	}
	return ScrubTerminalText(RedactSecrets(out))
}

func newHardenedHTTPClient(timeout time.Duration, customTransport http.RoundTripper) *http.Client {
	var transport http.RoundTripper = customTransport
	if transport == nil {
		transport = &http.Transport{
			// Explicitly disable ambient HTTP(S)_PROXY / ALL_PROXY env vars so
			// host-pinned SSRF isolation cannot be redirected through a proxy.
			Proxy: nil,
			DialContext: (&net.Dialer{
				Timeout:   5 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          10,
			MaxIdleConnsPerHost:   4,
			IdleConnTimeout:       60 * time.Second,
			TLSHandshakeTimeout:   5 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
			TLSClientConfig: &tls.Config{
				MinVersion: tls.VersionTLS12,
			},
		}
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// ValidateProductionBaseURL validates that raw points strictly to https://api.paymos.io.
func ValidateProductionBaseURL(raw string) (string, error) {
	return validateAPIBaseURL(raw, false)
}

func validateAPIBaseURL(raw string, allowTestLoopback bool) (string, error) {
	if raw == "" {
		return "", errors.New("API base URL is required")
	}
	if HasControlOrC1(raw) {
		return "", errors.New("API base URL must not contain control characters")
	}
	if strings.TrimSpace(raw) != raw {
		return "", errors.New("API base URL must not contain leading or trailing whitespace")
	}
	trimmed := strings.TrimRight(raw, "/")
	if trimmed == "" {
		return "", errors.New("API base URL is required")
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] <= 0x20 || trimmed[i] >= 0x7F || trimmed[i] == '\\' {
			return "", errors.New("API base URL contains disallowed characters")
		}
	}

	u, err := url.Parse(trimmed)
	if err != nil {
		return "", errors.New("API base URL is malformed")
	}
	if u.User != nil {
		return "", errors.New("API base URL must not contain embedded credentials")
	}
	if u.Opaque != "" || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(trimmed, "?#") {
		return "", errors.New("API base URL must not include query strings or fragments")
	}
	if u.Path != "" && u.Path != "/" {
		return "", errors.New("API base URL must not include a path prefix")
	}

	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if host == "" {
		return "", errors.New("API base URL must include a host")
	}

	if u.Scheme == "https" && host == CanonicalAPIHost && (port == "" || port == "443") {
		return CanonicalAPIBaseURL, nil
	}

	if allowTestLoopback && (u.Scheme == "https" || u.Scheme == "http") && isStrictLoopbackHost(host) {
		if port != "" {
			if p, err := strconv.Atoi(port); err != nil || p < 1 || p > 65535 {
				return "", errors.New("loopback test URL has an invalid port")
			}
			if host == "::1" {
				return u.Scheme + "://[::1]:" + port, nil
			}
			return u.Scheme + "://" + host + ":" + port, nil
		}
		if host == "::1" {
			return u.Scheme + "://[::1]", nil
		}
		return u.Scheme + "://" + host, nil
	}

	return "", fmt.Errorf("API base URL %q is rejected: Paymos uses the single HTTPS host %s for both Production and Sandbox", trimmed, CanonicalAPIBaseURL)
}

func isStrictLoopbackHost(host string) bool {
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

// CursorGuard enforces Paymos pagination invariants: repeated-cursor rejection and
// fail-closed ErrMaxPagesExceeded instead of silent truncation.
type CursorGuard struct {
	maxPages int
	pages    int
	seen     map[string]struct{}
}

// NewCursorGuard creates a CursorGuard bounded to maxPages (defaulting to DefaultMaxPages).
func NewCursorGuard(maxPages int) *CursorGuard {
	if maxPages <= 0 {
		maxPages = DefaultMaxPages
	}
	return &CursorGuard{
		maxPages: maxPages,
		seen:     make(map[string]struct{}),
	}
}

// Next validates a returned next_cursor and reports whether pagination should continue.
// If nextCursor is still non-empty after maxPages have been fetched, it returns ErrMaxPagesExceeded
// so callers never receive silently truncated SQL results.
func (g *CursorGuard) Next(nextCursor *string) (string, bool, error) {
	g.pages++
	if nextCursor == nil || *nextCursor == "" {
		return "", false, nil
	}
	cursor := *nextCursor
	if HasControlOrC1(cursor) || len(cursor) > 512 {
		return "", false, errors.New("Paymos API returned an invalid pagination cursor")
	}
	if _, dup := g.seen[cursor]; dup {
		return "", false, errors.New("Paymos API returned the same pagination cursor twice")
	}
	if g.pages >= g.maxPages {
		return "", false, fmt.Errorf("%w: Paymos pagination exceeded the %d-page limit; narrow the query with created_at, status, or project_id filters or add LIMIT", ErrMaxPagesExceeded, g.maxPages)
	}
	g.seen[cursor] = struct{}{}
	return cursor, true, nil
}

// GetTime calls the public GET /v1/time endpoint without authentication headers.
func (c *Client) GetTime(ctx context.Context) (ServerTime, error) {
	var out ServerTime
	if err := c.doJSON(ctx, http.MethodGet, "/v1/time", "", nil, false, &out); err != nil {
		return ServerTime{}, err
	}
	if out.ServerTime <= 0 {
		return ServerTime{}, errors.New("Paymos GET /v1/time returned an invalid server_time")
	}
	return out, nil
}

// GetBalances calls GET /v1/balances (strictly requires Payout rk_live_* or rk_test_* credentials).
// Paymos returns a strict top-level JSON array of [{currency, available}] objects.
func (c *Client) GetBalances(ctx context.Context) ([]Balance, error) {
	if err := c.requireRole(KeyRolePayout, "GET /v1/balances"); err != nil {
		return nil, err
	}
	raw, err := c.doRaw(ctx, http.MethodGet, "/v1/balances", "", nil, true)
	if err != nil {
		return nil, err
	}

	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, errors.New("Paymos GET /v1/balances must return a JSON array of {currency, available} objects")
	}

	var balances []Balance
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	if err := dec.Decode(&balances); err != nil {
		return nil, fmt.Errorf("Paymos GET /v1/balances returned invalid JSON array: %s", c.scrubText(err.Error()))
	}
	if err := ensureNoTrailingJSON(dec); err != nil {
		return nil, errors.New("Paymos GET /v1/balances returned trailing data after JSON array")
	}
	if balances == nil {
		return nil, errors.New("Paymos GET /v1/balances returned null instead of a JSON array")
	}
	for i, bal := range balances {
		if strings.TrimSpace(bal.Currency) == "" || strings.TrimSpace(bal.Available) == "" {
			return nil, fmt.Errorf("Paymos GET /v1/balances item %d is missing currency or available amount", i)
		}
		if _, err := ParseDecimal(bal.Available); err != nil {
			return nil, fmt.Errorf("Paymos GET /v1/balances item %d has invalid decimal available amount", i)
		}
	}
	return balances, nil
}

// ListInvoices calls GET /v1/invoices (requires Payment pk_live_* or pk_test_* credentials).
func (c *Client) ListInvoices(ctx context.Context, opts ListInvoicesOptions) (Page[InvoiceListItem], error) {
	if err := c.requireRole(KeyRolePayment, "GET /v1/invoices"); err != nil {
		return Page[InvoiceListItem]{}, err
	}
	params := url.Values{}
	if err := addCommonLimitCursor(params, opts.Limit, opts.Cursor); err != nil {
		return Page[InvoiceListItem]{}, err
	}
	if opts.ProjectID != "" {
		if err := ValidateProjectID(opts.ProjectID); err != nil {
			return Page[InvoiceListItem]{}, err
		}
		params.Set("project_id", opts.ProjectID)
	}
	if opts.ExternalOrderID != "" {
		if HasControlOrC1(opts.ExternalOrderID) || len(opts.ExternalOrderID) > 128 {
			return Page[InvoiceListItem]{}, errors.New("external_order_id is invalid")
		}
		params.Set("external_order_id", opts.ExternalOrderID)
	}
	if err := addUnixTimeBounds(params, opts.CreatedFrom, opts.CreatedTo); err != nil {
		return Page[InvoiceListItem]{}, err
	}
	seenStatus := make(map[string]struct{}, len(opts.Statuses))
	for _, st := range opts.Statuses {
		if !IsValidInvoiceStatus(st) {
			return Page[InvoiceListItem]{}, fmt.Errorf("invalid invoice status %q", st)
		}
		if _, dup := seenStatus[st]; dup {
			continue
		}
		seenStatus[st] = struct{}{}
		params.Add("status", st)
	}

	query, err := CanonicalQuery(params)
	if err != nil {
		return Page[InvoiceListItem]{}, err
	}

	var page Page[InvoiceListItem]
	if err := c.doJSON(ctx, http.MethodGet, "/v1/invoices", query, nil, true, &page); err != nil {
		return Page[InvoiceListItem]{}, err
	}
	if page.Items == nil {
		return Page[InvoiceListItem]{}, errors.New("Paymos GET /v1/invoices returned null or missing items")
	}
	return page, nil
}

// GetInvoice calls GET /v1/invoices/{id} (requires Payment pk_live_* or pk_test_* credentials).
func (c *Client) GetInvoice(ctx context.Context, id string) (Invoice, error) {
	if err := c.requireRole(KeyRolePayment, "GET /v1/invoices/{id}"); err != nil {
		return Invoice{}, err
	}
	if err := ValidateResourceID(id, "invoice_id"); err != nil {
		return Invoice{}, err
	}
	var inv Invoice
	if err := c.doJSON(ctx, http.MethodGet, "/v1/invoices/"+id, "", nil, true, &inv); err != nil {
		return Invoice{}, err
	}
	if strings.TrimSpace(inv.InvoiceID) == "" {
		return Invoice{}, errors.New("Paymos GET /v1/invoices/{id} returned an invoice without invoice_id")
	}
	if inv.PaymentURL != "" {
		if err := ValidatePaymosCheckoutURL(inv.PaymentURL); err != nil {
			return Invoice{}, fmt.Errorf("API returned untrusted payment_url: %w", err)
		}
	}
	return inv, nil
}

// ListWithdrawals calls GET /v1/withdrawals (requires Payout rk_live_* or rk_test_* credentials).
func (c *Client) ListWithdrawals(ctx context.Context, opts ListWithdrawalsOptions) (Page[Withdrawal], error) {
	if err := c.requireRole(KeyRolePayout, "GET /v1/withdrawals"); err != nil {
		return Page[Withdrawal]{}, err
	}
	params := url.Values{}
	if err := addCommonLimitCursor(params, opts.Limit, opts.Cursor); err != nil {
		return Page[Withdrawal]{}, err
	}
	if opts.ExternalOrderID != "" {
		if HasControlOrC1(opts.ExternalOrderID) || len(opts.ExternalOrderID) > 128 {
			return Page[Withdrawal]{}, errors.New("external_order_id is invalid")
		}
		params.Set("external_order_id", opts.ExternalOrderID)
	}
	if err := addUnixTimeBounds(params, opts.CreatedFrom, opts.CreatedTo); err != nil {
		return Page[Withdrawal]{}, err
	}
	seenStatus := make(map[string]struct{}, len(opts.Statuses))
	for _, st := range opts.Statuses {
		if !IsValidWithdrawalStatus(st) {
			return Page[Withdrawal]{}, fmt.Errorf("invalid withdrawal status %q", st)
		}
		if _, dup := seenStatus[st]; dup {
			continue
		}
		seenStatus[st] = struct{}{}
		params.Add("status", st)
	}

	query, err := CanonicalQuery(params)
	if err != nil {
		return Page[Withdrawal]{}, err
	}

	var page Page[Withdrawal]
	if err := c.doJSON(ctx, http.MethodGet, "/v1/withdrawals", query, nil, true, &page); err != nil {
		return Page[Withdrawal]{}, err
	}
	if page.Items == nil {
		return Page[Withdrawal]{}, errors.New("Paymos GET /v1/withdrawals returned null or missing items")
	}
	return page, nil
}

// GetWithdrawal calls GET /v1/withdrawals/{id} (requires Payout rk_live_* or rk_test_* credentials).
func (c *Client) GetWithdrawal(ctx context.Context, id string) (Withdrawal, error) {
	if err := c.requireRole(KeyRolePayout, "GET /v1/withdrawals/{id}"); err != nil {
		return Withdrawal{}, err
	}
	if err := ValidateResourceID(id, "withdrawal_id"); err != nil {
		return Withdrawal{}, err
	}
	var w Withdrawal
	if err := c.doJSON(ctx, http.MethodGet, "/v1/withdrawals/"+id, "", nil, true, &w); err != nil {
		return Withdrawal{}, err
	}
	if strings.TrimSpace(w.WithdrawalID) == "" {
		return Withdrawal{}, errors.New("Paymos GET /v1/withdrawals/{id} returned a withdrawal without withdrawal_id")
	}
	return w, nil
}

// ListRefunds calls GET /v1/refunds (requires Payment pk_live_* or pk_test_* credentials).
// Note: created_from and created_to use RFC 3339 timestamps with timezone per Paymos API contract.
func (c *Client) ListRefunds(ctx context.Context, opts ListRefundsOptions) (Page[Refund], error) {
	if err := c.requireRole(KeyRolePayment, "GET /v1/refunds"); err != nil {
		return Page[Refund]{}, err
	}
	params := url.Values{}
	if err := addCommonLimitCursor(params, opts.Limit, opts.Cursor); err != nil {
		return Page[Refund]{}, err
	}
	if opts.InvoiceID != "" {
		if !IsValidPrefixedID(opts.InvoiceID, PrefixInvoice) {
			return Page[Refund]{}, errors.New("invoice_id must use the canonical inv_<22-char-base62> format")
		}
		params.Set("invoice_id", opts.InvoiceID)
	}
	var fromTime, toTime time.Time
	var hasFrom, hasTo bool
	if opts.CreatedFrom != "" {
		parsed, err := time.Parse(time.RFC3339, opts.CreatedFrom)
		if err != nil {
			return Page[Refund]{}, errors.New("created_from must be a valid RFC 3339 timestamp with timezone")
		}
		fromTime = parsed.UTC()
		hasFrom = true
		params.Set("created_from", fromTime.Format(time.RFC3339))
	}
	if opts.CreatedTo != "" {
		parsed, err := time.Parse(time.RFC3339, opts.CreatedTo)
		if err != nil {
			return Page[Refund]{}, errors.New("created_to must be a valid RFC 3339 timestamp with timezone")
		}
		toTime = parsed.UTC()
		hasTo = true
		params.Set("created_to", toTime.Format(time.RFC3339))
	}
	if hasFrom && hasTo && !fromTime.Before(toTime) {
		return Page[Refund]{}, errors.New("created_to must be later than created_from")
	}

	seenStatus := make(map[string]struct{}, len(opts.Statuses))
	for _, st := range opts.Statuses {
		if !IsValidWithdrawalStatus(st) {
			return Page[Refund]{}, fmt.Errorf("invalid refund status %q", st)
		}
		if _, dup := seenStatus[st]; dup {
			continue
		}
		seenStatus[st] = struct{}{}
		params.Add("status", st)
	}

	query, err := CanonicalQuery(params)
	if err != nil {
		return Page[Refund]{}, err
	}

	var page Page[Refund]
	if err := c.doJSON(ctx, http.MethodGet, "/v1/refunds", query, nil, true, &page); err != nil {
		return Page[Refund]{}, err
	}
	if page.Items == nil {
		return Page[Refund]{}, errors.New("Paymos GET /v1/refunds returned null or missing items")
	}
	return page, nil
}

// GetRefund calls GET /v1/refunds/{id} (requires Payment pk_live_* or pk_test_* credentials).
// Refund identifiers share the withdrawal_id namespace.
func (c *Client) GetRefund(ctx context.Context, id string) (Refund, error) {
	if err := c.requireRole(KeyRolePayment, "GET /v1/refunds/{id}"); err != nil {
		return Refund{}, err
	}
	if err := ValidateResourceID(id, "withdrawal_id"); err != nil {
		return Refund{}, err
	}
	var ref Refund
	if err := c.doJSON(ctx, http.MethodGet, "/v1/refunds/"+id, "", nil, true, &ref); err != nil {
		return Refund{}, err
	}
	if strings.TrimSpace(ref.WithdrawalID) == "" {
		return Refund{}, errors.New("Paymos GET /v1/refunds/{id} returned a refund without withdrawal_id")
	}
	return ref, nil
}

// ListPaymentChannels calls GET /v1/payment-channels (requires Payment pk_live_* or pk_test_* credentials).
func (c *Client) ListPaymentChannels(ctx context.Context, opts ListPaymentChannelsOptions) (Page[PaymentChannel], error) {
	if err := c.requireRole(KeyRolePayment, "GET /v1/payment-channels"); err != nil {
		return Page[PaymentChannel]{}, err
	}
	params := url.Values{}
	if err := addCommonLimitCursor(params, opts.Limit, opts.Cursor); err != nil {
		return Page[PaymentChannel]{}, err
	}
	if opts.ProjectID != "" {
		if err := ValidateProjectID(opts.ProjectID); err != nil {
			return Page[PaymentChannel]{}, err
		}
		params.Set("project_id", opts.ProjectID)
	}
	if opts.ExternalID != "" {
		if HasControlOrC1(opts.ExternalID) || len(opts.ExternalID) > 128 {
			return Page[PaymentChannel]{}, errors.New("external_id is invalid")
		}
		params.Set("external_id", opts.ExternalID)
	}
	seenStatus := make(map[string]struct{}, len(opts.Statuses))
	for _, st := range opts.Statuses {
		if !IsValidPaymentChannelStatus(st) {
			return Page[PaymentChannel]{}, fmt.Errorf("invalid payment channel status %q", st)
		}
		if _, dup := seenStatus[st]; dup {
			continue
		}
		seenStatus[st] = struct{}{}
		params.Add("status", st)
	}

	query, err := CanonicalQuery(params)
	if err != nil {
		return Page[PaymentChannel]{}, err
	}

	var page Page[PaymentChannel]
	if err := c.doJSON(ctx, http.MethodGet, "/v1/payment-channels", query, nil, true, &page); err != nil {
		return Page[PaymentChannel]{}, err
	}
	if page.Items == nil {
		return Page[PaymentChannel]{}, errors.New("Paymos GET /v1/payment-channels returned null or missing items")
	}
	return page, nil
}

// GetPaymentChannel calls GET /v1/payment-channels/{id} (requires Payment pk_live_* or pk_test_* credentials).
func (c *Client) GetPaymentChannel(ctx context.Context, id string) (PaymentChannel, error) {
	if err := c.requireRole(KeyRolePayment, "GET /v1/payment-channels/{id}"); err != nil {
		return PaymentChannel{}, err
	}
	if err := ValidateResourceID(id, "id"); err != nil {
		return PaymentChannel{}, err
	}
	var ch PaymentChannel
	if err := c.doJSON(ctx, http.MethodGet, "/v1/payment-channels/"+id, "", nil, true, &ch); err != nil {
		return PaymentChannel{}, err
	}
	if strings.TrimSpace(ch.ID) == "" {
		return PaymentChannel{}, errors.New("Paymos GET /v1/payment-channels/{id} returned a payment channel without id")
	}
	return ch, nil
}

func addCommonLimitCursor(params url.Values, limit int, cursor string) error {
	if limit != 0 {
		if limit < 1 || limit > MaxListLimit {
			return fmt.Errorf("limit must be between 1 and %d", MaxListLimit)
		}
		params.Set("limit", strconv.Itoa(limit))
	}
	if cursor != "" {
		if HasControlOrC1(cursor) || len(cursor) > 512 {
			return errors.New("cursor is invalid")
		}
		params.Set("cursor", cursor)
	}
	return nil
}

func addUnixTimeBounds(params url.Values, createdFrom, createdTo *int64) error {
	if createdFrom != nil {
		if *createdFrom < 0 || *createdFrom > MaxPaymosUnixTimestamp {
			return errors.New("created_from must be a valid Unix timestamp in seconds")
		}
		params.Set("created_from", strconv.FormatInt(*createdFrom, 10))
	}
	if createdTo != nil {
		if *createdTo < 0 || *createdTo > MaxPaymosUnixTimestamp {
			return errors.New("created_to must be a valid Unix timestamp in seconds")
		}
		params.Set("created_to", strconv.FormatInt(*createdTo, 10))
	}
	if createdFrom != nil && createdTo != nil && *createdFrom >= *createdTo {
		return errors.New("created_to must be later than created_from")
	}
	return nil
}

func (c *Client) requireRole(expected KeyRole, endpoint string) error {
	if !c.authenticated {
		if expected == KeyRolePayout {
			return fmt.Errorf("%s requires Payout API credentials (configure payout_api_key/payout_api_secret or PAYMOS_PAYOUT_API_KEY/PAYMOS_PAYOUT_API_SECRET)", endpoint)
		}
		return fmt.Errorf("%s requires Payment API credentials (configure api_key/api_secret or PAYMOS_API_KEY/PAYMOS_API_SECRET)", endpoint)
	}
	if c.keyMeta.Role != expected {
		if expected == KeyRolePayout {
			return fmt.Errorf("%s requires a Payout key (rk_live_* or rk_test_*), got a Payment key (pk_*)", endpoint)
		}
		return fmt.Errorf("%s requires a Payment key (pk_live_* or pk_test_*), got a Payout key (rk_*)", endpoint)
	}
	return nil
}

func (c *Client) doJSON(ctx context.Context, method, path, query string, payload any, auth bool, target any) error {
	raw, err := c.doRaw(ctx, method, path, query, payload, auth)
	if err != nil {
		return err
	}
	if target == nil {
		return nil
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return fmt.Errorf("Paymos %s %s returned an empty response body", method, path)
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	if err := dec.Decode(target); err != nil {
		return fmt.Errorf("Paymos %s %s returned invalid JSON: %s", method, path, c.scrubText(err.Error()))
	}
	if err := ensureNoTrailingJSON(dec); err != nil {
		return fmt.Errorf("Paymos %s %s returned trailing JSON data", method, path)
	}
	return nil
}

func (c *Client) doRaw(ctx context.Context, method, path, query string, payload any, auth bool) ([]byte, error) {
	if err := ValidateRequestPath(path); err != nil {
		return nil, err
	}
	if err := validateCanonicalQuery(query); err != nil {
		return nil, err
	}
	if query != "" && query[0] != '?' {
		query = "?" + query
	}

	var body []byte
	if payload != nil {
		var err error
		body, err = json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("encode Paymos request body: %s", c.scrubText(err.Error()))
		}
	}

	safeMethod := isSafeRetryMethod(method)
	fullURL := c.baseURL + path + query
	retryAfterCap := c.timeout
	if maxBackoffDelay < retryAfterCap {
		retryAfterCap = maxBackoffDelay
	}

	for attempt := 0; attempt <= c.maxRetries; attempt++ {
		var bodyReader io.Reader
		if len(body) > 0 {
			bodyReader = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, fullURL, bodyReader)
		if err != nil {
			return nil, fmt.Errorf("build Paymos request: %s", c.scrubText(err.Error()))
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", c.userAgent)
		if len(body) > 0 {
			req.Header.Set("Content-Type", "application/json")
		}
		if auth {
			ts := c.clock().Unix()
			signed, signErr := SignRequest(c.apiKey, c.apiSecret, method, path, query, body, ts)
			if signErr != nil {
				return nil, signErr
			}
			req.Header.Set("Authorization", signed.Authorization)
			req.Header.Set(RequestTimestampHeader, signed.RequestTimestamp)
		}

		resp, doErr := c.httpClient.Do(req)
		if doErr != nil {
			if resp != nil && resp.Body != nil {
				_ = resp.Body.Close()
			}
			// Never retry TLS/certificate verification failures even for safe GET requests.
			if attempt < c.maxRetries && safeMethod && ctx.Err() == nil && !isTLSError(doErr) {
				delay := c.backoffDelay(attempt)
				if canWaitWithinDeadline(ctx, delay) {
					if err := waitWithContext(ctx, delay); err != nil {
						return nil, err
					}
					continue
				}
			}
			return nil, fmt.Errorf("Paymos %s %s request failed: %s", method, path, c.scrubText(doErr.Error()))
		}

		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			_ = resp.Body.Close()
			return nil, &RedirectRefusedError{StatusCode: resp.StatusCode}
		}

		if resp.ContentLength > MaxAPIResponseBytes {
			_ = resp.Body.Close()
			return nil, &ResponseTooLargeError{LimitBytes: MaxAPIResponseBytes}
		}

		respBody, readErr := readBoundedResponse(resp.Body, MaxAPIResponseBytes)
		_ = resp.Body.Close()
		if readErr != nil {
			var tooLarge *ResponseTooLargeError
			if errors.As(readErr, &tooLarge) {
				return nil, tooLarge
			}
			if attempt < c.maxRetries && safeMethod && ctx.Err() == nil && !isTLSError(readErr) {
				delay := c.backoffDelay(attempt)
				if canWaitWithinDeadline(ctx, delay) {
					if err := waitWithContext(ctx, delay); err != nil {
						return nil, err
					}
					continue
				}
			}
			return nil, fmt.Errorf("read Paymos %s %s response: %s", method, path, c.scrubText(readErr.Error()))
		}

		shouldRetry := attempt < c.maxRetries && (resp.StatusCode == http.StatusTooManyRequests || (resp.StatusCode >= 500 && safeMethod))
		if shouldRetry {
			delay := c.backoffDelay(attempt)
			if parsed, ok := parseRetryAfterHeader(resp.Header.Get("Retry-After"), c.clock(), retryAfterCap); ok && parsed > delay {
				delay = parsed
			}
			if !canWaitWithinDeadline(ctx, delay) {
				return nil, newAPIErrorWithOptions(resp.StatusCode, respBody, resp.Header, c.clock(), retryAfterCap, c.scrubText)
			}
			if err := waitWithContext(ctx, delay); err != nil {
				return nil, err
			}
			continue
		}

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, newAPIErrorWithOptions(resp.StatusCode, respBody, resp.Header, c.clock(), retryAfterCap, c.scrubText)
		}

		return respBody, nil
	}

	return nil, errors.New("Paymos request exhausted retries")
}

func isTLSError(err error) bool {
	if err == nil {
		return false
	}
	var (
		unknownAuth x509.UnknownAuthorityError
		certInvalid x509.CertificateInvalidError
		hostErr     x509.HostnameError
		sysRoots    x509.SystemRootsError
		recordErr   tls.RecordHeaderError
		alertErr    tls.AlertError
		certVerify  *tls.CertificateVerificationError
	)
	return errors.As(err, &unknownAuth) ||
		errors.As(err, &certInvalid) ||
		errors.As(err, &hostErr) ||
		errors.As(err, &sysRoots) ||
		errors.As(err, &recordErr) ||
		errors.As(err, &alertErr) ||
		errors.As(err, &certVerify)
}

func readBoundedResponse(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, &ResponseTooLargeError{LimitBytes: limit}
	}
	return data, nil
}

func ensureNoTrailingJSON(dec *json.Decoder) error {
	var extra any
	err := dec.Decode(&extra)
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err != nil {
		return err
	}
	return errors.New("unexpected trailing JSON token")
}

func isSafeRetryMethod(method string) bool {
	switch strings.ToUpper(method) {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	default:
		return false
	}
}

func (c *Client) backoffDelay(attempt int) time.Duration {
	if c.baseDelay <= 0 {
		return 0
	}
	delay := c.baseDelay
	if delay >= maxBackoffDelay {
		return maxBackoffDelay
	}
	for i := 0; i < attempt; i++ {
		if delay >= maxBackoffDelay/2 {
			return maxBackoffDelay
		}
		delay *= 2
	}
	return delay
}

func canWaitWithinDeadline(ctx context.Context, delay time.Duration) bool {
	if delay <= 0 {
		return ctx.Err() == nil
	}
	deadline, hasDeadline := ctx.Deadline()
	if !hasDeadline {
		return true
	}
	return time.Until(deadline) > delay
}

func waitWithContext(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
