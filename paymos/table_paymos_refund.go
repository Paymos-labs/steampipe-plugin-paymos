package paymos

import (
	"context"

	paymosapi "github.com/Paymos-labs/steampipe-plugin-paymos/internal/paymos"
	"github.com/turbot/steampipe-plugin-sdk/v6/grpc/proto"
	"github.com/turbot/steampipe-plugin-sdk/v6/plugin"
	"github.com/turbot/steampipe-plugin-sdk/v6/plugin/transform"
)

func tablePaymosRefund(_ context.Context) *plugin.Table {
	return &plugin.Table{
		Name:        "paymos_refund",
		Description: "Paymos server-calculated invoice refunds (GET /v1/refunds and GET /v1/refunds/{id}; requires a Payment pk_live_* or pk_test_* key).",
		List: &plugin.ListConfig{
			Hydrate: listRefunds,
			KeyColumns: []*plugin.KeyColumn{
				{Name: "invoice_id", Operators: []string{"="}, Require: plugin.Optional},
				{Name: "status", Operators: []string{"="}, Require: plugin.Optional},
				{Name: "created_at", Operators: []string{"=", ">", ">=", "<", "<="}, Require: plugin.Optional},
			},
		},
		Get: &plugin.GetConfig{
			Hydrate:    getRefund,
			KeyColumns: plugin.SingleColumn("withdrawal_id"),
			IgnoreConfig: &plugin.IgnoreConfig{
				ShouldIgnoreErrorFunc: isNotFoundError,
			},
		},
		Columns: []*plugin.Column{
			{
				Name:        "withdrawal_id",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("WithdrawalID"),
				Description: "Unique refund identifier (shares the withdrawal_id namespace, wdr_*).",
			},
			{
				Name:        "invoice_id",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("InvoiceID"),
				Description: "Source Paymos invoice identifier being refunded (inv_*).",
			},
			{
				Name:        "project_id",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("ProjectID"),
				Description: "Project identifier owning the refunded invoice (prj_*).",
			},
			{
				Name:        "external_order_id",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("ExternalOrderID"),
				Description: "Merchant-supplied idempotent refund order identifier.",
			},
			{
				Name:        "type",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("Type"),
				Description: "Record classification returned by the API (typically 'refund').",
			},
			{
				Name:        "mode",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("Mode"),
				Description: "Server-calculated refund mode ('full' or 'overpayment').",
			},
			{
				Name:        "status",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("Status"),
				Description: "Canonical refund status (created, pending_review, signed, cancelling, completed, failed, cancelled).",
			},
			{
				Name:        "is_final",
				Type:        proto.ColumnType_BOOL,
				Transform:   transform.FromField("IsFinal"),
				Description: "True when the refund has reached a terminal status.",
			},
			{
				Name:        "is_test",
				Type:        proto.ColumnType_BOOL,
				Transform:   transform.FromField("IsTest"),
				Description: "True when the refund belongs to the Sandbox environment.",
			},
			{
				Name:        "amount",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("Amount"),
				Description: "Exact lossless server-calculated decimal refund amount string.",
			},
			{
				Name:        "amount_numeric",
				Type:        proto.ColumnType_DOUBLE,
				Transform:   transform.FromField("Amount").Transform(decimalStringToFloat),
				Description: "Numeric floating-point representation of the refund amount.",
			},
			{
				Name:        "fee",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("Fee"),
				Description: "Network fee string associated with the refund payout, when present.",
			},
			{
				Name:        "currency",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("Currency"),
				Description: "Refunded crypto asset symbol.",
			},
			{
				Name:        "network",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("Network"),
				Description: "Blockchain network code for the refund transfer.",
			},
			{
				Name:        "destination_address",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("DestinationAddress"),
				Description: "Refund recipient address (resolved by Paymos from the first invoice sender).",
			},
			{
				Name:        "first_sender",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("FirstSender"),
				Description: "Sender address of the first saved incoming invoice transfer.",
			},
			{
				Name:        "tx_hash",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("TxHash"),
				Description: "On-chain refund transaction hash once broadcast.",
			},
			{
				Name:        "explorer_url",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("ExplorerURL"),
				Description: "Public blockchain explorer URL for the refund transaction.",
			},
			{
				Name:        "created_at",
				Type:        proto.ColumnType_TIMESTAMP,
				Transform:   transform.FromField("CreatedAt").Transform(unixSecondsToTime),
				Description: "UTC timestamp when the refund was created.",
			},
			{
				Name:        "completed_at",
				Type:        proto.ColumnType_TIMESTAMP,
				Transform:   transform.FromField("CompletedAt").Transform(unixSecondsToTime),
				Description: "UTC timestamp when the refund completed on-chain.",
			},
			{
				Name:        "failed_at",
				Type:        proto.ColumnType_TIMESTAMP,
				Transform:   transform.FromField("FailedAt").Transform(unixSecondsToTime),
				Description: "UTC timestamp when the refund failed.",
			},
			{
				Name:        "cancelled_at",
				Type:        proto.ColumnType_TIMESTAMP,
				Transform:   transform.FromField("CancelledAt").Transform(unixSecondsToTime),
				Description: "UTC timestamp when the refund was cancelled.",
			},
		},
	}
}

func listRefunds(ctx context.Context, d *plugin.QueryData, _ *plugin.HydrateData) (interface{}, error) {
	unlock := lockQueryExecution(d)
	defer unlock()

	if !hasRowsRemaining(ctx, d) {
		return nil, nil
	}

	statuses, emptyStatus := filterCanonicalStatuses(d, paymosapi.IsValidWithdrawalStatus)
	if emptyStatus {
		return nil, nil
	}

	invoiceID, hasInvoice, emptyInvoice := extractExactStringQual(d, "invoice_id")
	if emptyInvoice {
		return nil, nil
	}
	if hasInvoice && !paymosapi.IsValidPrefixedID(invoiceID, paymosapi.PrefixInvoice) {
		return nil, nil
	}

	createdFrom, createdTo, emptyRange := extractRFC3339TimeBounds(d, "created_at")
	if emptyRange {
		return nil, nil
	}

	client, maxPages, err := getPaymentClient(ctx, d)
	if err != nil {
		logError(ctx, "paymos_refund.listRefunds", "connection_error", err)
		return nil, err
	}

	opts := paymosapi.ListRefundsOptions{
		InvoiceID:   invoiceID,
		Statuses:    statuses,
		CreatedFrom: createdFrom,
		CreatedTo:   createdTo,
	}

	guard := paymosapi.NewCursorGuard(maxPages)
	for {
		limit := pageLimit(ctx, d)
		if limit == 0 {
			break
		}
		opts.Limit = limit

		page, err := client.ListRefunds(ctx, opts)
		if err != nil {
			err = sanitizeError(err)
			logError(ctx, "paymos_refund.listRefunds", "api_error", err)
			return nil, err
		}

		for i := range page.Items {
			item := page.Items[i]
			d.StreamListItem(ctx, &item)
			if !hasRowsRemaining(ctx, d) {
				return nil, nil
			}
		}

		nextCursor, cont, err := guard.Next(page.NextCursor)
		if err != nil {
			err = sanitizeError(err)
			logError(ctx, "paymos_refund.listRefunds", "pagination_error", err)
			return nil, err
		}
		if !cont {
			break
		}
		opts.Cursor = nextCursor
	}

	return nil, nil
}

func getRefund(ctx context.Context, d *plugin.QueryData, _ *plugin.HydrateData) (interface{}, error) {
	id, present, empty := extractExactStringQual(d, "withdrawal_id")
	if !present || empty || !paymosapi.IsValidPrefixedID(id, paymosapi.PrefixWithdrawal) {
		return nil, nil
	}

	client, _, err := getPaymentClient(ctx, d)
	if err != nil {
		logError(ctx, "paymos_refund.getRefund", "connection_error", err)
		return nil, err
	}

	ref, err := client.GetRefund(ctx, id)
	if err != nil {
		err = sanitizeError(err)
		logError(ctx, "paymos_refund.getRefund", "api_error", err)
		return nil, err
	}

	return &ref, nil
}
