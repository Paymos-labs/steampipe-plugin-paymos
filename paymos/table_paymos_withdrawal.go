package paymos

import (
	"context"

	paymosapi "github.com/Paymos-labs/steampipe-plugin-paymos/internal/paymos"
	"github.com/turbot/steampipe-plugin-sdk/v6/grpc/proto"
	"github.com/turbot/steampipe-plugin-sdk/v6/plugin"
	"github.com/turbot/steampipe-plugin-sdk/v6/plugin/transform"
)

type withdrawalRow struct {
	paymosapi.Withdrawal
	HasDetail bool
}

func tablePaymosWithdrawal(_ context.Context) *plugin.Table {
	return &plugin.Table{
		Name:        "paymos_withdrawal",
		Description: "Paymos merchant payouts and withdrawals (GET /v1/withdrawals and GET /v1/withdrawals/{id}; requires a Payout rk_live_* or rk_test_* key).",
		List: &plugin.ListConfig{
			Hydrate: listWithdrawals,
			KeyColumns: []*plugin.KeyColumn{
				{Name: "status", Operators: []string{"="}, Require: plugin.Optional},
				{Name: "external_order_id", Operators: []string{"="}, Require: plugin.Optional},
				{Name: "created_at", Operators: []string{"=", ">", ">=", "<", "<="}, Require: plugin.Optional},
			},
		},
		Get: &plugin.GetConfig{
			Hydrate:    getWithdrawal,
			KeyColumns: plugin.SingleColumn("withdrawal_id"),
			IgnoreConfig: &plugin.IgnoreConfig{
				ShouldIgnoreErrorFunc: isNotFoundError,
			},
		},
		HydrateConfig: []plugin.HydrateConfig{
			{
				Func: hydrateWithdrawalDetail,
				Tags: map[string]string{
					"paymos_scope": detailHydrationScopeTag,
				},
			},
		},
		Columns: []*plugin.Column{
			{
				Name:        "withdrawal_id",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("WithdrawalID"),
				Description: "Unique Paymos withdrawal identifier (wdr_*).",
			},
			{
				Name:        "external_order_id",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("ExternalOrderID"),
				Description: "Merchant-supplied idempotent payout identifier.",
			},
			{
				Name:        "status",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("Status"),
				Description: "Canonical withdrawal status (created, pending_review, signed, cancelling, completed, failed, cancelled).",
			},
			{
				Name:        "is_final",
				Type:        proto.ColumnType_BOOL,
				Transform:   transform.FromField("IsFinal"),
				Description: "True when the withdrawal has reached a terminal status.",
			},
			{
				Name:        "is_test",
				Type:        proto.ColumnType_BOOL,
				Transform:   transform.FromField("IsTest"),
				Description: "True when the withdrawal belongs to the Sandbox environment.",
			},
			{
				Name:        "amount",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("Amount"),
				Description: "Exact lossless decimal withdrawal amount string.",
			},
			{
				Name:        "amount_numeric",
				Type:        proto.ColumnType_DOUBLE,
				Transform:   transform.FromField("Amount").Transform(decimalStringToFloat),
				Description: "Numeric floating-point representation of the withdrawal amount.",
			},
			{
				Name:        "fee",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("Fee"),
				Description: "Disclosed subsidised network fee amount string (Paymos charges 0% Paymos withdrawal commission).",
			},
			{
				Name:        "currency",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("Currency"),
				Description: "Payout asset symbol (USDT, USDC, USD1, DAI, or gold-backed XAUT).",
			},
			{
				Name:        "network",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("Network"),
				Description: "Destination blockchain payout network code (one of 11 withdrawal networks).",
			},
			{
				Name:        "destination_address",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("DestinationAddress"),
				Description: "Recipient blockchain address for the payout.",
			},
			{
				Name:        "tx_hash",
				Type:        proto.ColumnType_STRING,
				Hydrate:     hydrateWithdrawalDetail,
				Transform:   transform.FromField("TxHash"),
				Description: "On-chain transaction hash once completed (lazily hydrated via GET /v1/withdrawals/{id} when selected on list queries).",
			},
			{
				Name:        "explorer_url",
				Type:        proto.ColumnType_STRING,
				Hydrate:     hydrateWithdrawalDetail,
				Transform:   transform.FromField("ExplorerURL"),
				Description: "Public blockchain explorer URL once completed (lazily hydrated via GET /v1/withdrawals/{id} when selected on list queries).",
			},
			{
				Name:        "created_at",
				Type:        proto.ColumnType_TIMESTAMP,
				Transform:   transform.FromField("CreatedAt").Transform(unixSecondsToTime),
				Description: "UTC timestamp when the withdrawal was created.",
			},
			{
				Name:        "completed_at",
				Type:        proto.ColumnType_TIMESTAMP,
				Transform:   transform.FromField("CompletedAt").Transform(unixSecondsToTime),
				Description: "UTC timestamp when the withdrawal completed on-chain.",
			},
			{
				Name:        "failed_at",
				Type:        proto.ColumnType_TIMESTAMP,
				Transform:   transform.FromField("FailedAt").Transform(unixSecondsToTime),
				Description: "UTC timestamp when the withdrawal failed.",
			},
			{
				Name:        "cancelled_at",
				Type:        proto.ColumnType_TIMESTAMP,
				Transform:   transform.FromField("CancelledAt").Transform(unixSecondsToTime),
				Description: "UTC timestamp when the withdrawal was cancelled.",
			},
		},
	}
}

func listWithdrawals(ctx context.Context, d *plugin.QueryData, _ *plugin.HydrateData) (interface{}, error) {
	unlock := lockQueryExecution(d)
	defer unlock()

	if !hasRowsRemaining(ctx, d) {
		return nil, nil
	}

	statuses, emptyStatus := filterCanonicalStatuses(d, paymosapi.IsValidWithdrawalStatus)
	if emptyStatus {
		return nil, nil
	}

	externalOrderID, hasExtOrder, emptyExtOrder := extractExactStringQual(d, "external_order_id")
	if emptyExtOrder {
		return nil, nil
	}
	if hasExtOrder && (len(externalOrderID) > 128 || paymosapi.HasControlOrC1(externalOrderID)) {
		return nil, nil
	}

	createdFrom, createdTo, emptyRange := extractUnixTimeBounds(d, "created_at")
	if emptyRange {
		return nil, nil
	}

	client, maxPages, err := getPayoutClient(ctx, d)
	if err != nil {
		logError(ctx, "paymos_withdrawal.listWithdrawals", "connection_error", err)
		return nil, err
	}

	opts := paymosapi.ListWithdrawalsOptions{
		Statuses:        statuses,
		ExternalOrderID: externalOrderID,
		CreatedFrom:     createdFrom,
		CreatedTo:       createdTo,
	}

	guard := paymosapi.NewCursorGuard(maxPages)
	for {
		limit := pageLimit(ctx, d)
		if limit == 0 {
			break
		}
		opts.Limit = limit

		page, err := client.ListWithdrawals(ctx, opts)
		if err != nil {
			err = sanitizeError(err)
			logError(ctx, "paymos_withdrawal.listWithdrawals", "api_error", err)
			return nil, err
		}

		for i := range page.Items {
			d.StreamListItem(ctx, &withdrawalRow{
				Withdrawal: page.Items[i],
				HasDetail:  false,
			})
			if !hasRowsRemaining(ctx, d) {
				return nil, nil
			}
		}

		nextCursor, cont, err := guard.Next(page.NextCursor)
		if err != nil {
			err = sanitizeError(err)
			logError(ctx, "paymos_withdrawal.listWithdrawals", "pagination_error", err)
			return nil, err
		}
		if !cont {
			break
		}
		opts.Cursor = nextCursor
	}

	return nil, nil
}

func getWithdrawal(ctx context.Context, d *plugin.QueryData, _ *plugin.HydrateData) (interface{}, error) {
	id, present, empty := extractExactStringQual(d, "withdrawal_id")
	if !present || empty || !paymosapi.IsValidPrefixedID(id, paymosapi.PrefixWithdrawal) {
		return nil, nil
	}

	client, _, err := getPayoutClient(ctx, d)
	if err != nil {
		logError(ctx, "paymos_withdrawal.getWithdrawal", "connection_error", err)
		return nil, err
	}

	w, err := client.GetWithdrawal(ctx, id)
	if err != nil {
		err = sanitizeError(err)
		logError(ctx, "paymos_withdrawal.getWithdrawal", "api_error", err)
		return nil, err
	}

	return &withdrawalRow{
		Withdrawal: w,
		HasDetail:  true,
	}, nil
}

func hydrateWithdrawalDetail(ctx context.Context, d *plugin.QueryData, h *plugin.HydrateData) (interface{}, error) {
	if h == nil || h.Item == nil {
		return nil, nil
	}
	row, ok := h.Item.(*withdrawalRow)
	if !ok || row == nil {
		return nil, nil
	}
	// Short-circuit if already hydrated by Get or if the withdrawal is not completed.
	if row.HasDetail || row.Status != "completed" {
		return row, nil
	}
	if !paymosapi.IsValidPrefixedID(row.WithdrawalID, paymosapi.PrefixWithdrawal) {
		return row, nil
	}

	client, _, err := getPayoutClient(ctx, d)
	if err != nil {
		logError(ctx, "paymos_withdrawal.hydrateWithdrawalDetail", "connection_error", err)
		return nil, err
	}

	w, err := client.GetWithdrawal(ctx, row.WithdrawalID)
	if err != nil {
		if paymosapi.IsNotFoundError(err) {
			return row, nil
		}
		err = sanitizeError(err)
		logError(ctx, "paymos_withdrawal.hydrateWithdrawalDetail", "api_error", err)
		return nil, err
	}

	return &withdrawalRow{
		Withdrawal: w,
		HasDetail:  true,
	}, nil
}
