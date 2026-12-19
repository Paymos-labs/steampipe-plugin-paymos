package paymos

import (
	"context"

	paymosapi "github.com/Paymos-labs/steampipe-plugin-paymos/internal/paymos"
	"github.com/turbot/steampipe-plugin-sdk/v6/grpc/proto"
	"github.com/turbot/steampipe-plugin-sdk/v6/plugin"
	"github.com/turbot/steampipe-plugin-sdk/v6/plugin/transform"
)

type invoiceRow struct {
	InvoiceID       string
	ProjectID       string
	ExternalOrderID string
	ClientID        *string
	Status          string
	IsFinal         bool
	IsTest          bool
	Amount          string
	Currency        string
	Network         *string
	PaymentURL      string
	CreatedAt       int64
	UpdatedAt       *int64
	ExpiresAt       *int64
	CompletedAt     *int64
	PaidLateAt      *int64

	PaymentCurrency  *string
	PaymentNetwork   *string
	PaymentAddress   *string
	PaymentExpected  *string
	PaymentPaid      *string
	PaymentRemaining *string
	PaymentFee       *string
	PaymentNet       *string
	Payment          *paymosapi.InvoicePayment
	Products         []paymosapi.InvoiceProduct

	HasDetail bool
}

func invoiceRowFromListItem(item paymosapi.InvoiceListItem) *invoiceRow {
	return &invoiceRow{
		InvoiceID:       item.InvoiceID,
		ProjectID:       item.ProjectID,
		ExternalOrderID: item.ExternalOrderID,
		ClientID:        item.ClientID,
		Status:          item.Status,
		IsFinal:         item.IsFinal,
		IsTest:          item.IsTest,
		Amount:          item.Amount,
		Currency:        item.Currency,
		Network:         item.Network,
		CreatedAt:       item.CreatedAt,
		ExpiresAt:       item.ExpiresAt,
		CompletedAt:     item.CompletedAt,
		PaidLateAt:      item.PaidLateAt,
		HasDetail:       false,
	}
}

func invoiceRowFromDetail(inv paymosapi.Invoice) *invoiceRow {
	updatedAt := inv.UpdatedAt
	row := &invoiceRow{
		InvoiceID:       inv.InvoiceID,
		ProjectID:       inv.ProjectID,
		ExternalOrderID: inv.Order.ExternalID,
		ClientID:        inv.Order.ClientID,
		Status:          inv.Status,
		IsFinal:         inv.IsFinal,
		IsTest:          inv.IsTest,
		Amount:          inv.Order.Amount,
		Currency:        inv.Order.Currency,
		Network:         inv.Order.Network,
		PaymentURL:      inv.PaymentURL,
		CreatedAt:       inv.CreatedAt,
		UpdatedAt:       &updatedAt,
		ExpiresAt:       inv.ExpiresAt,
		CompletedAt:     inv.CompletedAt,
		PaidLateAt:      inv.PaidLateAt,
		Payment:         inv.Payment,
		Products:        inv.Order.Products,
		HasDetail:       true,
	}
	if inv.Payment != nil {
		cur := inv.Payment.Currency
		net := inv.Payment.Network
		exp := inv.Payment.Expected
		row.PaymentCurrency = &cur
		row.PaymentNetwork = &net
		row.PaymentAddress = inv.Payment.Address
		row.PaymentExpected = &exp
		row.PaymentPaid = inv.Payment.Paid
		row.PaymentRemaining = inv.Payment.Remaining
		row.PaymentFee = inv.Payment.Fee
		row.PaymentNet = inv.Payment.Net
	}
	return row
}

func tablePaymosInvoice(_ context.Context) *plugin.Table {
	return &plugin.Table{
		Name:        "paymos_invoice",
		Description: "Paymos merchant payment invoices (GET /v1/invoices and GET /v1/invoices/{id}; requires a Payment pk_live_* or pk_test_* key).",
		List: &plugin.ListConfig{
			Hydrate: listInvoices,
			KeyColumns: []*plugin.KeyColumn{
				{Name: "status", Operators: []string{"="}, Require: plugin.Optional},
				{Name: "project_id", Operators: []string{"="}, Require: plugin.Optional},
				{Name: "external_order_id", Operators: []string{"="}, Require: plugin.Optional},
				{Name: "created_at", Operators: []string{"=", ">", ">=", "<", "<="}, Require: plugin.Optional},
			},
		},
		Get: &plugin.GetConfig{
			Hydrate:    getInvoice,
			KeyColumns: plugin.SingleColumn("invoice_id"),
			IgnoreConfig: &plugin.IgnoreConfig{
				ShouldIgnoreErrorFunc: isNotFoundError,
			},
		},
		HydrateConfig: []plugin.HydrateConfig{
			{
				Func: hydrateInvoiceDetail,
				Tags: map[string]string{
					"paymos_scope": detailHydrationScopeTag,
				},
			},
		},
		Columns: []*plugin.Column{
			{
				Name:        "invoice_id",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("InvoiceID"),
				Description: "Unique Paymos invoice identifier (inv_*).",
			},
			{
				Name:        "project_id",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("ProjectID"),
				Description: "Project identifier the invoice belongs to (prj_*).",
			},
			{
				Name:        "external_order_id",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("ExternalOrderID"),
				Description: "Merchant-supplied idempotent order identifier.",
			},
			{
				Name:        "client_id",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("ClientID"),
				Description: "Optional merchant-supplied payer identifier.",
			},
			{
				Name:        "status",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("Status"),
				Description: "Canonical invoice status (awaiting_client, awaiting_payment, confirming, underpaid_waiting, paid, paid_over, underpaid, expired, cancelled).",
			},
			{
				Name:        "is_final",
				Type:        proto.ColumnType_BOOL,
				Transform:   transform.FromField("IsFinal"),
				Description: "True when the invoice has reached a terminal status.",
			},
			{
				Name:        "is_test",
				Type:        proto.ColumnType_BOOL,
				Transform:   transform.FromField("IsTest"),
				Description: "True when the invoice belongs to the Sandbox environment.",
			},
			{
				Name:        "amount",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("Amount"),
				Description: "Exact lossless order amount string in the requested order currency.",
			},
			{
				Name:        "amount_numeric",
				Type:        proto.ColumnType_DOUBLE,
				Transform:   transform.FromField("Amount").Transform(decimalStringToFloat),
				Description: "Numeric floating-point representation of the invoice order amount.",
			},
			{
				Name:        "currency",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("Currency"),
				Description: "Invoice order currency code (one of 45 ISO 4217 fiats, 4 stablecoins, or gold-backed XAUT).",
			},
			{
				Name:        "network",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("Network"),
				Description: "Selected blockchain deposit network when locked or pre-selected.",
			},
			{
				Name:        "created_at",
				Type:        proto.ColumnType_TIMESTAMP,
				Transform:   transform.FromField("CreatedAt").Transform(unixSecondsToTime),
				Description: "UTC timestamp when the invoice was created.",
			},
			{
				Name:        "expires_at",
				Type:        proto.ColumnType_TIMESTAMP,
				Transform:   transform.FromField("ExpiresAt").Transform(unixSecondsToTime),
				Description: "UTC timestamp when the invoice payment window expires.",
			},
			{
				Name:        "completed_at",
				Type:        proto.ColumnType_TIMESTAMP,
				Transform:   transform.FromField("CompletedAt").Transform(unixSecondsToTime),
				Description: "UTC timestamp when the invoice reached completion.",
			},
			{
				Name:        "paid_late_at",
				Type:        proto.ColumnType_TIMESTAMP,
				Transform:   transform.FromField("PaidLateAt").Transform(unixSecondsToTime),
				Description: "UTC timestamp recorded if off-invoice credits later fulfilled a closed expired/underpaid invoice.",
			},
			{
				Name:        "payment_url",
				Type:        proto.ColumnType_STRING,
				Hydrate:     hydrateInvoiceDetail,
				Transform:   transform.FromField("PaymentURL").NullIfZero(),
				Description: "Hosted Paymos checkout URL for the invoice.",
			},
			{
				Name:        "updated_at",
				Type:        proto.ColumnType_TIMESTAMP,
				Hydrate:     hydrateInvoiceDetail,
				Transform:   transform.FromField("UpdatedAt").Transform(unixSecondsToTime),
				Description: "UTC timestamp when the invoice was last updated.",
			},
			{
				Name:        "payment_currency",
				Type:        proto.ColumnType_STRING,
				Hydrate:     hydrateInvoiceDetail,
				Transform:   transform.FromField("PaymentCurrency"),
				Description: "Settlement asset symbol selected for payment.",
			},
			{
				Name:        "payment_network",
				Type:        proto.ColumnType_STRING,
				Hydrate:     hydrateInvoiceDetail,
				Transform:   transform.FromField("PaymentNetwork"),
				Description: "Deposit network selected for payment.",
			},
			{
				Name:        "payment_address",
				Type:        proto.ColumnType_STRING,
				Hydrate:     hydrateInvoiceDetail,
				Transform:   transform.FromField("PaymentAddress"),
				Description: "Allocated blockchain deposit address for the invoice.",
			},
			{
				Name:        "payment_expected",
				Type:        proto.ColumnType_STRING,
				Hydrate:     hydrateInvoiceDetail,
				Transform:   transform.FromField("PaymentExpected"),
				Description: "Expected crypto payment amount string.",
			},
			{
				Name:        "payment_paid",
				Type:        proto.ColumnType_STRING,
				Hydrate:     hydrateInvoiceDetail,
				Transform:   transform.FromField("PaymentPaid"),
				Description: "Total crypto amount paid on the invoice.",
			},
			{
				Name:        "payment_remaining",
				Type:        proto.ColumnType_STRING,
				Hydrate:     hydrateInvoiceDetail,
				Transform:   transform.FromField("PaymentRemaining"),
				Description: "Remaining unpaid crypto amount on the invoice.",
			},
			{
				Name:        "payment_fee",
				Type:        proto.ColumnType_STRING,
				Hydrate:     hydrateInvoiceDetail,
				Transform:   transform.FromField("PaymentFee"),
				Description: "Processing fee amount deducted on the invoice.",
			},
			{
				Name:        "payment_net",
				Type:        proto.ColumnType_STRING,
				Hydrate:     hydrateInvoiceDetail,
				Transform:   transform.FromField("PaymentNet"),
				Description: "Net crypto amount credited to the merchant ledger.",
			},
			{
				Name:        "payment",
				Type:        proto.ColumnType_JSON,
				Hydrate:     hydrateInvoiceDetail,
				Transform:   transform.FromField("Payment"),
				Description: "Full payment allocation and incoming transfer details JSON.",
			},
			{
				Name:        "products",
				Type:        proto.ColumnType_JSON,
				Hydrate:     hydrateInvoiceDetail,
				Transform:   transform.FromField("Products"),
				Description: "Optional checkout line items attached to the invoice order.",
			},
		},
	}
}

func listInvoices(ctx context.Context, d *plugin.QueryData, _ *plugin.HydrateData) (interface{}, error) {
	unlock := lockQueryExecution(d)
	defer unlock()

	if !hasRowsRemaining(ctx, d) {
		return nil, nil
	}

	statuses, emptyStatus := filterCanonicalStatuses(d, paymosapi.IsValidInvoiceStatus)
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

	client, maxPages, err := getPaymentClient(ctx, d)
	if err != nil {
		logError(ctx, "paymos_invoice.listInvoices", "connection_error", err)
		return nil, err
	}

	opts := paymosapi.ListInvoicesOptions{
		Statuses:        statuses,
		ProjectID:       projectID,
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

		page, err := client.ListInvoices(ctx, opts)
		if err != nil {
			err = sanitizeError(err)
			logError(ctx, "paymos_invoice.listInvoices", "api_error", err)
			return nil, err
		}

		for _, item := range page.Items {
			d.StreamListItem(ctx, invoiceRowFromListItem(item))
			if !hasRowsRemaining(ctx, d) {
				return nil, nil
			}
		}

		nextCursor, cont, err := guard.Next(page.NextCursor)
		if err != nil {
			err = sanitizeError(err)
			logError(ctx, "paymos_invoice.listInvoices", "pagination_error", err)
			return nil, err
		}
		if !cont {
			break
		}
		opts.Cursor = nextCursor
	}

	return nil, nil
}

func getInvoice(ctx context.Context, d *plugin.QueryData, _ *plugin.HydrateData) (interface{}, error) {
	id, present, empty := extractExactStringQual(d, "invoice_id")
	if !present || empty || !paymosapi.IsValidPrefixedID(id, paymosapi.PrefixInvoice) {
		return nil, nil
	}

	client, _, err := getPaymentClient(ctx, d)
	if err != nil {
		logError(ctx, "paymos_invoice.getInvoice", "connection_error", err)
		return nil, err
	}

	inv, err := client.GetInvoice(ctx, id)
	if err != nil {
		err = sanitizeError(err)
		logError(ctx, "paymos_invoice.getInvoice", "api_error", err)
		return nil, err
	}

	return invoiceRowFromDetail(inv), nil
}

func hydrateInvoiceDetail(ctx context.Context, d *plugin.QueryData, h *plugin.HydrateData) (interface{}, error) {
	if h == nil || h.Item == nil {
		return nil, nil
	}
	row, ok := h.Item.(*invoiceRow)
	if !ok || row == nil {
		return nil, nil
	}
	if row.HasDetail {
		return row, nil
	}
	if !paymosapi.IsValidPrefixedID(row.InvoiceID, paymosapi.PrefixInvoice) {
		return row, nil
	}

	client, _, err := getPaymentClient(ctx, d)
	if err != nil {
		logError(ctx, "paymos_invoice.hydrateInvoiceDetail", "connection_error", err)
		return nil, err
	}

	inv, err := client.GetInvoice(ctx, row.InvoiceID)
	if err != nil {
		if paymosapi.IsNotFoundError(err) {
			return row, nil
		}
		err = sanitizeError(err)
		logError(ctx, "paymos_invoice.hydrateInvoiceDetail", "api_error", err)
		return nil, err
	}

	return invoiceRowFromDetail(inv), nil
}
