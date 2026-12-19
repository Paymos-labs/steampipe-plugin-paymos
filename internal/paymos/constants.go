package paymos

import (
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	// CanonicalAPIBaseURL is the single shared Paymos Merchant API host used for
	// both Production (pk_live_* / rk_live_*) and Sandbox (pk_test_* / rk_test_*).
	// See https://paymos.io/docs/overview and https://paymos.io/docs/testing.
	CanonicalAPIBaseURL = "https://api.paymos.io"

	// CanonicalAPIHost is the pinned hostname for the Paymos Merchant API.
	CanonicalAPIHost = "api.paymos.io"

	// RequestTimestampHeader is the canonical Paymos HMAC request timestamp header.
	RequestTimestampHeader = "X-Request-Timestamp"

	// WebhookSignatureHeader is the canonical Paymos webhook signature header.
	WebhookSignatureHeader = "X-Webhook-Signature"

	// DefaultUserAgent is the outbound User-Agent header sent by the Steampipe plugin.
	DefaultUserAgent = "paymos-steampipe/1.0.0"

	// MaxAPIResponseBytes caps every Merchant API response body at 2 MiB.
	MaxAPIResponseBytes = 2 * 1024 * 1024

	// MaxWebhookPayloadBytes caps webhook verification payload reads at 2 MiB.
	MaxWebhookPayloadBytes = 2 * 1024 * 1024

	// DefaultWebhookToleranceSeconds is the default replay protection window (5 minutes).
	DefaultWebhookToleranceSeconds = int64(300)

	// MinWebhookToleranceSeconds is the minimum allowed replay tolerance window.
	MinWebhookToleranceSeconds = int64(1)

	// MaxWebhookToleranceSeconds is the maximum allowed replay tolerance window (1 hour).
	MaxWebhookToleranceSeconds = int64(3600)

	// MaxWebhookSignaturesPerHeader caps the number of v1= signatures accepted per header.
	MaxWebhookSignaturesPerHeader = 10

	// MaxWebhookHeaderBytes caps the raw X-Webhook-Signature header length.
	MaxWebhookHeaderBytes = 4096

	// MaxWebhookHeaderSegments caps comma-separated segments in X-Webhook-Signature.
	MaxWebhookHeaderSegments = 32

	// MaxWebhookSecrets caps simultaneous signing secrets (active + rotating).
	MaxWebhookSecrets = 16

	// DefaultTimeoutSeconds is the default HTTP timeout in seconds.
	DefaultTimeoutSeconds = 15

	// MinTimeoutSeconds is the minimum allowed HTTP timeout in seconds.
	MinTimeoutSeconds = 1

	// MaxTimeoutSeconds is the maximum allowed HTTP timeout in seconds.
	MaxTimeoutSeconds = 30

	// DefaultMaxPages caps keyset pagination loops per query per contract.json.
	DefaultMaxPages = 100

	// MinMaxPages is the minimum configurable max_pages limit.
	MinMaxPages = 1

	// MaxMaxPages is the maximum configurable max_pages limit.
	MaxMaxPages = 1000

	// DefaultListLimit is the Paymos Merchant API default page size.
	DefaultListLimit = 20

	// MaxListLimit is the Paymos Merchant API maximum page size.
	MaxListLimit = 100

	// MaxPaymosUnixTimestamp is the maximum Unix epoch second accepted by Paymos list filters
	// (9999-12-31T23:59:59Z, matching MerchantListQueryParser).
	MaxPaymosUnixTimestamp = int64(253402300799)

	// PrefixedIDBase62Len is the exact Base62 GUID suffix length for Paymos prefixed IDs.
	PrefixedIDBase62Len = 22

	// Canonical resource ID prefixes from Paymos PrefixedId.
	PrefixInvoice        = "inv"
	PrefixWithdrawal     = "wdr"
	PrefixProject        = "prj"
	PrefixPaymentChannel = "pc"

	maxAPIKeyBytes    = 256
	maxAPISecretBytes = 512
	maxCheckoutURLLen = 2048
	maxDecodePasses   = 3
)

// KeyRole identifies the Paymos Merchant API credential scope.
type KeyRole string

const (
	KeyRolePayment KeyRole = "payment" // pk_live_* / pk_test_*
	KeyRolePayout  KeyRole = "payout"  // rk_live_* / rk_test_*
)

// KeyEnv identifies the Paymos credential environment.
type KeyEnv string

const (
	KeyEnvUnknown KeyEnv = ""
	KeyEnvLive    KeyEnv = "live"
	KeyEnvTest    KeyEnv = "test"
)

// KeyMetadata holds validated scope and environment parsed from a Paymos API key.
type KeyMetadata struct {
	Role KeyRole
	Env  KeyEnv
}

// Stablecoins lists the 4 supported Paymos stablecoins (2 invoice decimal places).
// Gold-backed XAUT is tracked separately in GoldBackedAssets (6 decimal places).
var Stablecoins = []string{"USDT", "USDC", "USD1", "DAI"}

// GoldBackedAssets lists supported gold-backed assets (6 invoice decimal places).
var GoldBackedAssets = []string{"XAUT"}

// CryptoAssetDecimals maps each supported Paymos crypto asset to its invoice decimal precision:
// 4 stablecoins (USDT, USDC, USD1, DAI) and gold-backed XAUT.
var CryptoAssetDecimals = map[string]int{
	"USDT": 2,
	"USDC": 2,
	"USD1": 2,
	"DAI":  2,
	"XAUT": 6,
}

// DepositNetworks lists the 13 supported mainnet deposit networks.
// NEAR and SUI are deposit-only.
var DepositNetworks = []string{
	"TRC20",
	"ERC20",
	"BEP20",
	"POLYGON",
	"ARBITRUM",
	"OPTIMISM",
	"BASE",
	"TON",
	"AVAX",
	"SOL",
	"NEAR",
	"SUI",
	"PLASMA",
}

// WithdrawalNetworks lists the 11 supported mainnet withdrawal networks
// (excludes deposit-only NEAR and SUI).
var WithdrawalNetworks = []string{
	"TRC20",
	"ERC20",
	"BEP20",
	"POLYGON",
	"ARBITRUM",
	"OPTIMISM",
	"BASE",
	"TON",
	"AVAX",
	"SOL",
	"PLASMA",
}

// DepositOnlyNetworks lists networks that support deposits only (no withdrawals).
var DepositOnlyNetworks = []string{"NEAR", "SUI"}

// FiatMinorUnits maps the 45 supported Paymos ISO 4217 fiat currency codes to their
// exact ISO 4217 minor-unit decimal precision.
var FiatMinorUnits = map[string]int{
	// Zero-decimal currencies (4)
	"JPY": 0, "KRW": 0, "VND": 0, "CLP": 0,
	// Three-decimal currencies (2)
	"BHD": 3, "KWD": 3,
	// Two-decimal currencies (39)
	"USD": 2, "EUR": 2, "GBP": 2, "CHF": 2, "CAD": 2, "AUD": 2, "NZD": 2,
	"PLN": 2, "CZK": 2, "DKK": 2, "SEK": 2, "NOK": 2, "HUF": 2,
	"RUB": 2, "UAH": 2, "GEL": 2,
	"CNY": 2, "HKD": 2, "INR": 2, "IDR": 2, "MYR": 2, "PHP": 2, "THB": 2, "PKR": 2, "SGD": 2,
	"BRL": 2, "MXN": 2, "ARS": 2,
	"TRY": 2, "AED": 2, "ILS": 2, "NGN": 2, "ZAR": 2,
	"BDT": 2, "BMD": 2, "LKR": 2, "MMK": 2, "SAR": 2, "TWD": 2,
}

// InvoiceStatuses lists all 9 canonical Paymos invoice statuses.
var InvoiceStatuses = []string{
	"awaiting_client",
	"awaiting_payment",
	"confirming",
	"underpaid_waiting",
	"paid",
	"paid_over",
	"underpaid",
	"expired",
	"cancelled",
}

// WithdrawalStatuses lists all 7 canonical Paymos withdrawal and refund statuses.
var WithdrawalStatuses = []string{
	"created",
	"pending_review",
	"signed",
	"cancelling",
	"completed",
	"failed",
	"cancelled",
}

// PaymentChannelStatuses lists all 3 canonical Paymos payment channel statuses.
var PaymentChannelStatuses = []string{
	"active",
	"blocked",
	"provisioning",
}

// WebhookEventTypes lists all 18 canonical Paymos webhook event types.
var WebhookEventTypes = []string{
	"invoice.awaiting_payment",
	"invoice.confirming",
	"invoice.underpaid_waiting",
	"invoice.paid",
	"invoice.paid_over",
	"invoice.underpaid",
	"invoice.expired",
	"invoice.cancelled",
	"invoice.paid_late",
	"withdrawal.created",
	"withdrawal.processing",
	"withdrawal.completed",
	"withdrawal.failed",
	"withdrawal.cancelled",
	"withdrawal.completion_rewound",
	"payment_channel.deposit.confirming",
	"payment_channel.deposit.reorged",
	"payment_channel.deposit.confirmed",
}

var (
	stablecoinSet            = toStringSet(Stablecoins)
	goldBackedAssetSet       = toStringSet(GoldBackedAssets)
	depositNetworkSet        = toStringSet(DepositNetworks)
	withdrawalNetworkSet     = toStringSet(WithdrawalNetworks)
	validInvoiceStatuses     = toStringSet(InvoiceStatuses)
	validWithdrawalStatuses  = toStringSet(WithdrawalStatuses)
	validChannelStatuses     = toStringSet(PaymentChannelStatuses)
	validWebhookEventTypeSet = toStringSet(WebhookEventTypes)
	base62Radix              = big.NewInt(62)
)

func toStringSet(items []string) map[string]struct{} {
	m := make(map[string]struct{}, len(items))
	for _, item := range items {
		m[item] = struct{}{}
	}
	return m
}

// AssetClass returns "stablecoin" for USDT/USDC/USD1/DAI, "gold_backed" for XAUT, or "other".
func AssetClass(code string) string {
	upper := strings.ToUpper(strings.TrimSpace(code))
	if _, ok := stablecoinSet[upper]; ok {
		return "stablecoin"
	}
	if _, ok := goldBackedAssetSet[upper]; ok {
		return "gold_backed"
	}
	return "other"
}

// IsSupportedAsset reports whether code is one of Paymos's 4 stablecoins (USDT, USDC, USD1, DAI)
// or gold-backed XAUT.
func IsSupportedAsset(code string) bool {
	_, ok := CryptoAssetDecimals[code]
	return ok
}

// IsSupportedDepositNetwork reports whether network is one of the 13 supported deposit networks.
func IsSupportedDepositNetwork(network string) bool {
	_, ok := depositNetworkSet[network]
	return ok
}

// IsSupportedWithdrawalNetwork reports whether network is one of the 11 supported withdrawal networks.
func IsSupportedWithdrawalNetwork(network string) bool {
	_, ok := withdrawalNetworkSet[network]
	return ok
}

// IsValidInvoiceStatus reports whether status is one of the 9 canonical Paymos invoice statuses.
func IsValidInvoiceStatus(status string) bool {
	_, ok := validInvoiceStatuses[status]
	return ok
}

// IsValidWithdrawalStatus reports whether status is one of the 7 canonical Paymos withdrawal/refund statuses.
func IsValidWithdrawalStatus(status string) bool {
	_, ok := validWithdrawalStatuses[status]
	return ok
}

// IsValidPaymentChannelStatus reports whether status is one of the 3 canonical payment channel statuses.
func IsValidPaymentChannelStatus(status string) bool {
	_, ok := validChannelStatuses[status]
	return ok
}

// IsValidWebhookEventType reports whether eventType is one of the 18 canonical Paymos webhook events.
func IsValidWebhookEventType(eventType string) bool {
	_, ok := validWebhookEventTypeSet[eventType]
	return ok
}

// IsValidPrefixedID validates a strict Paymos prefixed Base62 entity identifier:
// "{prefix}_{22-char-base62(non-zero-16-byte-GUID)}" using the alphabet 0-9A-Za-z.
func IsValidPrefixedID(id, prefix string) bool {
	if prefix == "" || id == "" {
		return false
	}
	wantPrefix := prefix + "_"
	if !strings.HasPrefix(id, wantPrefix) {
		return false
	}
	encoded := id[len(wantPrefix):]
	if len(encoded) != PrefixedIDBase62Len {
		return false
	}

	val := new(big.Int)
	for i := 0; i < len(encoded); i++ {
		digit, ok := base62Digit(encoded[i])
		if !ok {
			return false
		}
		val.Mul(val, base62Radix)
		val.Add(val, big.NewInt(digit))
	}
	// Must represent a non-zero 16-byte (128-bit) GUID: 1 <= val < 2^128.
	return val.Sign() > 0 && val.BitLen() <= 128
}

func base62Digit(c byte) (int64, bool) {
	switch {
	case c >= '0' && c <= '9':
		return int64(c - '0'), true
	case c >= 'A' && c <= 'Z':
		return int64(c-'A') + 10, true
	case c >= 'a' && c <= 'z':
		return int64(c-'a') + 36, true
	default:
		return 0, false
	}
}

// HasControlOrC1 reports whether s contains invalid UTF-8, ASCII control characters (0x00-0x1F, 0x7F),
// C1 control characters (U+0080-U+009F), or Unicode line/paragraph separators (U+2028, U+2029).
func HasControlOrC1(s string) bool {
	if !utf8.ValidString(s) {
		return true
	}
	for _, r := range s {
		if r <= 0x1F || r == 0x7F || (r >= 0x80 && r <= 0x9F) || r == 0x2028 || r == 0x2029 {
			return true
		}
	}
	return false
}

// ValidateAPIKey validates a Paymos Merchant API key prefix, character set, and length.
// Only pk_live_*, pk_test_*, rk_live_*, and rk_test_* keys are accepted.
func ValidateAPIKey(apiKey string) (KeyMetadata, error) {
	if apiKey == "" {
		return KeyMetadata{}, errors.New("API key is required")
	}
	if len(apiKey) > maxAPIKeyBytes {
		return KeyMetadata{}, errors.New("API key exceeds maximum length")
	}
	if HasControlOrC1(apiKey) {
		return KeyMetadata{}, errors.New("API key must not contain control characters")
	}
	if strings.TrimSpace(apiKey) != apiKey {
		return KeyMetadata{}, errors.New("API key must not contain leading or trailing whitespace")
	}
	for i := 0; i < len(apiKey); i++ {
		b := apiKey[i]
		if b <= 0x20 || b >= 0x7F || b == ':' {
			return KeyMetadata{}, errors.New("API key must contain printable ASCII without whitespace or colons")
		}
	}

	lower := strings.ToLower(apiKey)
	if strings.HasPrefix(lower, "wgt_") {
		return KeyMetadata{}, errors.New("widget tokens (wgt_*) cannot be used for Merchant API HMAC authentication")
	}
	if strings.HasPrefix(lower, "sk_") {
		return KeyMetadata{}, errors.New("API secret (sk_*) was provided where an API key (pk_* or rk_*) is required")
	}
	if strings.HasPrefix(lower, "whsec_") {
		return KeyMetadata{}, errors.New("webhook signing secret (whsec_*) cannot be used as a Merchant API key")
	}

	var (
		meta   KeyMetadata
		suffix string
	)
	switch {
	case strings.HasPrefix(apiKey, "pk_live_"):
		meta = KeyMetadata{Role: KeyRolePayment, Env: KeyEnvLive}
		suffix = apiKey[len("pk_live_"):]
	case strings.HasPrefix(apiKey, "pk_test_"):
		meta = KeyMetadata{Role: KeyRolePayment, Env: KeyEnvTest}
		suffix = apiKey[len("pk_test_"):]
	case strings.HasPrefix(apiKey, "rk_live_"):
		meta = KeyMetadata{Role: KeyRolePayout, Env: KeyEnvLive}
		suffix = apiKey[len("rk_live_"):]
	case strings.HasPrefix(apiKey, "rk_test_"):
		meta = KeyMetadata{Role: KeyRolePayout, Env: KeyEnvTest}
		suffix = apiKey[len("rk_test_"):]
	default:
		return KeyMetadata{}, errors.New("API key must use a canonical Paymos prefix: pk_live_, pk_test_, rk_live_, or rk_test_")
	}

	if len(suffix) == 0 {
		return KeyMetadata{}, errors.New("API key must include key material after its prefix")
	}
	for i := 0; i < len(suffix); i++ {
		b := suffix[i]
		ok := (b >= 'A' && b <= 'Z') ||
			(b >= 'a' && b <= 'z') ||
			(b >= '0' && b <= '9') ||
			b == '_' || b == '-' || b == '.'
		if !ok {
			return KeyMetadata{}, errors.New("API key suffix contains invalid characters")
		}
	}
	return meta, nil
}

// ValidateAPISecret validates a Paymos Merchant API secret and returns its detected environment.
func ValidateAPISecret(apiSecret string) (KeyEnv, error) {
	if apiSecret == "" {
		return KeyEnvUnknown, errors.New("API secret is required")
	}
	if len(apiSecret) > maxAPISecretBytes {
		return KeyEnvUnknown, errors.New("API secret exceeds maximum length")
	}
	if HasControlOrC1(apiSecret) {
		return KeyEnvUnknown, errors.New("API secret must not contain control characters")
	}
	if strings.TrimSpace(apiSecret) != apiSecret {
		return KeyEnvUnknown, errors.New("API secret must not contain leading or trailing whitespace")
	}

	lower := strings.ToLower(apiSecret)
	switch {
	case strings.HasPrefix(lower, "wgt_"):
		return KeyEnvUnknown, errors.New("widget tokens (wgt_*) cannot be used as an API secret")
	case strings.HasPrefix(lower, "pk_live_"), strings.HasPrefix(lower, "pk_test_"),
		strings.HasPrefix(lower, "rk_live_"), strings.HasPrefix(lower, "rk_test_"):
		return KeyEnvUnknown, errors.New("API key was provided where an API secret is required")
	case strings.HasPrefix(lower, "whsec_"):
		return KeyEnvUnknown, errors.New("webhook signing secret (whsec_*) cannot be used as an API secret")
	case strings.HasPrefix(lower, "sk_live_"):
		if !strings.HasPrefix(apiSecret, "sk_live_") {
			return KeyEnvUnknown, errors.New("API secret prefix must be lowercase sk_live_")
		}
		if len(apiSecret) == len("sk_live_") {
			return KeyEnvUnknown, errors.New("API secret must include secret material after sk_live_")
		}
		return KeyEnvLive, nil
	case strings.HasPrefix(lower, "sk_test_"):
		if !strings.HasPrefix(apiSecret, "sk_test_") {
			return KeyEnvUnknown, errors.New("API secret prefix must be lowercase sk_test_")
		}
		if len(apiSecret) == len("sk_test_") {
			return KeyEnvUnknown, errors.New("API secret must include secret material after sk_test_")
		}
		return KeyEnvTest, nil
	case strings.HasPrefix(lower, "sk_"):
		return KeyEnvUnknown, errors.New("API secret prefix must be sk_live_ or sk_test_")
	default:
		return KeyEnvUnknown, nil
	}
}

// ValidateCredentials validates an API key and secret pair, rejecting invalid prefixes,
// control characters, and live/test environment mismatches.
func ValidateCredentials(apiKey, apiSecret string) (KeyMetadata, error) {
	meta, err := ValidateAPIKey(apiKey)
	if err != nil {
		return KeyMetadata{}, err
	}
	secretEnv, err := ValidateAPISecret(apiSecret)
	if err != nil {
		return KeyMetadata{}, err
	}
	if secretEnv != KeyEnvUnknown && secretEnv != meta.Env {
		return KeyMetadata{}, fmt.Errorf("API key environment (%s) does not match API secret environment (%s)", meta.Env, secretEnv)
	}
	return meta, nil
}

// ValidateResourceID validates an opaque Paymos resource identifier used in URL path segments.
func ValidateResourceID(id, field string) error {
	if id == "" {
		return fmt.Errorf("%s is required", field)
	}
	if len(id) > 128 {
		return fmt.Errorf("%s exceeds maximum length of 128 characters", field)
	}
	if HasControlOrC1(id) {
		return fmt.Errorf("%s must not contain control characters", field)
	}
	for i := 0; i < len(id); i++ {
		b := id[i]
		ok := (b >= 'A' && b <= 'Z') ||
			(b >= 'a' && b <= 'z') ||
			(b >= '0' && b <= '9') ||
			b == '_' || b == '-'
		if !ok {
			return fmt.Errorf("%s contains invalid characters", field)
		}
	}
	return nil
}

// ValidateProjectID validates a prefixed Paymos project identifier (prj_<22-char-base62-guid>).
func ValidateProjectID(id string) error {
	if !IsValidPrefixedID(id, PrefixProject) {
		return errors.New("project_id must use the canonical prj_<22-char-base62> format")
	}
	return nil
}

// ValidatePaymosCheckoutURL strictly validates a hosted checkout/payment URL against the
// Paymos allowlist: https://paymos.io or https://*.paymos.io with a non-empty path.
func ValidatePaymosCheckoutURL(raw string) error {
	if raw == "" {
		return errors.New("checkout URL is required")
	}
	if len(raw) > maxCheckoutURLLen {
		return errors.New("checkout URL exceeds maximum length")
	}
	if HasControlOrC1(raw) {
		return errors.New("checkout URL must not contain control characters")
	}
	for i := 0; i < len(raw); i++ {
		b := raw[i]
		if b <= 0x20 || b >= 0x7F || b == '\\' || b == '<' || b == '>' || b == '"' || b == '\'' || b == '`' {
			return errors.New("checkout URL contains disallowed characters")
		}
	}

	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("checkout URL is malformed")
	}
	if u.Scheme != "https" {
		return errors.New("checkout URL must use https://")
	}
	if u.User != nil {
		return errors.New("checkout URL must not contain embedded credentials")
	}
	if u.Opaque != "" || u.Host == "" {
		return errors.New("checkout URL must include a valid host")
	}
	if strings.ContainsAny(u.Host, ":[]") {
		return errors.New("checkout URL must not specify a custom port or IPv6 literal")
	}

	host := strings.ToLower(u.Host)
	if !isValidDNSName(host) {
		return errors.New("checkout URL hostname is invalid")
	}
	if host != "paymos.io" && !strings.HasSuffix(host, ".paymos.io") {
		return errors.New("checkout URL host must be paymos.io or a *.paymos.io subdomain")
	}
	if strings.Trim(u.Path, "/") == "" {
		return errors.New("checkout URL must include a non-empty path")
	}
	if strings.Contains(u.Path, "//") {
		return errors.New("checkout URL path must not contain empty segments")
	}
	if err := checkEncodedPathSafety(u.EscapedPath()); err != nil {
		return fmt.Errorf("checkout URL path is unsafe: %w", err)
	}
	if u.RawQuery != "" {
		if err := validateQueryPercentEncoding(u.RawQuery); err != nil {
			return fmt.Errorf("checkout URL query is unsafe: %w", err)
		}
	}
	if frag := u.EscapedFragment(); frag != "" {
		if err := validateQueryPercentEncoding(frag); err != nil {
			return fmt.Errorf("checkout URL fragment is unsafe: %w", err)
		}
	}
	return nil
}

func isValidDNSName(host string) bool {
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	if host[0] == '.' || host[len(host)-1] == '.' || strings.Contains(host, "..") {
		return false
	}
	if net.ParseIP(host) != nil {
		return false
	}
	labels := strings.Split(host, ".")
	allNumeric := true
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		labelNumeric := true
		for i := 0; i < len(label); i++ {
			b := label[i]
			isDigit := b >= '0' && b <= '9'
			isLower := b >= 'a' && b <= 'z'
			if !isDigit && !isLower && b != '-' {
				return false
			}
			if !isDigit {
				labelNumeric = false
			}
		}
		if !labelNumeric {
			allNumeric = false
		}
	}
	return !allNumeric
}

// ValidateTimeoutSeconds validates timeout seconds within [MinTimeoutSeconds, MaxTimeoutSeconds].
func ValidateTimeoutSeconds(seconds int) error {
	if seconds < MinTimeoutSeconds || seconds > MaxTimeoutSeconds {
		return fmt.Errorf("timeout_seconds must be between %d and %d", MinTimeoutSeconds, MaxTimeoutSeconds)
	}
	return nil
}

// ValidateMaxPages validates max_pages within [MinMaxPages, MaxMaxPages].
func ValidateMaxPages(pages int) error {
	if pages < MinMaxPages || pages > MaxMaxPages {
		return fmt.Errorf("max_pages must be between %d and %d", MinMaxPages, MaxMaxPages)
	}
	return nil
}

// ParseStrictInt64 parses a canonical base-10 non-negative integer string without spaces or signs.
func ParseStrictInt64(raw string) (int64, bool) {
	if len(raw) == 0 || len(raw) > 19 {
		return 0, false
	}
	if len(raw) > 1 && raw[0] == '0' {
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v < 0 {
		return 0, false
	}
	return v, true
}
