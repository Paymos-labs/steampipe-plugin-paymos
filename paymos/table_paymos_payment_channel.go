package paymos

import (
	"context"

	paymosapi "github.com/Paymos-labs/steampipe-plugin-paymos/internal/paymos"
	"github.com/turbot/steampipe-plugin-sdk/v6/grpc/proto"
	"github.com/turbot/steampipe-plugin-sdk/v6/plugin"
	"github.com/turbot/steampipe-plugin-sdk/v6/plugin/transform"
)

func tablePaymosPaymentChannel(_ context.Context) *plugin.Table {
	return &plugin.Table{
		Name:        "paymos_payment_channel",
		Description: "Permanent multi-network customer deposit channels (GET /v1/payment-channels and GET /v1/payment-channels/{id}; requires a Payment pk_live_* or pk_test_* key).",
		List: &plugin.ListConfig{
			Hydrate: listPaymentChannels,
			KeyColumns: []*plugin.KeyColumn{
				{Name: "status", Operators: []string{"="}, Require: plugin.Optional},
				{Name: "project_id", Operators: []string{"="}, Require: plugin.Optional},
				{Name: "external_id", Operators: []string{"="}, Require: plugin.Optional},
			},
		},
		Get: &plugin.GetConfig{
			Hydrate:    getPaymentChannel,
			KeyColumns: plugin.SingleColumn("id"),
			IgnoreConfig: &plugin.IgnoreConfig{
				ShouldIgnoreErrorFunc: isNotFoundError,
			},
		},
		Columns: []*plugin.Column{
			{
				Name:        "id",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("ID"),
				Description: "Unique Paymos payment channel identifier (pc_*).",
			},
			{
				Name:        "project_id",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("ProjectID"),
				Description: "Project identifier owning the payment channel (prj_*).",
			},
			{
				Name:        "external_id",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("ExternalID"),
				Description: "Merchant-supplied immutable payer identifier.",
			},
			{
				Name:        "status",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("Status"),
				Description: "Canonical payment channel status (active, blocked, provisioning).",
			},
			{
				Name:        "is_accepting_payments",
				Type:        proto.ColumnType_BOOL,
				Transform:   transform.FromField("IsAcceptingPayments"),
				Description: "True when the payment channel is actively accepting incoming deposits.",
			},
			{
				Name:        "is_fully_provisioned",
				Type:        proto.ColumnType_BOOL,
				Transform:   transform.FromField("IsFullyProvisioned"),
				Description: "True when all enabled deposit network addresses have been provisioned.",
			},
			{
				Name:        "is_test",
				Type:        proto.ColumnType_BOOL,
				Transform:   transform.FromField("IsTest"),
				Description: "True when the payment channel belongs to the Sandbox environment.",
			},
			{
				Name:        "applied_fee_percent",
				Type:        proto.ColumnType_DOUBLE,
				Transform:   transform.FromField("AppliedFeePercent"),
				Description: "Applied processing fee percentage on incoming channel deposits.",
			},
			{
				Name:        "customer_fee_percent",
				Type:        proto.ColumnType_INT,
				Transform:   transform.FromField("CustomerFeePercent"),
				Description: "Percentage of the processing fee passed through to the payer (0-100).",
			},
			{
				Name:        "networks",
				Type:        proto.ColumnType_JSON,
				Transform:   transform.FromField("Networks"),
				Description: "Provisioned deposit network rails, permanent addresses, and enabled token minimums.",
			},
			{
				Name:        "created_at",
				Type:        proto.ColumnType_TIMESTAMP,
				Transform:   transform.FromField("CreatedAt").Transform(unixSecondsToTime),
				Description: "UTC timestamp when the payment channel was created.",
			},
			{
				Name:        "updated_at",
				Type:        proto.ColumnType_TIMESTAMP,
				Transform:   transform.FromField("UpdatedAt").Transform(unixSecondsToTime),
				Description: "UTC timestamp when the payment channel was last updated.",
			},
		},
	}
}

func listPaymentChannels(ctx context.Context, d *plugin.QueryData, _ *plugin.HydrateData) (interface{}, error) {
	unlock := lockQueryExecution(d)
	defer unlock()

	if !hasRowsRemaining(ctx, d) {
		return nil, nil
	}

	statuses, emptyStatus := filterCanonicalStatuses(d, paymosapi.IsValidPaymentChannelStatus)
	if emptyStatus {
		return nil, nil
	}

	projectID, hasProject, emptyProject := extractExactStringQual(d, "project_id")
	if emptyProject {
		return nil, nil
	}
	if hasProject && !paymosapi.IsValidPrefixedID(projectID, paymosapi.PrefixProject) {
		return nil, nil
	}

	externalID, hasExtID, emptyExtID := extractExactStringQual(d, "external_id")
	if emptyExtID {
		return nil, nil
	}
	if hasExtID && (len(externalID) > 128 || paymosapi.HasControlOrC1(externalID)) {
		return nil, nil
	}

	client, maxPages, err := getPaymentClient(ctx, d)
	if err != nil {
		logError(ctx, "paymos_payment_channel.listPaymentChannels", "connection_error", err)
		return nil, err
	}

	opts := paymosapi.ListPaymentChannelsOptions{
		Statuses:   statuses,
		ProjectID:  projectID,
		ExternalID: externalID,
	}

	guard := paymosapi.NewCursorGuard(maxPages)
	for {
		limit := pageLimit(ctx, d)
		if limit == 0 {
			break
		}
		opts.Limit = limit

		page, err := client.ListPaymentChannels(ctx, opts)
		if err != nil {
			err = sanitizeError(err)
			logError(ctx, "paymos_payment_channel.listPaymentChannels", "api_error", err)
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
			logError(ctx, "paymos_payment_channel.listPaymentChannels", "pagination_error", err)
			return nil, err
		}
		if !cont {
			break
		}
		opts.Cursor = nextCursor
	}

	return nil, nil
}

func getPaymentChannel(ctx context.Context, d *plugin.QueryData, _ *plugin.HydrateData) (interface{}, error) {
	id, present, empty := extractExactStringQual(d, "id")
	if !present || empty || !paymosapi.IsValidPrefixedID(id, paymosapi.PrefixPaymentChannel) {
		return nil, nil
	}

	client, _, err := getPaymentClient(ctx, d)
	if err != nil {
		logError(ctx, "paymos_payment_channel.getPaymentChannel", "connection_error", err)
		return nil, err
	}

	ch, err := client.GetPaymentChannel(ctx, id)
	if err != nil {
		err = sanitizeError(err)
		logError(ctx, "paymos_payment_channel.getPaymentChannel", "api_error", err)
		return nil, err
	}

	return &ch, nil
}
