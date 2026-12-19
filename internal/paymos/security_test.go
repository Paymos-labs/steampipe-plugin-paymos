package paymos

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestProductionBaseURLStrictHTTPSHostPinning(t *testing.T) {
	valid := []string{
		"https://api.paymos.io",
		"https://api.paymos.io/",
		"https://API.PAYMOS.IO:443",
	}
	for _, raw := range valid {
		got, err := ValidateProductionBaseURL(raw)
		if err != nil {
			t.Fatalf("expected %q valid, got error: %v", raw, err)
		}
		if got != CanonicalAPIBaseURL {
			t.Fatalf("normalized URL for %q = %q, want %q", raw, got, CanonicalAPIBaseURL)
		}
	}

	rejected := []string{
		"",
		" https://api.paymos.io",
		"https://api.paymos.io ",
		"http://api.paymos.io",
		"https://example.com",
		"https://api.paymos.io:8443",
		"https://api.paymos.io/v1",
		"https://user:pass@api.paymos.io",
		"https://api.paymos.io?foo=bar",
		"https://api.paymos.io?",
		"https://api.paymos.io#frag",
		"https://api.paymos.io#",
		"http://127.0.0.1:8080",
		"https://127.0.0.1:8443",
		"https://api.paymos.io\r\nX-Injected: 1",
	}
	for _, raw := range rejected {
		if _, err := ValidateProductionBaseURL(raw); err == nil {
			t.Fatalf("expected ValidateProductionBaseURL(%q) to fail", raw)
		}
	}
}

func TestHardenedTransportIgnoresAmbientHTTPSProxy(t *testing.T) {
	var proxyHit atomic.Bool
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHit.Store(true)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer proxySrv.Close()

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"server_time":1700000000}`))
	}))
	defer apiSrv.Close()

	t.Setenv("HTTP_PROXY", proxySrv.URL)
	t.Setenv("HTTPS_PROXY", proxySrv.URL)
	t.Setenv("ALL_PROXY", proxySrv.URL)
	t.Setenv("NO_PROXY", "")

	// Construct client using default hardened transport (customTransport == nil).
	client, err := NewUnauthenticatedClient(
		WithTestLoopback(apiSrv.URL, nil),
		WithRetry(0, 0),
	)
	if err != nil {
		t.Fatalf("NewUnauthenticatedClient failed: %v", err)
	}
	tr, ok := client.httpClient.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("expected *http.Transport, got %T", client.httpClient.Transport)
	}
	if tr.Proxy != nil {
		t.Fatal("expected Proxy to be explicitly nil on hardened transport")
	}
	st, err := client.GetTime(context.Background())
	if err != nil || st.ServerTime != 1700000000 {
		t.Fatalf("GetTime failed: st=%+v err=%v", st, err)
	}
	if proxyHit.Load() {
		t.Fatal("ambient HTTP(S)_PROXY was contacted despite Proxy: nil")
	}
}

func TestClientDoesNotRetryTLSErrors(t *testing.T) {
	var attempts atomic.Int32
	// Self-signed TLS server without trusting its cert in the client's transport.
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// Wrap a transport that counts Dial/RoundTrip invocations against the untrusted TLS cert.
	baseTransport := &http.Transport{Proxy: nil}
	countingTransport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		attempts.Add(1)
		return baseTransport.RoundTrip(req)
	})

	client, err := NewUnauthenticatedClient(
		WithTestLoopback(srv.URL, countingTransport),
		WithRetry(2, 10*time.Millisecond),
	)
	if err != nil {
		t.Fatalf("NewUnauthenticatedClient failed: %v", err)
	}
	if _, err := client.GetTime(context.Background()); err == nil {
		t.Fatal("expected TLS verification error against untrusted self-signed cert")
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("expected exactly 1 attempt on TLS error (no retries), got %d", got)
	}
	if !isTLSError(fmt.Errorf("wrapped tls alert: %w", tls.AlertError(42))) {
		t.Fatal("expected isTLSError=true for wrapped tls.AlertError")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestRetryAfterUsesClientClockAndCapsDelay(t *testing.T) {
	fixedNow := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)

	// HTTP-date 60 seconds in the future relative to fixedNow, capped at maxDelay=2s.
	futureHeader := fixedNow.Add(60 * time.Second).Format(http.TimeFormat)
	d, ok := parseRetryAfterHeader(futureHeader, fixedNow, 2*time.Second)
	if !ok || d != 2*time.Second {
		t.Fatalf("expected capped 2s Retry-After, got ok=%v d=%v", ok, d)
	}

	// HTTP-date 1 second in the future relative to fixedNow (even though wall clock is later!).
	oneSecHeader := fixedNow.Add(1 * time.Second).Format(http.TimeFormat)
	d, ok = parseRetryAfterHeader(oneSecHeader, fixedNow, 2*time.Second)
	if !ok || d != 1*time.Second {
		t.Fatalf("expected 1s Retry-After relative to client clock, got ok=%v d=%v", ok, d)
	}

	// Numeric Retry-After exceeding c.timeout=1s must cap at 1s.
	d, ok = parseRetryAfterHeader("999", fixedNow, 1*time.Second)
	if !ok || d != 1*time.Second {
		t.Fatalf("expected 1s cap on numeric Retry-After, got ok=%v d=%v", ok, d)
	}
}

func TestClientRefusesRedirectsWithoutLeakingAuthorization(t *testing.T) {
	var redirectTargetHit atomic.Bool
	targetSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectTargetHit.Store(true)
		w.WriteHeader(http.StatusOK)
	}))
	defer targetSrv.Close()

	apiSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, targetSrv.URL+"/steal", http.StatusFound)
	}))
	defer apiSrv.Close()

	client, err := NewClient(
		"rk_test_key",
		"sk_test_secret",
		WithTestLoopback(apiSrv.URL, apiSrv.Client().Transport),
		WithRetry(0, 0),
	)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}

	_, err = client.GetBalances(context.Background())
	if err == nil {
		t.Fatal("expected RedirectRefusedError, got nil")
	}
	var redirErr *RedirectRefusedError
	if !errors.As(err, &redirErr) || redirErr.StatusCode != http.StatusFound {
		t.Fatalf("expected RedirectRefusedError(302), got %T: %v", err, err)
	}
	if redirectTargetHit.Load() {
		t.Fatal("redirect target was contacted; Authorization header could leak")
	}
}

func TestClientBoundedResponseLimit(t *testing.T) {
	oversized := strings.Repeat("a", MaxAPIResponseBytes+1024)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(oversized))
	}))
	defer srv.Close()

	client, err := NewUnauthenticatedClient(
		WithTestLoopback(srv.URL, srv.Client().Transport),
		WithRetry(0, 0),
	)
	if err != nil {
		t.Fatalf("NewUnauthenticatedClient failed: %v", err)
	}

	_, err = client.GetTime(context.Background())
	var tooLarge *ResponseTooLargeError
	if !errors.As(err, &tooLarge) {
		t.Fatalf("expected ResponseTooLargeError, got %T: %v", err, err)
	}
}

func TestClientRoleEnforcementAcrossAllEndpoints(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected HTTP request %s %s when key role mismatches", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	payClient, err := NewClient("pk_test_key", "sk_test_secret", WithTestLoopback(srv.URL, srv.Client().Transport))
	if err != nil {
		t.Fatalf("NewClient(pk) failed: %v", err)
	}
	payoutClient, err := NewClient("rk_test_key", "sk_test_secret", WithTestLoopback(srv.URL, srv.Client().Transport))
	if err != nil {
		t.Fatalf("NewClient(rk) failed: %v", err)
	}

	ctx := context.Background()

	if _, err := payClient.GetBalances(ctx); err == nil || !strings.Contains(err.Error(), "Payout key") {
		t.Fatalf("expected Payout key error on GetBalances, got %v", err)
	}
	if _, err := payClient.ListWithdrawals(ctx, ListWithdrawalsOptions{}); err == nil || !strings.Contains(err.Error(), "Payout key") {
		t.Fatalf("expected Payout key error on ListWithdrawals, got %v", err)
	}
	if _, err := payClient.GetWithdrawal(ctx, "wdr_74BPZFhr9qy9Uz2fbRkdJX"); err == nil || !strings.Contains(err.Error(), "Payout key") {
		t.Fatalf("expected Payout key error on GetWithdrawal, got %v", err)
	}

	if _, err := payoutClient.ListInvoices(ctx, ListInvoicesOptions{}); err == nil || !strings.Contains(err.Error(), "Payment key") {
		t.Fatalf("expected Payment key error on ListInvoices, got %v", err)
	}
	if _, err := payoutClient.GetInvoice(ctx, "inv_74BPZFhr9qy9Uz2fbRkdJX"); err == nil || !strings.Contains(err.Error(), "Payment key") {
		t.Fatalf("expected Payment key error on GetInvoice, got %v", err)
	}
	if _, err := payoutClient.ListRefunds(ctx, ListRefundsOptions{}); err == nil || !strings.Contains(err.Error(), "Payment key") {
		t.Fatalf("expected Payment key error on ListRefunds, got %v", err)
	}
	if _, err := payoutClient.GetRefund(ctx, "wdr_74BPZFhr9qy9Uz2fbRkdJX"); err == nil || !strings.Contains(err.Error(), "Payment key") {
		t.Fatalf("expected Payment key error on GetRefund, got %v", err)
	}
	if _, err := payoutClient.ListPaymentChannels(ctx, ListPaymentChannelsOptions{}); err == nil || !strings.Contains(err.Error(), "Payment key") {
		t.Fatalf("expected Payment key error on ListPaymentChannels, got %v", err)
	}
	if _, err := payoutClient.GetPaymentChannel(ctx, "pc_74BPZFhr9qy9Uz2fbRkdJX"); err == nil || !strings.Contains(err.Error(), "Payment key") {
		t.Fatalf("expected Payment key error on GetPaymentChannel, got %v", err)
	}
}

func TestClientTLSBalancesAuthRFC9457AndOpaqueSecretScrubbing(t *testing.T) {
	fixedClock := func() time.Time { return time.Unix(1700000000, 0) }
	var (
		mu           sync.Mutex
		capturedAuth string
		capturedTS   string
	)
	const opaqueSecret = "opaque_custom_secret_value_without_prefix"

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/balances":
			mu.Lock()
			capturedAuth = r.Header.Get("Authorization")
			capturedTS = r.Header.Get(RequestTimestampHeader)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"currency":"USDT","available":"1250.50"},{"currency":"XAUT","available":"0.250000"}]`))
		case "/v1/time":
			w.Header().Set("Content-Type", "application/problem+json; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"type":"https://paymos.io/docs/errors/codes#service_unavailable","title":"Service Unavailable","status":503,"detail":"Upstream maintenance echoing ` + opaqueSecret + `","code":"service_unavailable"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client, err := NewClient(
		"rk_test_key",
		opaqueSecret,
		WithTestLoopback(srv.URL, srv.Client().Transport),
		WithClock(fixedClock),
		WithRetry(0, 0),
	)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}

	bals, err := client.GetBalances(context.Background())
	if err != nil {
		t.Fatalf("GetBalances failed: %v", err)
	}
	if len(bals) != 2 || bals[0].Currency != "USDT" || bals[0].Available != "1250.50" {
		t.Fatalf("unexpected balances: %+v", bals)
	}
	mu.Lock()
	gotAuth, gotTS := capturedAuth, capturedTS
	mu.Unlock()
	if !strings.HasPrefix(gotAuth, "HMAC-SHA256 rk_test_key:") || gotTS != "1700000000" {
		t.Fatalf("unexpected signed headers: auth=%q ts=%q", gotAuth, gotTS)
	}

	_, err = client.GetTime(context.Background())
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected APIError, got %T: %v", err, err)
	}
	if apiErr.Code() != "service_unavailable" {
		t.Fatalf("expected code service_unavailable, got %q", apiErr.Code())
	}
	if strings.Contains(apiErr.Error(), opaqueSecret) {
		t.Fatalf("opaque secret leaked in APIError string: %q", apiErr.Error())
	}
	if !strings.Contains(apiErr.Error(), "[REDACTED]") {
		t.Fatalf("expected redacted placeholder in APIError string: %q", apiErr.Error())
	}
}

func TestCursorGuardRejectsRepeatedCursorAndFailsClosedOnMaxPages(t *testing.T) {
	guard := NewCursorGuard(3)
	c1 := "cur_1"
	c2 := "cur_2"

	got, cont, err := guard.Next(&c1)
	if err != nil || !cont || got != "cur_1" {
		t.Fatalf("page 1 expected cur_1/true/nil, got %q/%v/%v", got, cont, err)
	}
	if _, _, err := guard.Next(&c1); err == nil {
		t.Fatal("expected repeated cursor error")
	}

	// On maxPages=2, page 2 returning a non-empty next_cursor MUST fail closed with ErrMaxPagesExceeded.
	guard2 := NewCursorGuard(2)
	if _, cont, err := guard2.Next(&c1); err != nil || !cont {
		t.Fatalf("expected page 1 continue, got cont=%v err=%v", cont, err)
	}
	_, cont, err = guard2.Next(&c2)
	if !errors.Is(err, ErrMaxPagesExceeded) || cont {
		t.Fatalf("expected ErrMaxPagesExceeded and cont=false on page ceiling overflow, got cont=%v err=%v", cont, err)
	}

	// Exact maxPages=2 with nil next_cursor on page 2 MUST succeed without error.
	guard3 := NewCursorGuard(2)
	if _, cont, err := guard3.Next(&c1); err != nil || !cont {
		t.Fatalf("expected page 1 continue, got cont=%v err=%v", cont, err)
	}
	if _, cont, err := guard3.Next(nil); err != nil || cont {
		t.Fatalf("expected clean termination when next_cursor is nil at page ceiling, got cont=%v err=%v", cont, err)
	}
}

func TestPrefixedBase62IDValidation(t *testing.T) {
	valid := []struct {
		prefix string
		id     string
	}{
		{PrefixInvoice, "inv_74BPZFhr9qy9Uz2fbRkdJX"},
		{PrefixWithdrawal, "wdr_74BPZFhr9qy9Uz2fbRkdJX"},
		{PrefixProject, "prj_74BPZFhr9qy9Uz2fbRkdJX"},
		{PrefixPaymentChannel, "pc_74BPZFhr9qy9Uz2fbRkdJX"},
		{PrefixInvoice, "inv_0000000000000000000001"},
	}
	for _, tc := range valid {
		if !IsValidPrefixedID(tc.id, tc.prefix) {
			t.Fatalf("expected valid prefixed ID %q for prefix %q", tc.id, tc.prefix)
		}
	}

	invalid := []struct {
		prefix string
		id     string
	}{
		{PrefixInvoice, ""},
		{PrefixInvoice, "inv_1"},                             // too short
		{PrefixInvoice, "inv_0000000000000000000000"},        // zero GUID
		{PrefixInvoice, "inv_zzzzzzzzzzzzzzzzzzzzzz"},        // exceeds 128 bits
		{PrefixInvoice, "wdr_74BPZFhr9qy9Uz2fbRkdJX"},        // wrong prefix
		{PrefixPaymentChannel, "pch_74BPZFhr9qy9Uz2fbRkdJX"}, // obsolete prefix
		{PrefixInvoice, "inv_74BPZFhr9qy9Uz2fbRkdJ-"},        // non-base62 char
		{PrefixInvoice, "inv_74BPZFhr9qy9Uz2fbRkdJX "},       // trailing whitespace
	}
	for _, tc := range invalid {
		if IsValidPrefixedID(tc.id, tc.prefix) {
			t.Fatalf("expected invalid prefixed ID %q for prefix %q", tc.id, tc.prefix)
		}
	}

	// Verify HTTP 400 field_invalid_format on primary ID is detected by IsInvalidPrimaryIDError.
	badIDErr := NewAPIError(http.StatusBadRequest, []byte(`{"type":"about:blank","title":"Bad Request","status":400,"detail":"Invalid id.","code":"field_invalid_format","field":"invoice_id"}`), nil)
	if !IsInvalidPrimaryIDError(badIDErr, "invoice_id", "withdrawal_id", "payment_channel_id", "id") {
		t.Fatal("expected IsInvalidPrimaryIDError=true for flat field_invalid_format on invoice_id")
	}
	badChannelIDErr := NewAPIError(http.StatusBadRequest, []byte(`{"type":"about:blank","title":"Bad Request","status":400,"detail":"Invalid payment channel id.","code":"field_invalid_format","field":"payment_channel_id"}`), nil)
	if !IsInvalidPrimaryIDError(badChannelIDErr, "invoice_id", "withdrawal_id", "payment_channel_id", "id") {
		t.Fatal("expected IsInvalidPrimaryIDError=true for flat field_invalid_format on payment_channel_id")
	}
	otherFieldErr := NewAPIError(http.StatusBadRequest, []byte(`{"type":"about:blank","title":"Bad Request","status":400,"detail":"Invalid limit.","code":"field_out_of_range","field":"limit"}`), nil)
	if IsInvalidPrimaryIDError(otherFieldErr, "invoice_id", "withdrawal_id", "payment_channel_id", "id") {
		t.Fatal("expected IsInvalidPrimaryIDError=false for non-primary-ID error")
	}
}

func TestNewAPIErrorSuppressesHTMLAndStackTraces(t *testing.T) {
	htmlBody := []byte("<!DOCTYPE html><html><body>502 Bad Gateway stack trace</body></html>")
	apiErr := NewAPIError(http.StatusBadGateway, htmlBody, nil)
	if apiErr.RawSnippet != "" {
		t.Fatalf("expected HTML/stack trace snippet suppressed, got %q", apiErr.RawSnippet)
	}
	if apiErr.Error() != "Paymos API HTTP 502 (server)" {
		t.Fatalf("unexpected formatted error: %q", apiErr.Error())
	}
}

func TestSecretRedaction(t *testing.T) {
	raw := `Authorization: HMAC-SHA256 rk_test_abc123:dGVzdHNpZw== {"api_secret":"sk_test_sec99","webhook_secret":"whsec_rot1"} header=t=1700000000,v1=8f62822925c2d12af1b822edcc1e9392ce064c20d003cbbc11f131485348005b`
	clean := RedactSecrets(raw)
	for _, leaked := range []string{"rk_test_abc123", "dGVzdHNpZw==", "sk_test_sec99", "whsec_rot1", "8f62822925c2d12af1b822edcc1e9392ce064c20d003cbbc11f131485348005b"} {
		if strings.Contains(clean, leaked) {
			t.Fatalf("RedactSecrets leaked %q in %q", leaked, clean)
		}
	}

	prose := "Invalid HMAC-SHA256 signature."
	if got := RedactSecrets(prose); got != prose {
		t.Fatalf("RedactSecrets over-redacted plain prose: got %q, want %q", got, prose)
	}
}

func TestWebhookVerificationSecurityCases(t *testing.T) {
	body := []byte(`{"event_id":"evt_rot","event_type":"invoice.paid","version":1}`)
	dualHeader, err := SignWebhookDual("whsec_old_secret", "whsec_new_secret", 1700000000, body)
	if err != nil {
		t.Fatalf("SignWebhookDual failed: %v", err)
	}

	res, err := VerifyWebhook(dualHeader, body, []string{"whsec_other", "whsec_new_secret"}, 1700000100, 300)
	if err != nil || !res.Valid || res.EventID != "evt_rot" {
		t.Fatalf("expected dual rotation verify pass, got res=%+v err=%v", res, err)
	}

	if _, err := VerifyWebhook(dualHeader, body, []string{"whsec_new_secret"}, 1700000301, 300); !errors.Is(err, ErrWebhookVerificationFailed) {
		t.Fatalf("expected ErrWebhookVerificationFailed for expired timestamp, got %v", err)
	}

	if _, err := VerifyWebhook(dualHeader, body, []string{"whsec_new_secret"}, 1699999699, 300); !errors.Is(err, ErrWebhookVerificationFailed) {
		t.Fatalf("expected ErrWebhookVerificationFailed for future timestamp, got %v", err)
	}

	if _, err := VerifyWebhook(dualHeader, []byte(`{"event_id":"evt_tampered"}`), []string{"whsec_new_secret"}, 1700000000, 300); !errors.Is(err, ErrWebhookVerificationFailed) {
		t.Fatalf("expected ErrWebhookVerificationFailed for tampered body, got %v", err)
	}

	if _, err := VerifyWebhook(dualHeader, body, nil, 1700000000, 300); !errors.Is(err, ErrWebhookVerificationFailed) {
		t.Fatalf("expected uniform ErrWebhookVerificationFailed for empty secrets, got %v", err)
	}

	upperHeader := strings.ToUpper(dualHeader)
	if _, err := VerifyWebhook(upperHeader, body, []string{"whsec_new_secret"}, 1700000000, 300); !errors.Is(err, ErrWebhookVerificationFailed) {
		t.Fatalf("expected ErrWebhookVerificationFailed for uppercase hex, got %v", err)
	}
}
