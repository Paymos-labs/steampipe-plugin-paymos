package paymos

import (
	"context"

	"github.com/turbot/steampipe-plugin-sdk/v6/plugin"
	"github.com/turbot/steampipe-plugin-sdk/v6/plugin/transform"
	"github.com/turbot/steampipe-plugin-sdk/v6/rate_limiter"
)

const detailHydrationScopeTag = "detail_hydration"

// Plugin returns the Steampipe plugin definition for the Paymos Merchant API.
func Plugin(ctx context.Context) *plugin.Plugin {
	p := &plugin.Plugin{
		Name: "steampipe-plugin-paymos",
		ConnectionConfigSchema: &plugin.ConnectionConfigSchema{
			NewInstance: ConfigInstance,
		},
		DefaultTransform: transform.FromGo().NullIfZero(),
		RateLimiters: []*rate_limiter.Definition{
			{
				Name:           "paymos_detail_hydration",
				MaxConcurrency: 8,
				Scope: []string{
					rate_limiter.RateLimiterScopeConnection,
					rate_limiter.RateLimiterScopeFunction,
				},
				Where: "paymos_scope = '" + detailHydrationScopeTag + "'",
			},
		},
		TableMap: map[string]*plugin.Table{
			"paymos_balance":         tablePaymosBalance(ctx),
			"paymos_invoice":         tablePaymosInvoice(ctx),
			"paymos_payment_channel": tablePaymosPaymentChannel(ctx),
			"paymos_refund":          tablePaymosRefund(ctx),
			"paymos_server_time":     tablePaymosServerTime(ctx),
			"paymos_withdrawal":      tablePaymosWithdrawal(ctx),
		},
	}
	return p
}
