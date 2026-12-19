package paymos

import (
	"context"

	paymosapi "github.com/Paymos-labs/steampipe-plugin-paymos/internal/paymos"
	"github.com/turbot/steampipe-plugin-sdk/v6/grpc/proto"
	"github.com/turbot/steampipe-plugin-sdk/v6/plugin"
	"github.com/turbot/steampipe-plugin-sdk/v6/plugin/transform"
)

type balanceRow struct {
	Currency        string
	AssetType       string
	Available       string
	InvoiceDecimals *int
	Environment     string
}

func tablePaymosBalance(_ context.Context) *plugin.Table {
	return &plugin.Table{
		Name:        "paymos_balance",
		Description: "Available merchant ledger balances per asset (GET /v1/balances; requires a Payout rk_live_* or rk_test_* key).",
		List: &plugin.ListConfig{
			Hydrate: listBalances,
		},
		Columns: []*plugin.Column{
			{
				Name:        "currency",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("Currency"),
				Description: "Asset symbol (4 stablecoins: USDT, USDC, USD1, DAI; or gold-backed XAUT).",
			},
			{
				Name:        "asset_type",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("AssetType"),
				Description: "Asset category: 'stablecoin' for USDT/USDC/USD1/DAI, 'gold_backed' for XAUT, or 'other'.",
			},
			{
				Name:        "available",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("Available"),
				Description: "Exact lossless decimal string of the available merchant ledger balance.",
			},
			{
				Name:        "available_numeric",
				Type:        proto.ColumnType_DOUBLE,
				Transform:   transform.FromField("Available").Transform(decimalStringToFloat),
				Description: "Numeric floating-point representation of the available balance for SQL sorting and aggregation.",
			},
			{
				Name:        "invoice_decimals",
				Type:        proto.ColumnType_INT,
				Transform:   transform.FromField("InvoiceDecimals"),
				Description: "Canonical Paymos invoice decimal places (2 for stablecoins, 6 for gold-backed XAUT, NULL for unrecognized future assets).",
			},
			{
				Name:        "environment",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("Environment"),
				Description: "Credential environment derived from the Payout API key prefix ('live' or 'test').",
			},
		},
	}
}

func listBalances(ctx context.Context, d *plugin.QueryData, _ *plugin.HydrateData) (interface{}, error) {
	if !hasRowsRemaining(ctx, d) {
		return nil, nil
	}

	client, _, err := getPayoutClient(ctx, d)
	if err != nil {
		logError(ctx, "paymos_balance.listBalances", "connection_error", err)
		return nil, err
	}

	balances, err := client.GetBalances(ctx)
	if err != nil {
		err = sanitizeError(err)
		logError(ctx, "paymos_balance.listBalances", "api_error", err)
		return nil, err
	}

	env := string(client.KeyMeta().Env)
	for _, bal := range balances {
		var decimals *int
		if dec, ok := paymosapi.CryptoAssetDecimals[bal.Currency]; ok {
			v := dec
			decimals = &v
		}
		d.StreamListItem(ctx, &balanceRow{
			Currency:        bal.Currency,
			AssetType:       paymosapi.AssetClass(bal.Currency),
			Available:       bal.Available,
			InvoiceDecimals: decimals,
			Environment:     env,
		})
		if !hasRowsRemaining(ctx, d) {
			break
		}
	}

	return nil, nil
}
