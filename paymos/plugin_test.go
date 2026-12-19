package paymos

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	paymosapi "github.com/Paymos-labs/steampipe-plugin-paymos/internal/paymos"
	"github.com/turbot/steampipe-plugin-sdk/v6/grpc"
	"github.com/turbot/steampipe-plugin-sdk/v6/grpc/proto"
	"github.com/turbot/steampipe-plugin-sdk/v6/plugin"
	"github.com/turbot/steampipe-plugin-sdk/v6/plugin/quals"
	"github.com/turbot/steampipe-plugin-sdk/v6/rate_limiter"
	googlegrpc "google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	testInvID1    = "inv_74BPZFhr9qy9Uz2fbRkdJX"
	testInvID2    = "inv_74BPZFhr9qy9Uz2fbRkdJY"
	testInvMiss   = "inv_74BPZFhr9qy9Uz2fbRkdJZ"
	testPrjID1    = "prj_74BPZFhr9qy9Uz2fbRkdJX"
	testWdrID1    = "wdr_74BPZFhr9qy9Uz2fbRkdJX"
	testWdrID2    = "wdr_74BPZFhr9qy9Uz2fbRkdJY"
	testWdrID3    = "wdr_74BPZFhr9qy9Uz2fbRkdJZ"
	testWdrRefID1 = "wdr_74BPZFhr9qy9Uz2fbRkdJ1"
	testPCID1     = "pc_74BPZFhr9qy9Uz2fbRkdJX"
)

func strPtr(s string) *string { return &s }
func intPtr(i int) *int       { return &i }

type mockExecuteStream struct {
	googlegrpc.ServerStream
	ctx  context.Context
	mu   sync.Mutex
	rows []*proto.Row
}

func newMockExecuteStream(ctx context.Context) *mockExecuteStream {
	return &mockExecuteStream{ctx: ctx}
}

func (m *mockExecuteStream) Context() context.Context { return m.ctx }

func (m *mockExecuteStream) Send(resp *proto.ExecuteResponse) error {
	if resp != nil && resp.Row != nil {
		m.mu.Lock()
		m.rows = append(m.rows, resp.Row)
		m.mu.Unlock()
	}
	return nil
}

func (m *mockExecuteStream) Rows() []*proto.Row {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*proto.Row, len(m.rows))
	copy(out, m.rows)
	return out
}

func newTestPluginServer(t *testing.T, connName, hclConfig string) *grpc.PluginServer {
	t.Helper()
	srv := plugin.Server(&plugin.ServeOpts{
		PluginFunc: Plugin,
	})
	if srv == nil {
		t.Fatal("plugin.Server returned nil")
	}
	_, err := srv.SetAllConnectionConfigs(&proto.SetAllConnectionConfigsRequest{
		Configs: []*proto.ConnectionConfig{
			{
				Connection: connName,
				Plugin:     "paymos",
				Config:     hclConfig,
			},
		},
	})
	if err != nil {
		t.Fatalf("SetAllConnectionConfigs failed: %v", err)
	}
	return srv
}

var callCounter atomic.Int64

func executeQuery(
	t *testing.T,
	srv *grpc.PluginServer,
	connName, table string,
	columns []string,
	qualMap map[string]*proto.Quals,
	limit *int64,
) ([]*proto.Row, error) {
	t.Helper()
	var protoLimit *proto.NullableInt
	if limit != nil {
		protoLimit = &proto.NullableInt{Value: *limit}
	}
	req := &proto.ExecuteRequest{
		Table:      table,
		Connection: connName,
		CallId:     fmt.Sprintf("call-%d", callCounter.Add(1)),
		QueryContext: &proto.QueryContext{
			Columns: columns,
			Quals:   qualMap,
			Limit:   protoLimit,
		},
		ExecuteConnectionData: map[string]*proto.ExecuteConnectionData{
			connName: {
				Limit:        protoLimit,
				CacheEnabled: false,
			},
		},
	}
	stream := newMockExecuteStream(context.Background())
	err := srv.Execute(req, stream)
	return stream.Rows(), err
}

func eqStringQual(field, val string) *proto.Quals {
	return &proto.Quals{
		Quals: []*proto.Qual{
			{
				FieldName: field,
				Operator:  &proto.Qual_StringValue{StringValue: "="},
				Value:     &proto.QualValue{Value: &proto.QualValue_StringValue{StringValue: val}},
			},
		},
	}
}

func inStringQual(field string, vals ...string) *proto.Quals {
	items := make([]*proto.QualValue, 0, len(vals))
	for _, v := range vals {
		items = append(items, &proto.QualValue{Value: &proto.QualValue_StringValue{StringValue: v}})
	}
	return &proto.Quals{
		Quals: []*proto.Qual{
			{
				FieldName: field,
				Operator:  &proto.Qual_StringValue{StringValue: "="},
				Value: &proto.QualValue{
					Value: &proto.QualValue_ListValue{
						ListValue: &proto.QualValueList{Values: items},
					},
				},
			},
		},
	}
}

func tsQual(field, op string, ts time.Time) *proto.Qual {
	return &proto.Qual{
		FieldName: field,
		Operator:  &proto.Qual_StringValue{StringValue: op},
		Value:     &proto.QualValue{Value: &proto.QualValue_TimestampValue{TimestampValue: timestamppb.New(ts.UTC())}},
	}
}

func TestPluginSchemaAndConnectionConfigValidation(t *testing.T) {
	ctx := context.Background()
	p := Plugin(ctx)
	if p == nil {
		t.Fatal("Plugin(ctx) returned nil")
	}
	if p.Name != "steampipe-plugin-paymos" {
		t.Fatalf("unexpected plugin name: %q", p.Name)
	}
	if p.DefaultGetConfig != nil {
		t.Fatal("deprecated Plugin.DefaultGetConfig must be nil; IgnoreConfig belongs on each table's GetConfig")
	}

	expectedTables := []string{
		"paymos_server_time",
		"paymos_balance",
		"paymos_invoice",
		"paymos_withdrawal",
		"paymos_refund",
		"paymos_payment_channel",
	}
	if len(p.TableMap) != len(expectedTables) {
		t.Fatalf("expected %d tables, got %d", len(expectedTables), len(p.TableMap))
	}
	for _, name := range expectedTables {
		tbl, ok := p.TableMap[name]
		if !ok || tbl == nil {
			t.Fatalf("missing table %q in Plugin.TableMap", name)
		}
		if tbl.Name != name {
			t.Fatalf("table %q has mismatched Name %q", name, tbl.Name)
		}
		if tbl.Get != nil && (tbl.Get.IgnoreConfig == nil || tbl.Get.IgnoreConfig.ShouldIgnoreErrorFunc == nil) {
			t.Fatalf("table %q GetConfig must set IgnoreConfig.ShouldIgnoreErrorFunc directly", name)
		}
	}

	// Verify SDK v6 Plugin.RateLimiters replaces deprecated HydrateConfig.MaxConcurrency.
	if len(p.RateLimiters) != 1 {
		t.Fatalf("expected 1 Plugin.RateLimiters definition, got %d", len(p.RateLimiters))
	}
	rl := p.RateLimiters[0]
	if rl.Name != "paymos_detail_hydration" || rl.MaxConcurrency != 8 {
		t.Fatalf("unexpected detail hydration rate limiter: %+v", rl)
	}
	if len(rl.Scope) != 2 || rl.Scope[0] != rate_limiter.RateLimiterScopeConnection || rl.Scope[1] != rate_limiter.RateLimiterScopeFunction {
		t.Fatalf("unexpected rate limiter scope: %+v", rl.Scope)
	}
	if err := rl.Initialise(); err != nil {
		t.Fatalf("rate limiter Initialise failed: %v", err)
	}
	if errs := rl.Validate(); len(errs) != 0 {
		t.Fatalf("rate limiter Validate returned errors: %v", errs)
	}
	if !rl.SatisfiesFilters(map[string]string{"paymos_scope": detailHydrationScopeTag}) {
		t.Fatal("rate limiter must match detail_hydration tag")
	}
	if rl.SatisfiesFilters(map[string]string{"paymos_scope": "other"}) {
		t.Fatal("rate limiter must not match unrelated hydrate tags")
	}

	// Verify detail-hydrating tables tag HydrateConfig for Plugin.RateLimiters without deprecated MaxConcurrency.
	for _, tblName := range []string{"paymos_invoice", "paymos_withdrawal"} {
		tbl := p.TableMap[tblName]
		if len(tbl.HydrateConfig) != 1 {
			t.Fatalf("table %q must define 1 HydrateConfig, got %+v", tblName, tbl.HydrateConfig)
		}
		if tbl.HydrateConfig[0].Tags["paymos_scope"] != detailHydrationScopeTag {
			t.Fatalf("table %q HydrateConfig must tag paymos_scope=%q, got %+v", tblName, detailHydrationScopeTag, tbl.HydrateConfig[0].Tags)
		}
	}

	// Verify isNotFoundError accepts HTTP 400 field_invalid_format on payment_channel_id as well as invoice_id/withdrawal_id/id.
	badPCIDErr := paymosapi.NewAPIError(http.StatusBadRequest, []byte(`{"type":"about:blank","title":"Bad Request","status":400,"detail":"Invalid payment channel ID.","code":"field_invalid_format","field":"payment_channel_id"}`), nil)
	if !isNotFoundError(ctx, nil, nil, badPCIDErr) {
		t.Fatal("isNotFoundError must return true for HTTP 400 field_invalid_format on payment_channel_id")
	}

	// Verify pc_* prefix in paymos_payment_channel schema description.
	pcTable := p.TableMap["paymos_payment_channel"]
	if !strings.Contains(pcTable.Columns[0].Description, "pc_*") {
		t.Fatalf("expected pc_* in paymos_payment_channel.id description, got %q", pcTable.Columns[0].Description)
	}

	srv := newTestPluginServer(t, "paymos_test", `
api_key           = "pk_test_example"
api_secret        = "sk_test_example"
payout_api_key    = "rk_test_example"
payout_api_secret = "sk_test_example"
base_url          = "https://api.paymos.io"
timeout_seconds   = 15
max_pages         = 50
`)

	schemaResp, err := srv.GetSchema(&proto.GetSchemaRequest{
		Connection: "paymos_test",
	})
	if err != nil {
		t.Fatalf("GetSchema failed: %v", err)
	}
	if schemaResp == nil || schemaResp.Schema == nil {
		t.Fatal("GetSchema returned nil schema")
	}
	for _, name := range expectedTables {
		tblSchema, ok := schemaResp.Schema.Schema[name]
		if !ok || tblSchema == nil {
			t.Fatalf("table %q missing from gRPC GetSchema output", name)
		}
		if len(tblSchema.Columns) == 0 {
			t.Fatalf("table %q has zero columns in schema", name)
		}
	}
}

func TestExecuteEndToEndAll6TablesAndTransforms(t *testing.T) {
	fixedClock := func() time.Time { return time.Unix(1700000012, 0) }
	var (
		mu                  sync.Mutex
		hits                = make(map[string]int)
		balancePayload      = `[{"currency":"USDT","available":"1250.50"}]`
		invoiceQueries      []string
		refundQueries       []string
		timeAuthHeader      string
		withdrawalDetailIDs []string
	)

	srvHTTP := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.Path]++
		curBal := balancePayload
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/time":
			mu.Lock()
			timeAuthHeader = r.Header.Get("Authorization")
			mu.Unlock()
			_, _ = w.Write([]byte(`{"server_time":1700000000}`))
		case "/v1/balances":
			_, _ = w.Write([]byte(curBal))
		case "/v1/invoices":
			mu.Lock()
			invoiceQueries = append(invoiceQueries, r.URL.RawQuery)
			mu.Unlock()
			statusParam := r.URL.Query().Get("status")
			if statusParam == "paid" {
				_, _ = w.Write([]byte(`{
					"items": [
						{"invoice_id":"` + testInvID1 + `","project_id":"` + testPrjID1 + `","external_order_id":"ord-1","status":"paid","is_final":true,"is_test":true,"amount":"49.90","currency":"USD","network":"TRC20","created_at":1700000100}
					],
					"next_cursor": null
				}`))
				return
			}
			if statusParam == "paid_over" {
				_, _ = w.Write([]byte(`{"items":[],"next_cursor":null}`))
				return
			}
			// Two-page keyset pagination: page 1 advances cursor, page 2 yields the row.
			if r.URL.Query().Get("cursor") == "" {
				_, _ = w.Write([]byte(`{"items":[],"next_cursor":"cur_page_2"}`))
				return
			}
			_, _ = w.Write([]byte(`{
				"items": [
					{"invoice_id":"` + testInvID2 + `","project_id":"` + testPrjID1 + `","external_order_id":"ord-2","status":"paid_over","is_final":false,"is_test":false,"amount":"100.00","currency":"USDT","network":"TON","created_at":1700000100}
				],
				"next_cursor": null
			}`))
		case "/v1/invoices/" + testInvID1:
			_, _ = w.Write([]byte(`{
				"invoice_id": "` + testInvID1 + `",
				"project_id": "` + testPrjID1 + `",
				"status": "paid",
				"is_final": true,
				"is_test": true,
				"payment_url": "https://checkout.paymos.io/invoice/` + testInvID1 + `",
				"order": {"external_id":"ord-1","price_id":"price_1","amount":"49.90","currency":"USD","network":"TRC20"},
				"payment": {"currency":"USDT","network":"TRC20","chain_id":728126428,"expected":"49.90","address":"TXYZ123","paid":"49.90","fee":"0.49","net":"49.41"},
				"created_at": 1700000100,
				"updated_at": 1700000150
			}`))
		case "/v1/invoices/" + testInvID2:
			_, _ = w.Write([]byte(`{
				"invoice_id": "` + testInvID2 + `",
				"project_id": "` + testPrjID1 + `",
				"status": "paid_over",
				"is_final": false,
				"is_test": false,
				"payment_url": "https://checkout.paymos.io/invoice/` + testInvID2 + `",
				"order": {"external_id":"ord-2","amount":"100.00","currency":"USDT","network":"TON"},
				"payment": {"currency":"USDT","network":"TON","chain_id":0,"expected":"100.00","address":"UQDKbj","paid":"101.00","fee":"1.00","net":"100.00"},
				"created_at": 1700000100,
				"updated_at": 1700000160
			}`))
		case "/v1/invoices/" + testInvMiss:
			w.Header().Set("Content-Type", "application/problem+json; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"type":"https://paymos.io/docs/errors/codes#not_found","title":"Not Found","status":404,"detail":"Invoice not found.","code":"not_found"}`))
		case "/v1/withdrawals":
			// Live GET /v1/withdrawals intentionally omits tx_hash and explorer_url.
			extOrder := r.URL.Query().Get("external_order_id")
			switch extOrder {
			case "payout-2":
				_, _ = w.Write([]byte(`{"items":[{"withdrawal_id":"` + testWdrID2 + `","external_order_id":"payout-2","status":"signed","is_final":false,"is_test":true,"amount":"50.00","currency":"USDC","network":"BASE","destination_address":"0xabc","created_at":1700000300}],"next_cursor":null}`))
			case "payout-3":
				_, _ = w.Write([]byte(`{"items":[{"withdrawal_id":"` + testWdrID3 + `","external_order_id":"payout-3","status":"completed","is_final":true,"is_test":true,"amount":"10.00","currency":"USDT","network":"TRC20","destination_address":"TXYZ2","created_at":1700000400,"completed_at":1700000500}],"next_cursor":null}`))
			default:
				_, _ = w.Write([]byte(`{"items":[{"withdrawal_id":"` + testWdrID1 + `","external_order_id":"payout-1","status":"completed","is_final":true,"is_test":true,"amount":"250.00","fee":"0.80","currency":"USDT","network":"TRC20","destination_address":"TXYZ1","created_at":1700000100,"completed_at":1700000200}],"next_cursor":null}`))
			}
		case "/v1/withdrawals/" + testWdrID1:
			mu.Lock()
			withdrawalDetailIDs = append(withdrawalDetailIDs, testWdrID1)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"withdrawal_id":"` + testWdrID1 + `","external_order_id":"payout-1","status":"completed","is_final":true,"is_test":true,"amount":"250.00","fee":"0.80","currency":"USDT","network":"TRC20","destination_address":"TXYZ1","tx_hash":"0xhash_completed","explorer_url":"https://tronscan.org/#/transaction/0xhash_completed","created_at":1700000100,"completed_at":1700000200}`))
		case "/v1/withdrawals/" + testWdrID2:
			mu.Lock()
			withdrawalDetailIDs = append(withdrawalDetailIDs, testWdrID2)
			mu.Unlock()
			w.WriteHeader(http.StatusInternalServerError)
		case "/v1/withdrawals/" + testWdrID3:
			mu.Lock()
			withdrawalDetailIDs = append(withdrawalDetailIDs, testWdrID3)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/problem+json; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"type":"https://paymos.io/docs/errors/codes#not_found","title":"Not Found","status":404,"detail":"Withdrawal not found.","code":"not_found"}`))
		case "/v1/refunds":
			mu.Lock()
			refundQueries = append(refundQueries, r.URL.RawQuery)
			mu.Unlock()
			_, _ = w.Write([]byte(`{
				"items": [
					{"withdrawal_id":"` + testWdrRefID1 + `","invoice_id":"` + testInvID1 + `","project_id":"` + testPrjID1 + `","external_order_id":"ref-1","type":"refund","mode":"overpayment","status":"completed","is_final":true,"is_test":true,"amount":"5.00","currency":"USDT","network":"TON","destination_address":"UQDKbj","first_sender":"UQDKbj","created_at":1700000500,"completed_at":1700000600}
				],
				"next_cursor": null
			}`))
		case "/v1/refunds/" + testWdrRefID1:
			_, _ = w.Write([]byte(`{"withdrawal_id":"` + testWdrRefID1 + `","invoice_id":"` + testInvID1 + `","project_id":"` + testPrjID1 + `","external_order_id":"ref-1","type":"refund","mode":"overpayment","status":"completed","is_final":true,"is_test":true,"amount":"5.00","currency":"USDT","network":"TON","destination_address":"UQDKbj","first_sender":"UQDKbj","created_at":1700000500,"completed_at":1700000600}`))
		case "/v1/payment-channels":
			_, _ = w.Write([]byte(`{
				"items": [
					{"id":"` + testPCID1 + `","project_id":"` + testPrjID1 + `","external_id":"customer-42","status":"active","is_accepting_payments":true,"is_fully_provisioned":true,"is_test":true,"applied_fee_percent":1.0,"customer_fee_percent":0,"networks":[{"network":"TRC20","status":"active","address":"TXYZchannel","tokens":[{"symbol":"USDT","minimum_deposit":"1.00"}]}],"created_at":1700000100,"updated_at":1700000200}
				],
				"next_cursor": null
			}`))
		case "/v1/payment-channels/" + testPCID1:
			_, _ = w.Write([]byte(`{"id":"` + testPCID1 + `","project_id":"` + testPrjID1 + `","external_id":"customer-42","status":"active","is_accepting_payments":true,"is_fully_provisioned":true,"is_test":true,"applied_fee_percent":1.0,"customer_fee_percent":0,"networks":[{"network":"TRC20","status":"active","address":"TXYZchannel","tokens":[{"symbol":"USDT","minimum_deposit":"1.00"}]}],"created_at":1700000100,"updated_at":1700000200}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srvHTTP.Close()

	cleanup := setTestClientOptions(
		paymosapi.WithTestLoopback(srvHTTP.URL, srvHTTP.Client().Transport),
		paymosapi.WithClock(fixedClock),
		paymosapi.WithRetry(0, 0),
	)
	defer cleanup()

	srv := newTestPluginServer(t, "paymos_e2e", `
api_key           = "pk_test_key"
api_secret        = "sk_test_secret"
payout_api_key    = "rk_test_key"
payout_api_secret = "sk_test_secret"
`)

	// 1. paymos_server_time (unauthenticated) + LIMIT 0 zero-HTTP check.
	zero := int64(0)
	rows, err := executeQuery(t, srv, "paymos_e2e", "paymos_server_time", []string{"server_time"}, nil, &zero)
	if err != nil || len(rows) != 0 {
		t.Fatalf("paymos_server_time LIMIT 0 expected 0 rows/nil err, got %d/%v", len(rows), err)
	}
	if hits["/v1/time"] != 0 {
		t.Fatalf("paymos_server_time LIMIT 0 must make 0 HTTP calls, got %d", hits["/v1/time"])
	}

	rows, err = executeQuery(t, srv, "paymos_e2e", "paymos_server_time",
		[]string{"server_time", "clock_skew_seconds", "abs_clock_skew_seconds", "base_url"}, nil, nil)
	if err != nil || len(rows) != 1 {
		t.Fatalf("paymos_server_time Execute failed: rows=%d err=%v", len(rows), err)
	}
	if timeAuthHeader != "" {
		t.Fatalf("expected unauthenticated GET /v1/time, got Authorization %q", timeAuthHeader)
	}
	if rows[0].Columns["server_time"].GetIntValue() != 1700000000 || rows[0].Columns["clock_skew_seconds"].GetIntValue() != 12 {
		t.Fatalf("unexpected server_time columns: %+v", rows[0].Columns)
	}

	// 2. paymos_balance (LIMIT 0 + stablecoin 2dp + gold-backed XAUT 6dp + unknown currency NULL invoice_decimals).
	// Single row per Execute avoids upstream SDK v5.13.1 non-atomic queryStatus.rowsStreamed read in streamRow under -race.
	rows, err = executeQuery(t, srv, "paymos_e2e", "paymos_balance", []string{"currency"}, nil, &zero)
	if err != nil || len(rows) != 0 || hits["/v1/balances"] != 0 {
		t.Fatalf("paymos_balance LIMIT 0 expected 0 rows & 0 HTTP calls, got rows=%d hits=%d err=%v", len(rows), hits["/v1/balances"], err)
	}

	rows, err = executeQuery(t, srv, "paymos_e2e", "paymos_balance",
		[]string{"currency", "asset_type", "available", "available_numeric", "invoice_decimals", "environment"}, nil, nil)
	if err != nil || len(rows) != 1 {
		t.Fatalf("paymos_balance USDT Execute failed: rows=%d err=%v", len(rows), err)
	}
	if rows[0].Columns["asset_type"].GetStringValue() != "stablecoin" || rows[0].Columns["invoice_decimals"].GetIntValue() != 2 || rows[0].Columns["available_numeric"].GetDoubleValue() != 1250.5 {
		t.Fatalf("unexpected USDT balance row: %+v", rows[0].Columns)
	}

	mu.Lock()
	balancePayload = `[{"currency":"XAUT","available":"0.125000"}]`
	mu.Unlock()
	rows, err = executeQuery(t, srv, "paymos_e2e", "paymos_balance",
		[]string{"currency", "asset_type", "invoice_decimals"}, nil, nil)
	if err != nil || len(rows) != 1 || rows[0].Columns["asset_type"].GetStringValue() != "gold_backed" || rows[0].Columns["invoice_decimals"].GetIntValue() != 6 {
		t.Fatalf("unexpected XAUT balance row: rows=%v err=%v", rows, err)
	}

	mu.Lock()
	balancePayload = `[{"currency":"EURC","available":"10.00"}]`
	mu.Unlock()
	rows, err = executeQuery(t, srv, "paymos_e2e", "paymos_balance",
		[]string{"currency", "asset_type", "invoice_decimals"}, nil, nil)
	if err != nil || len(rows) != 1 {
		t.Fatalf("paymos_balance EURC Execute failed: rows=%d err=%v", len(rows), err)
	}
	if _, isNull := rows[0].Columns["invoice_decimals"].Value.(*proto.Column_NullValue); !isNull {
		t.Fatalf("expected NULL invoice_decimals for unknown asset EURC, got %+v", rows[0].Columns["invoice_decimals"])
	}

	// 3a. paymos_invoice: 2-page keyset cursor pagination + created_at '=' (list columns only, 0 detail calls).
	pageQuals := map[string]*proto.Quals{
		"project_id": eqStringQual("project_id", testPrjID1),
		"created_at": {Quals: []*proto.Qual{tsQual("created_at", "=", time.Unix(1700000100, 0))}},
	}
	rows, err = executeQuery(t, srv, "paymos_e2e", "paymos_invoice",
		[]string{"invoice_id", "status", "is_final"}, pageQuals, nil)
	if err != nil || len(rows) != 1 {
		t.Fatalf("paymos_invoice paginated list Execute failed: rows=%d err=%v", len(rows), err)
	}
	if len(invoiceQueries) != 2 || !strings.Contains(invoiceQueries[0], "created_from=1700000100&created_to=1700000101") || !strings.Contains(invoiceQueries[1], "cursor=cur_page_2") {
		t.Fatalf("unexpected paginated invoice list queries: %v", invoiceQueries)
	}
	// Verify is_final=false is preserved as BoolValue(false), NOT NullValue!
	if b, ok := rows[0].Columns["is_final"].Value.(*proto.Column_BoolValue); !ok || b.BoolValue != false {
		t.Fatalf("expected BoolValue(false) for is_final on inv 2, got %+v", rows[0].Columns["is_final"])
	}
	if hits["/v1/invoices/"+testInvID2] != 0 {
		t.Fatalf("expected 0 detail calls when only list columns selected, got %d", hits["/v1/invoices/"+testInvID2])
	}

	// 3b. paymos_invoice: lazy hydrateInvoiceDetail on list query.
	rows, err = executeQuery(t, srv, "paymos_e2e", "paymos_invoice",
		[]string{"invoice_id", "payment_url", "payment_net"}, pageQuals, nil)
	if err != nil || len(rows) != 1 {
		t.Fatalf("paymos_invoice lazy detail list Execute failed: rows=%d err=%v", len(rows), err)
	}
	if rows[0].Columns["payment_url"].GetStringValue() != "https://checkout.paymos.io/invoice/"+testInvID2 || rows[0].Columns["payment_net"].GetStringValue() != "100.00" {
		t.Fatalf("expected lazily hydrated payment_url & payment_net, got %+v", rows[0].Columns)
	}

	// 3c. paymos_invoice: status IN ('paid_over', 'paid', 'typo_unknown') skips 'typo_unknown' cleanly (0 calls for invalid status).
	mu.Lock()
	invoiceQueries = nil
	mu.Unlock()
	inQuals := map[string]*proto.Quals{
		"status":     inStringQual("status", "paid_over", "paid", "typo_unknown"),
		"project_id": eqStringQual("project_id", testPrjID1),
	}
	rows, err = executeQuery(t, srv, "paymos_e2e", "paymos_invoice", []string{"invoice_id", "status"}, inQuals, nil)
	if err != nil || len(rows) != 1 || rows[0].Columns["invoice_id"].GetStringValue() != testInvID1 {
		t.Fatalf("paymos_invoice IN list Execute failed: rows=%d err=%v", len(rows), err)
	}
	if len(invoiceQueries) != 2 {
		t.Fatalf("expected exactly 2 API calls for IN(paid_over, paid, typo_unknown) with typo_unknown skipped, got %d (%v)", len(invoiceQueries), invoiceQueries)
	}

	// paymos_invoice Get: valid ID returns full row; 404 returns 0 rows cleanly; invalid ID returns 0 rows with 0 HTTP calls.
	rows, err = executeQuery(t, srv, "paymos_e2e", "paymos_invoice",
		[]string{"invoice_id", "payment_url", "payment_net"}, map[string]*proto.Quals{"invoice_id": eqStringQual("invoice_id", testInvID1)}, nil)
	if err != nil || len(rows) != 1 || rows[0].Columns["payment_net"].GetStringValue() != "49.41" {
		t.Fatalf("paymos_invoice Get valid ID failed: rows=%d err=%v", len(rows), err)
	}
	rows, err = executeQuery(t, srv, "paymos_e2e", "paymos_invoice",
		[]string{"invoice_id", "payment_url"}, map[string]*proto.Quals{"invoice_id": eqStringQual("invoice_id", testInvMiss)}, nil)
	if err != nil || len(rows) != 0 {
		t.Fatalf("paymos_invoice Get 404 expected 0 rows/nil err, got rows=%d err=%v", len(rows), err)
	}
	rows, err = executeQuery(t, srv, "paymos_e2e", "paymos_invoice",
		[]string{"invoice_id"}, map[string]*proto.Quals{"invoice_id": eqStringQual("invoice_id", "inv_invalid_short")}, nil)
	if err != nil || len(rows) != 0 || hits["/v1/invoices/inv_invalid_short"] != 0 {
		t.Fatalf("paymos_invoice invalid ID expected 0 rows & 0 HTTP calls, got rows=%d hits=%d err=%v", len(rows), hits["/v1/invoices/inv_invalid_short"], err)
	}

	// 4. paymos_withdrawal (C-1):
	// 4a. List WITHOUT tx_hash/explorer_url makes 0 detail calls.
	rows, err = executeQuery(t, srv, "paymos_e2e", "paymos_withdrawal",
		[]string{"withdrawal_id", "status", "amount"}, nil, nil)
	if err != nil || len(rows) != 1 {
		t.Fatalf("paymos_withdrawal list without detail failed: rows=%d err=%v", len(rows), err)
	}
	if len(withdrawalDetailIDs) != 0 {
		t.Fatalf("expected 0 withdrawal detail calls when tx_hash/explorer_url not selected, got %v", withdrawalDetailIDs)
	}

	// 4b. List WITH tx_hash & explorer_url on completed payout-1 lazily hydrates both columns.
	rows, err = executeQuery(t, srv, "paymos_e2e", "paymos_withdrawal",
		[]string{"withdrawal_id", "status", "tx_hash", "explorer_url"},
		map[string]*proto.Quals{"external_order_id": eqStringQual("external_order_id", "payout-1")}, nil)
	if err != nil || len(rows) != 1 {
		t.Fatalf("paymos_withdrawal completed detail hydration failed: rows=%d err=%v", len(rows), err)
	}
	if rows[0].Columns["tx_hash"].GetStringValue() != "0xhash_completed" || rows[0].Columns["explorer_url"].GetStringValue() != "https://tronscan.org/#/transaction/0xhash_completed" {
		t.Fatalf("expected hydrated tx_hash & explorer_url, got %+v", rows[0].Columns)
	}

	// 4c. List WITH tx_hash & explorer_url on signed payout-2 short-circuits with 0 detail calls.
	rows, err = executeQuery(t, srv, "paymos_e2e", "paymos_withdrawal",
		[]string{"withdrawal_id", "status", "tx_hash", "explorer_url"},
		map[string]*proto.Quals{"external_order_id": eqStringQual("external_order_id", "payout-2")}, nil)
	if err != nil || len(rows) != 1 {
		t.Fatalf("paymos_withdrawal signed short-circuit failed: rows=%d err=%v", len(rows), err)
	}
	if _, isNull := rows[0].Columns["tx_hash"].Value.(*proto.Column_NullValue); !isNull {
		t.Fatalf("expected NULL tx_hash on non-completed signed withdrawal, got %+v", rows[0].Columns["tx_hash"])
	}
	for _, id := range withdrawalDetailIDs {
		if id == testWdrID2 {
			t.Fatalf("hydrateWithdrawalDetail must short-circuit on non-completed withdrawal %s", testWdrID2)
		}
	}

	// 4d. List WITH tx_hash & explorer_url on payout-3 (HTTP 404 detail) returns row cleanly with NULL tx_hash.
	rows, err = executeQuery(t, srv, "paymos_e2e", "paymos_withdrawal",
		[]string{"withdrawal_id", "status", "tx_hash", "explorer_url"},
		map[string]*proto.Quals{"external_order_id": eqStringQual("external_order_id", "payout-3")}, nil)
	if err != nil || len(rows) != 1 {
		t.Fatalf("paymos_withdrawal 404 detail fallback failed: rows=%d err=%v", len(rows), err)
	}
	if _, isNull := rows[0].Columns["tx_hash"].Value.(*proto.Column_NullValue); !isNull {
		t.Fatalf("expected NULL tx_hash on 404 detail withdrawal, got %+v", rows[0].Columns["tx_hash"])
	}

	// 4e. Direct Get by withdrawal_id populates tx_hash & explorer_url in 1 call (short-circuiting hydrateWithdrawalDetail).
	beforeWdr1Hits := hits["/v1/withdrawals/"+testWdrID1]
	rows, err = executeQuery(t, srv, "paymos_e2e", "paymos_withdrawal",
		[]string{"withdrawal_id", "tx_hash", "explorer_url"},
		map[string]*proto.Quals{"withdrawal_id": eqStringQual("withdrawal_id", testWdrID1)}, nil)
	if err != nil || len(rows) != 1 || rows[0].Columns["tx_hash"].GetStringValue() != "0xhash_completed" {
		t.Fatalf("paymos_withdrawal Get failed: rows=%d err=%v", len(rows), err)
	}
	if hits["/v1/withdrawals/"+testWdrID1]-beforeWdr1Hits != 1 {
		t.Fatalf("paymos_withdrawal Get must make exactly 1 API call (no duplicate hydrate), got %d", hits["/v1/withdrawals/"+testWdrID1]-beforeWdr1Hits)
	}

	// 5. paymos_refund: RFC 3339 created_at '=' + Get by wdr_* ID.
	refQuals := map[string]*proto.Quals{
		"invoice_id": eqStringQual("invoice_id", testInvID1),
		"created_at": {Quals: []*proto.Qual{tsQual("created_at", "=", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))}},
	}
	rows, err = executeQuery(t, srv, "paymos_e2e", "paymos_refund",
		[]string{"withdrawal_id", "invoice_id", "mode", "first_sender"}, refQuals, nil)
	if err != nil || len(rows) != 1 {
		t.Fatalf("paymos_refund list Execute failed: rows=%d err=%v", len(rows), err)
	}
	if len(refundQueries) != 1 || !strings.Contains(refundQueries[0], "created_from=2026-01-01T00%3A00%3A00Z&created_to=2026-01-01T00%3A00%3A01Z") {
		t.Fatalf("unexpected refund query: %v", refundQueries)
	}
	rows, err = executeQuery(t, srv, "paymos_e2e", "paymos_refund",
		[]string{"withdrawal_id", "mode"}, map[string]*proto.Quals{"withdrawal_id": eqStringQual("withdrawal_id", testWdrRefID1)}, nil)
	if err != nil || len(rows) != 1 || rows[0].Columns["mode"].GetStringValue() != "overpayment" {
		t.Fatalf("paymos_refund Get failed: rows=%d err=%v", len(rows), err)
	}

	// 6. paymos_payment_channel: canonical pc_* prefix + obsolete pch_* short-circuiting to 0 HTTP calls.
	rows, err = executeQuery(t, srv, "paymos_e2e", "paymos_payment_channel",
		[]string{"id", "external_id", "networks"}, map[string]*proto.Quals{"id": eqStringQual("id", testPCID1)}, nil)
	if err != nil || len(rows) != 1 || rows[0].Columns["id"].GetStringValue() != testPCID1 {
		t.Fatalf("paymos_payment_channel Get failed: rows=%d err=%v", len(rows), err)
	}
	rows, err = executeQuery(t, srv, "paymos_e2e", "paymos_payment_channel",
		[]string{"id"}, map[string]*proto.Quals{"id": eqStringQual("id", "pch_74BPZFhr9qy9Uz2fbRkdJX")}, nil)
	if err != nil || len(rows) != 0 || hits["/v1/payment-channels/pch_74BPZFhr9qy9Uz2fbRkdJX"] != 0 {
		t.Fatalf("obsolete pch_* prefix must return 0 rows with 0 HTTP calls, got rows=%d err=%v", len(rows), err)
	}
}

func TestExecuteSharedRowsRemainingWithINAndLimitAndImpossiblePredicates(t *testing.T) {
	var pageCalls atomic.Int32
	srvHTTP := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pageCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"items": [
				{"invoice_id":"` + testInvID1 + `","project_id":"` + testPrjID1 + `","external_order_id":"o1","status":"paid","is_final":true,"is_test":true,"amount":"10.00","currency":"USDT","created_at":1700000100},
				{"invoice_id":"` + testInvID2 + `","project_id":"` + testPrjID1 + `","external_order_id":"o2","status":"paid_over","is_final":true,"is_test":true,"amount":"20.00","currency":"USDT","created_at":1700000200}
			],
			"next_cursor": "cur_never_needed"
		}`))
	}))
	defer srvHTTP.Close()

	cleanup := setTestClientOptions(
		paymosapi.WithTestLoopback(srvHTTP.URL, srvHTTP.Client().Transport),
		paymosapi.WithRetry(0, 0),
	)
	defer cleanup()

	srv := newTestPluginServer(t, "paymos_lim", `
api_key    = "pk_test_key"
api_secret = "sk_test_secret"
`)

	// LIMIT 1 with IN(...) must stop after 1 row and never fetch page 2.
	one := int64(1)
	rows, err := executeQuery(t, srv, "paymos_lim", "paymos_invoice",
		[]string{"invoice_id", "status"},
		map[string]*proto.Quals{"status": inStringQual("status", "paid", "paid_over")},
		&one)
	if err != nil {
		t.Fatalf("Execute LIMIT 1 failed: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("expected exactly 1 row for LIMIT 1, got %d", len(rows))
	}
	if got := pageCalls.Load(); got != 1 {
		t.Fatalf("expected 1 API page call for LIMIT 1, got %d", got)
	}

	// Impossible predicates must return 0 rows with 0 additional HTTP calls.
	before := pageCalls.Load()
	impossibleCases := []map[string]*proto.Quals{
		{"status": eqStringQual("status", "unknown_status")},
		{"project_id": eqStringQual("project_id", "not-a-project")},
		{"project_id": eqStringQual("project_id", " "+testPrjID1)}, // leading whitespace must NOT be trimmed
		{"external_order_id": eqStringQual("external_order_id", "")},
		{"created_at": {Quals: []*proto.Qual{tsQual("created_at", "<", time.Date(1969, 1, 1, 0, 0, 0, 0, time.UTC))}}},
		{"created_at": {Quals: []*proto.Qual{tsQual("created_at", ">=", time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC))}}},
	}
	for i, qm := range impossibleCases {
		rows, err := executeQuery(t, srv, "paymos_lim", "paymos_invoice", []string{"invoice_id"}, qm, nil)
		if err != nil || len(rows) != 0 {
			t.Fatalf("impossible case %d expected 0 rows/nil err, got rows=%d err=%v", i, len(rows), err)
		}
	}
	if pageCalls.Load() != before {
		t.Fatalf("impossible predicates must make 0 HTTP calls, made %d", pageCalls.Load()-before)
	}
}

func TestExecuteMaxPagesFailClosed(t *testing.T) {
	var page atomic.Int32
	srvHTTP := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := page.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"items":[],"next_cursor":"cur_%d"}`, n+1)
	}))
	defer srvHTTP.Close()

	cleanup := setTestClientOptions(
		paymosapi.WithTestLoopback(srvHTTP.URL, srvHTTP.Client().Transport),
		paymosapi.WithRetry(0, 0),
	)
	defer cleanup()

	srv := newTestPluginServer(t, "paymos_cap", `
api_key    = "pk_test_key"
api_secret = "sk_test_secret"
max_pages  = 2
`)

	_, err := executeQuery(t, srv, "paymos_cap", "paymos_invoice", []string{"invoice_id"}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "exceeded the 2-page limit") {
		t.Fatalf("expected fail-closed ErrMaxPagesExceeded after 2 pages, got err=%v", err)
	}
	if page.Load() != 2 {
		t.Fatalf("expected exactly 2 API pages fetched before failing closed, got %d", page.Load())
	}
}

func TestExecuteUpdateConnectionConfigsCacheInvalidationAndConcurrency(t *testing.T) {
	var (
		mu       sync.Mutex
		seenKeys []string
	)
	srvHTTP := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		mu.Lock()
		seenKeys = append(seenKeys, auth)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"currency":"USDT","available":"100.00"}]`))
	}))
	defer srvHTTP.Close()

	cleanup := setTestClientOptions(
		paymosapi.WithTestLoopback(srvHTTP.URL, srvHTTP.Client().Transport),
		paymosapi.WithRetry(0, 0),
	)
	defer cleanup()

	srv := newTestPluginServer(t, "paymos_cache", `
payout_api_key    = "rk_test_alpha"
payout_api_secret = "sk_test_alpha"
`)

	// Concurrent cold-start queries exercise singleflight cache lock under -race.
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rows, err := executeQuery(t, srv, "paymos_cache", "paymos_balance", []string{"currency"}, nil, nil)
			if err != nil {
				errs <- err
				return
			}
			if len(rows) != 1 {
				errs <- fmt.Errorf("expected 1 balance row, got %d", len(rows))
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent balance query failed: %v", err)
	}

	// Update connection config with new Payout credentials; fingerprinted cache key must switch immediately.
	_, err := srv.UpdateConnectionConfigs(&proto.UpdateConnectionConfigsRequest{
		Changed: []*proto.ConnectionConfig{
			{
				Connection: "paymos_cache",
				Plugin:     "paymos",
				Config: `
payout_api_key    = "rk_test_beta"
payout_api_secret = "sk_test_beta"
`,
			},
		},
	})
	if err != nil {
		t.Fatalf("UpdateConnectionConfigs failed: %v", err)
	}

	rows, err := executeQuery(t, srv, "paymos_cache", "paymos_balance", []string{"currency"}, nil, nil)
	if err != nil || len(rows) != 1 {
		t.Fatalf("post-update balance query failed: rows=%d err=%v", len(rows), err)
	}

	mu.Lock()
	lastAuth := seenKeys[len(seenKeys)-1]
	firstAuth := seenKeys[0]
	mu.Unlock()
	if !strings.HasPrefix(firstAuth, "HMAC-SHA256 rk_test_alpha:") {
		t.Fatalf("expected initial call to use rk_test_alpha, got %q", firstAuth)
	}
	if !strings.HasPrefix(lastAuth, "HMAC-SHA256 rk_test_beta:") {
		t.Fatalf("expected updated connection to use rk_test_beta (no stale cache), got %q", lastAuth)
	}
}

func TestQualExtractionNoTrimEmptyShortCircuitAndIntersection(t *testing.T) {
	// 1. No TrimSpace on SQL string qual values.
	d1 := &plugin.QueryData{
		Quals: plugin.KeyColumnQualMap{
			"external_id": {
				Name: "external_id",
				Quals: quals.QualSlice{
					{Column: "external_id", Operator: "=", Value: &proto.QualValue{Value: &proto.QualValue_StringValue{StringValue: " spaced "}}},
				},
			},
		},
	}
	val, present, empty := extractExactStringQual(d1, "external_id")
	if !present || empty || val != " spaced " {
		t.Fatalf("expected exact untrimmed value %q, got val=%q present=%v empty=%v", " spaced ", val, present, empty)
	}

	// 2. Exact empty string "" short-circuits to empty=true instead of full scan.
	d2 := &plugin.QueryData{
		Quals: plugin.KeyColumnQualMap{
			"project_id": {
				Name: "project_id",
				Quals: quals.QualSlice{
					{Column: "project_id", Operator: "=", Value: &proto.QualValue{Value: &proto.QualValue_StringValue{StringValue: ""}}},
				},
			},
		},
	}
	_, present, empty = extractExactStringQual(d2, "project_id")
	if !present || !empty {
		t.Fatalf("expected empty=true for exact '' qual, got present=%v empty=%v", present, empty)
	}

	// 3. Conflicting scalar AND quals (project_id = 'a' AND project_id = 'b') short-circuit to empty=true.
	d3 := &plugin.QueryData{
		Quals: plugin.KeyColumnQualMap{
			"project_id": {
				Name: "project_id",
				Quals: quals.QualSlice{
					{Column: "project_id", Operator: "=", Value: &proto.QualValue{Value: &proto.QualValue_StringValue{StringValue: "a"}}},
					{Column: "project_id", Operator: "=", Value: &proto.QualValue{Value: &proto.QualValue_StringValue{StringValue: "b"}}},
				},
			},
		},
	}
	_, present, empty = extractExactStringQual(d3, "project_id")
	if !present || !empty {
		t.Fatalf("expected empty=true for conflicting AND quals, got present=%v empty=%v", present, empty)
	}

	// 4. Multi-qual status intersection: (status IN ('paid', 'paid_over')) AND (status = 'paid') => ['paid'].
	d4 := &plugin.QueryData{
		Quals: plugin.KeyColumnQualMap{
			"status": {
				Name: "status",
				Quals: quals.QualSlice{
					{
						Column:   "status",
						Operator: "=",
						Value: &proto.QualValue{
							Value: &proto.QualValue_ListValue{
								ListValue: &proto.QualValueList{
									Values: []*proto.QualValue{
										{Value: &proto.QualValue_StringValue{StringValue: "paid"}},
										{Value: &proto.QualValue_StringValue{StringValue: "paid_over"}},
									},
								},
							},
						},
					},
					{Column: "status", Operator: "=", Value: &proto.QualValue{Value: &proto.QualValue_StringValue{StringValue: "paid"}}},
				},
			},
		},
	}
	statuses, empty := filterCanonicalStatuses(d4, paymosapi.IsValidInvoiceStatus)
	if empty || len(statuses) != 1 || statuses[0] != "paid" {
		t.Fatalf("expected intersected status ['paid'], got statuses=%v empty=%v", statuses, empty)
	}

	// Disjoint status AND quals => empty=true.
	d5 := &plugin.QueryData{
		Quals: plugin.KeyColumnQualMap{
			"status": {
				Name: "status",
				Quals: quals.QualSlice{
					{Column: "status", Operator: "=", Value: &proto.QualValue{Value: &proto.QualValue_StringValue{StringValue: "paid"}}},
					{Column: "status", Operator: "=", Value: &proto.QualValue{Value: &proto.QualValue_StringValue{StringValue: "expired"}}},
				},
			},
		},
	}
	if _, empty := filterCanonicalStatuses(d5, paymosapi.IsValidInvoiceStatus); !empty {
		t.Fatal("expected empty=true for disjoint status AND quals")
	}

	// 5. Timestamp clamping: negative created_from clamps to nil; >MaxPaymosUnixTimestamp created_to clamps to nil.
	d6 := &plugin.QueryData{
		Quals: plugin.KeyColumnQualMap{
			"created_at": {
				Name: "created_at",
				Quals: quals.QualSlice{
					{Column: "created_at", Operator: ">=", Value: &proto.QualValue{Value: &proto.QualValue_TimestampValue{TimestampValue: timestamppb.New(time.Date(1960, 1, 1, 0, 0, 0, 0, time.UTC))}}},
					{Column: "created_at", Operator: "<=", Value: &proto.QualValue{Value: &proto.QualValue_TimestampValue{TimestampValue: timestamppb.New(time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC))}}},
				},
			},
		},
	}
	from, to, emptyRange := extractUnixTimeBounds(d6, "created_at")
	if emptyRange || from != nil || to != nil {
		t.Fatalf("expected out-of-range permissive bounds clamped to unbounded nil/nil, got from=%v to=%v empty=%v", from, to, emptyRange)
	}
}

func TestAtomicCredentialResolutionWhitespaceRejectionAndSecurity(t *testing.T) {
	// 1. Partial HCL config must NOT mix with ambient environment variables.
	t.Setenv(envAPIKey, "pk_test_env")
	t.Setenv(envAPISecret, "sk_test_env")
	t.Setenv(envPayoutAPIKey, "rk_test_env")
	t.Setenv(envPayoutAPISecret, "sk_test_env")

	r1, err := resolveConfig(paymosConfig{APIKey: strPtr("pk_test_hcl_only")})
	if err != nil {
		t.Fatalf("resolveConfig unexpectedly failed: %v", err)
	}
	if _, _, err := r1.paymentCredentials(); err == nil || !strings.Contains(err.Error(), "both be set together") {
		t.Fatalf("expected atomic HCL pair error for payment credentials, got %v", err)
	}

	r2, err := resolveConfig(paymosConfig{PayoutAPIKey: strPtr("rk_test_hcl_only")})
	if err != nil {
		t.Fatalf("resolveConfig unexpectedly failed: %v", err)
	}
	if _, _, err := r2.payoutCredentials(); err == nil || !strings.Contains(err.Error(), "both be set together") {
		t.Fatalf("expected atomic HCL pair error for payout credentials, got %v", err)
	}

	// 2. Leading/trailing whitespace in credentials and base_url must fail closed (never trimmed).
	rWS, err := resolveConfig(paymosConfig{
		APIKey:    strPtr(" pk_test_key"),
		APISecret: strPtr("sk_test_secret"),
	})
	if err != nil {
		t.Fatalf("resolveConfig failed: %v", err)
	}
	if _, _, err := rWS.paymentCredentials(); err == nil {
		t.Fatal("expected leading whitespace in api_key to be rejected fail-closed")
	}

	if _, err := resolveConfig(paymosConfig{BaseURL: strPtr(" https://api.paymos.io")}); err == nil {
		t.Fatal("expected leading whitespace in base_url to be rejected fail-closed")
	}

	// 3. Bounds checks for base_url, timeout_seconds, max_pages.
	for _, badURL := range []string{"", "http://api.paymos.io", "https://evil.example.com", "https://api.paymos.io:8443", "https://api.paymos.io/v1", "https://127.0.0.1:8443"} {
		if _, err := resolveConfig(paymosConfig{BaseURL: strPtr(badURL)}); err == nil {
			t.Fatalf("expected bad base_url %q to be rejected", badURL)
		}
	}
	for _, badTimeout := range []int{0, -1, 31} {
		if _, err := resolveConfig(paymosConfig{TimeoutSeconds: intPtr(badTimeout)}); err == nil {
			t.Fatalf("expected invalid timeout_seconds %d to be rejected", badTimeout)
		}
	}
	for _, badMaxPages := range []int{0, -5, 1001} {
		if _, err := resolveConfig(paymosConfig{MaxPages: intPtr(badMaxPages)}); err == nil {
			t.Fatalf("expected invalid max_pages %d to be rejected", badMaxPages)
		}
	}

	// 4. End-to-end RFC 9457 secret redaction & repeated-cursor abort through srv.Execute.
	srvHTTP := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/invoices":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"items":[],"next_cursor":"cur_stuck"}`))
		case "/v1/balances":
			w.Header().Set("Content-Type", "application/problem+json; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"type":"https://paymos.io/docs/errors/codes#invalid_signature","title":"Unauthorized","status":401,"detail":"Rejected rk_test_leak99 with sk_test_secret99","code":"invalid_signature"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srvHTTP.Close()

	cleanup := setTestClientOptions(
		paymosapi.WithTestLoopback(srvHTTP.URL, srvHTTP.Client().Transport),
		paymosapi.WithRetry(0, 0),
	)
	defer cleanup()

	srv := newTestPluginServer(t, "paymos_sec", `
api_key           = "pk_test_key"
api_secret        = "sk_test_secret"
payout_api_key    = "rk_test_leak99"
payout_api_secret = "sk_test_secret99"
`)

	_, err = executeQuery(t, srv, "paymos_sec", "paymos_invoice", []string{"invoice_id"}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "same pagination cursor") {
		t.Fatalf("expected repeated cursor abort through srv.Execute, got %v", err)
	}

	_, err = executeQuery(t, srv, "paymos_sec", "paymos_balance", []string{"currency"}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "invalid_signature") {
		t.Fatalf("expected 401 RFC 9457 error through srv.Execute, got %v", err)
	}
	for _, secret := range []string{"rk_test_leak99", "sk_test_secret99"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("secret %q leaked in srv.Execute error: %q", secret, err.Error())
		}
	}
}
