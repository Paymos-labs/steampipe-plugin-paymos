package paymos

import (
	"context"
	"time"

	"github.com/turbot/steampipe-plugin-sdk/v6/grpc/proto"
	"github.com/turbot/steampipe-plugin-sdk/v6/plugin"
	"github.com/turbot/steampipe-plugin-sdk/v6/plugin/transform"
)

type serverTimeRow struct {
	ServerTime          int64
	ServerTimestamp     time.Time
	LocalTime           int64
	LocalTimestamp      time.Time
	ClockSkewSeconds    int64
	AbsClockSkewSeconds int64
	BaseURL             string
}

func tablePaymosServerTime(_ context.Context) *plugin.Table {
	return &plugin.Table{
		Name:        "paymos_server_time",
		Description: "Unauthenticated Paymos Merchant API server time and local clock skew audit (GET /v1/time).",
		List: &plugin.ListConfig{
			Hydrate: listServerTime,
		},
		Columns: []*plugin.Column{
			{
				Name:        "server_time",
				Type:        proto.ColumnType_INT,
				Transform:   transform.FromField("ServerTime"),
				Description: "Authoritative Paymos server Unix epoch time in seconds.",
			},
			{
				Name:        "server_timestamp",
				Type:        proto.ColumnType_TIMESTAMP,
				Transform:   transform.FromField("ServerTimestamp"),
				Description: "Authoritative Paymos server time as a UTC timestamp.",
			},
			{
				Name:        "local_time",
				Type:        proto.ColumnType_INT,
				Transform:   transform.FromField("LocalTime"),
				Description: "Local host Unix epoch time in seconds when the query executed.",
			},
			{
				Name:        "local_timestamp",
				Type:        proto.ColumnType_TIMESTAMP,
				Transform:   transform.FromField("LocalTimestamp"),
				Description: "Local host UTC timestamp when the query executed.",
			},
			{
				Name:        "clock_skew_seconds",
				Type:        proto.ColumnType_INT,
				Transform:   transform.FromField("ClockSkewSeconds"),
				Description: "Signed clock difference in seconds (local_time - server_time) for HMAC request signing diagnostics.",
			},
			{
				Name:        "abs_clock_skew_seconds",
				Type:        proto.ColumnType_INT,
				Transform:   transform.FromField("AbsClockSkewSeconds"),
				Description: "Absolute clock skew in seconds between the local host and https://api.paymos.io.",
			},
			{
				Name:        "base_url",
				Type:        proto.ColumnType_STRING,
				Transform:   transform.FromField("BaseURL"),
				Description: "Canonical Paymos Merchant API host queried.",
			},
		},
	}
}

func listServerTime(ctx context.Context, d *plugin.QueryData, _ *plugin.HydrateData) (interface{}, error) {
	if !hasRowsRemaining(ctx, d) {
		return nil, nil
	}

	client, err := getUnauthenticatedClient(ctx, d)
	if err != nil {
		logError(ctx, "paymos_server_time.listServerTime", "connection_error", err)
		return nil, err
	}

	st, err := client.GetTime(ctx)
	if err != nil {
		err = sanitizeError(err)
		logError(ctx, "paymos_server_time.listServerTime", "api_error", err)
		return nil, err
	}

	localNow := client.Now().UTC()
	localUnix := localNow.Unix()
	skew := localUnix - st.ServerTime
	absSkew := skew
	if absSkew < 0 {
		absSkew = -absSkew
	}

	d.StreamListItem(ctx, &serverTimeRow{
		ServerTime:          st.ServerTime,
		ServerTimestamp:     time.Unix(st.ServerTime, 0).UTC(),
		LocalTime:           localUnix,
		LocalTimestamp:      localNow,
		ClockSkewSeconds:    skew,
		AbsClockSkewSeconds: absSkew,
		BaseURL:             client.BaseURL(),
	})

	return nil, nil
}
