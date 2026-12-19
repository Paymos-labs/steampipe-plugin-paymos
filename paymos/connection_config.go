package paymos

import (
	"errors"
	"fmt"
	"os"
	"time"

	paymosapi "github.com/Paymos-labs/steampipe-plugin-paymos/internal/paymos"
	"github.com/turbot/steampipe-plugin-sdk/v6/plugin"
)

const (
	envAPIKey          = "PAYMOS_API_KEY"
	envAPISecret       = "PAYMOS_API_SECRET"
	envPayoutAPIKey    = "PAYMOS_PAYOUT_API_KEY"
	envPayoutAPISecret = "PAYMOS_PAYOUT_API_SECRET"
)

type paymosConfig struct {
	APIKey          *string `hcl:"api_key"`
	APISecret       *string `hcl:"api_secret"`
	PayoutAPIKey    *string `hcl:"payout_api_key"`
	PayoutAPISecret *string `hcl:"payout_api_secret"`
	BaseURL         *string `hcl:"base_url"`
	TimeoutSeconds  *int    `hcl:"timeout_seconds"`
	MaxPages        *int    `hcl:"max_pages"`
}

// ConfigInstance returns a new empty connection configuration struct for HCL decoding.
func ConfigInstance() interface{} {
	return &paymosConfig{}
}

// GetConfig retrieves and casts the Paymos connection config from a Steampipe connection.
func GetConfig(connection *plugin.Connection) paymosConfig {
	if connection == nil {
		return paymosConfig{}
	}
	raw := connection.GetConfig()
	if raw == nil {
		return paymosConfig{}
	}
	switch cfg := raw.(type) {
	case paymosConfig:
		return cfg
	case *paymosConfig:
		if cfg != nil {
			return *cfg
		}
	}
	return paymosConfig{}
}

type resolvedConfig struct {
	apiKey            string
	apiSecret         string
	paymentPartialErr error

	payoutAPIKey     string
	payoutAPISecret  string
	payoutPartialErr error

	baseURL  string
	timeout  time.Duration
	maxPages int
}

// resolveConfig resolves HCL connection fields with atomic single-source credential pair
// resolution and fail-closed validation (no whitespace trimming on credentials or base_url).
func resolveConfig(cfg paymosConfig) (resolvedConfig, error) {
	var r resolvedConfig

	// Payment credential pair: if either field is set in HCL, require both from HCL
	// without falling back to ambient environment variables.
	if cfg.APIKey != nil || cfg.APISecret != nil {
		if cfg.APIKey == nil || cfg.APISecret == nil {
			r.paymentPartialErr = errors.New("api_key and api_secret must both be set together in paymos.spc (partial HCL config cannot mix with environment variables)")
		} else {
			r.apiKey = *cfg.APIKey
			r.apiSecret = *cfg.APISecret
		}
	} else {
		r.apiKey = os.Getenv(envAPIKey)
		r.apiSecret = os.Getenv(envAPISecret)
	}

	// Payout credential pair: same atomic single-source guarantee.
	if cfg.PayoutAPIKey != nil || cfg.PayoutAPISecret != nil {
		if cfg.PayoutAPIKey == nil || cfg.PayoutAPISecret == nil {
			r.payoutPartialErr = errors.New("payout_api_key and payout_api_secret must both be set together in paymos.spc (partial HCL config cannot mix with environment variables)")
		} else {
			r.payoutAPIKey = *cfg.PayoutAPIKey
			r.payoutAPISecret = *cfg.PayoutAPISecret
		}
	} else {
		r.payoutAPIKey = os.Getenv(envPayoutAPIKey)
		r.payoutAPISecret = os.Getenv(envPayoutAPISecret)
	}

	r.baseURL = paymosapi.CanonicalAPIBaseURL
	if cfg.BaseURL != nil {
		validated, err := paymosapi.ValidateProductionBaseURL(*cfg.BaseURL)
		if err != nil {
			return resolvedConfig{}, err
		}
		r.baseURL = validated
	}

	timeoutSeconds := paymosapi.DefaultTimeoutSeconds
	if cfg.TimeoutSeconds != nil {
		if err := paymosapi.ValidateTimeoutSeconds(*cfg.TimeoutSeconds); err != nil {
			return resolvedConfig{}, err
		}
		timeoutSeconds = *cfg.TimeoutSeconds
	}
	r.timeout = time.Duration(timeoutSeconds) * time.Second

	maxPages := paymosapi.DefaultMaxPages
	if cfg.MaxPages != nil {
		if err := paymosapi.ValidateMaxPages(*cfg.MaxPages); err != nil {
			return resolvedConfig{}, err
		}
		maxPages = *cfg.MaxPages
	}
	r.maxPages = maxPages

	return r, nil
}

func (r resolvedConfig) paymentCredentials() (string, string, error) {
	if r.paymentPartialErr != nil {
		return "", "", r.paymentPartialErr
	}
	if r.apiKey == "" || r.apiSecret == "" {
		return "", "", errors.New("Paymos Payment API credentials are required: set api_key and api_secret in paymos.spc or PAYMOS_API_KEY and PAYMOS_API_SECRET environment variables (pk_live_* or pk_test_*)")
	}
	meta, err := paymosapi.ValidateCredentials(r.apiKey, r.apiSecret)
	if err != nil {
		return "", "", err
	}
	if meta.Role != paymosapi.KeyRolePayment {
		return "", "", fmt.Errorf("this table requires a Paymos Payment key (pk_live_* or pk_test_*), got a Payout key (rk_*)")
	}
	return r.apiKey, r.apiSecret, nil
}

func (r resolvedConfig) payoutCredentials() (string, string, error) {
	if r.payoutPartialErr != nil {
		return "", "", r.payoutPartialErr
	}
	key := r.payoutAPIKey
	secret := r.payoutAPISecret
	if key == "" && secret == "" && r.paymentPartialErr == nil && r.apiKey != "" {
		// Allow a dedicated payout-only connection that places rk_* in api_key,
		// while still rejecting pk_* with a clear scope error.
		key = r.apiKey
		secret = r.apiSecret
	}
	if key == "" || secret == "" {
		return "", "", errors.New("Paymos Payout API credentials are required: set payout_api_key and payout_api_secret in paymos.spc or PAYMOS_PAYOUT_API_KEY and PAYMOS_PAYOUT_API_SECRET environment variables (rk_live_* or rk_test_*)")
	}
	meta, err := paymosapi.ValidateCredentials(key, secret)
	if err != nil {
		return "", "", err
	}
	if meta.Role != paymosapi.KeyRolePayout {
		return "", "", fmt.Errorf("this table requires a Paymos Payout key (rk_live_* or rk_test_*), got a Payment key (pk_*): configure payout_api_key/payout_api_secret or PAYMOS_PAYOUT_API_KEY/PAYMOS_PAYOUT_API_SECRET")
	}
	return key, secret, nil
}
