package paymos

// ServerTime is the payload returned by GET /v1/time.
type ServerTime struct {
	ServerTime int64 `json:"server_time"`
}

// Balance represents a single merchant asset entry returned by GET /v1/balances.
// Paymos returns available balances per asset as a top-level JSON array [{currency, available}].
type Balance struct {
	Currency  string `json:"currency"`
	Available string `json:"available"`
}

// InvoiceProduct represents an optional checkout line item on an invoice.
type InvoiceProduct struct {
	Title       string  `json:"title"`
	Description *string `json:"description,omitempty"`
	Quantity    int     `json:"quantity"`
	UnitAmount  string  `json:"unit_amount"`
}

// InvoiceOrder represents the order object embedded in GET /v1/invoices/{id}.
type InvoiceOrder struct {
	ExternalID string           `json:"external_id"`
	ClientID   *string          `json:"client_id,omitempty"`
	PriceID    *string          `json:"price_id,omitempty"`
	Amount     string           `json:"amount"`
	Currency   string           `json:"currency"`
	Network    *string          `json:"network,omitempty"`
	Products   []InvoiceProduct `json:"products,omitempty"`
}

// InvoiceTransfer represents an incoming blockchain transfer recorded on an invoice.
type InvoiceTransfer struct {
	TxHash                  string  `json:"tx_hash"`
	Amount                  string  `json:"amount"`
	Status                  string  `json:"status"`
	CreatedAt               int64   `json:"created_at"`
	ConfirmedAt             *int64  `json:"confirmed_at,omitempty"`
	RequiredConfirmations   *int    `json:"required_confirmations,omitempty"`
	EstimatedConfirmationAt *int64  `json:"estimated_confirmation_at,omitempty"`
	ExplorerURL             *string `json:"explorer_url,omitempty"`
}

// InvoicePayment represents payment allocation and settlement details on GET /v1/invoices/{id}.
type InvoicePayment struct {
	Currency        string            `json:"currency"`
	Network         string            `json:"network"`
	ChainID         int64             `json:"chain_id"`
	ContractAddress *string           `json:"contract_address,omitempty"`
	Expected        string            `json:"expected"`
	Address         *string           `json:"address,omitempty"`
	ExchangeRate    *string           `json:"exchange_rate,omitempty"`
	Paid            *string           `json:"paid,omitempty"`
	Remaining       *string           `json:"remaining,omitempty"`
	Fee             *string           `json:"fee,omitempty"`
	Net             *string           `json:"net,omitempty"`
	Transfers       []InvoiceTransfer `json:"transfers,omitempty"`
}

// Invoice represents a full invoice returned by GET /v1/invoices/{id}.
type Invoice struct {
	InvoiceID   string          `json:"invoice_id"`
	ProjectID   string          `json:"project_id"`
	Status      string          `json:"status"`
	IsFinal     bool            `json:"is_final"`
	IsTest      bool            `json:"is_test"`
	PaymentURL  string          `json:"payment_url"`
	Order       InvoiceOrder    `json:"order"`
	Payment     *InvoicePayment `json:"payment,omitempty"`
	CreatedAt   int64           `json:"created_at"`
	UpdatedAt   int64           `json:"updated_at"`
	ExpiresAt   *int64          `json:"expires_at,omitempty"`
	CompletedAt *int64          `json:"completed_at,omitempty"`
	PaidLateAt  *int64          `json:"paid_late_at,omitempty"`
}

// InvoiceListItem represents one entry returned by GET /v1/invoices.
type InvoiceListItem struct {
	InvoiceID       string  `json:"invoice_id"`
	ProjectID       string  `json:"project_id"`
	ExternalOrderID string  `json:"external_order_id"`
	ClientID        *string `json:"client_id,omitempty"`
	Status          string  `json:"status"`
	IsFinal         bool    `json:"is_final"`
	IsTest          bool    `json:"is_test"`
	Amount          string  `json:"amount"`
	Currency        string  `json:"currency"`
	Network         *string `json:"network,omitempty"`
	CreatedAt       int64   `json:"created_at"`
	ExpiresAt       *int64  `json:"expires_at,omitempty"`
	CompletedAt     *int64  `json:"completed_at,omitempty"`
	PaidLateAt      *int64  `json:"paid_late_at,omitempty"`
}

// ListInvoicesOptions specifies filters and keyset pagination for GET /v1/invoices.
type ListInvoicesOptions struct {
	Limit           int
	Cursor          string
	Statuses        []string
	ProjectID       string
	ExternalOrderID string
	CreatedFrom     *int64
	CreatedTo       *int64
}

// Withdrawal represents a payout entry returned by GET /v1/withdrawals or GET /v1/withdrawals/{id}.
type Withdrawal struct {
	WithdrawalID       string  `json:"withdrawal_id"`
	ExternalOrderID    string  `json:"external_order_id"`
	Status             string  `json:"status"`
	IsFinal            bool    `json:"is_final"`
	IsTest             bool    `json:"is_test"`
	Amount             string  `json:"amount"`
	Fee                *string `json:"fee,omitempty"`
	Currency           string  `json:"currency"`
	Network            string  `json:"network"`
	DestinationAddress string  `json:"destination_address"`
	TxHash             *string `json:"tx_hash,omitempty"`
	ExplorerURL        *string `json:"explorer_url,omitempty"`
	CreatedAt          int64   `json:"created_at"`
	CompletedAt        *int64  `json:"completed_at,omitempty"`
	FailedAt           *int64  `json:"failed_at,omitempty"`
	CancelledAt        *int64  `json:"cancelled_at,omitempty"`
}

// ListWithdrawalsOptions specifies filters and keyset pagination for GET /v1/withdrawals.
type ListWithdrawalsOptions struct {
	Limit           int
	Cursor          string
	Statuses        []string
	ExternalOrderID string
	CreatedFrom     *int64
	CreatedTo       *int64
}

// Refund represents a server-calculated invoice refund returned by GET /v1/refunds or GET /v1/refunds/{id}.
// Refund identifiers share the withdrawal_id space.
type Refund struct {
	Withdrawal
	InvoiceID   string  `json:"invoice_id"`
	Mode        string  `json:"mode"`
	FirstSender string  `json:"first_sender"`
	Type        *string `json:"type,omitempty"`
	ProjectID   *string `json:"project_id,omitempty"`
}

// ListRefundsOptions specifies filters and keyset pagination for GET /v1/refunds.
// CreatedFrom and CreatedTo are RFC 3339 timestamps with timezone (e.g. 2026-01-01T00:00:00Z).
type ListRefundsOptions struct {
	Limit       int
	Cursor      string
	InvoiceID   string
	Statuses    []string
	CreatedFrom string
	CreatedTo   string
}

// PaymentChannelToken represents an enabled asset on a payment channel network rail.
type PaymentChannelToken struct {
	Symbol         string  `json:"symbol"`
	MinimumDeposit *string `json:"minimum_deposit,omitempty"`
}

// PaymentChannelNetwork represents a provisioned network rail on a payment channel.
type PaymentChannelNetwork struct {
	Network string                `json:"network"`
	Status  string                `json:"status"`
	Address *string               `json:"address,omitempty"`
	Tokens  []PaymentChannelToken `json:"tokens"`
}

// PaymentChannel represents a permanent deposit channel returned by GET /v1/payment-channels
// or GET /v1/payment-channels/{id}.
type PaymentChannel struct {
	ID                  string                  `json:"id"`
	ProjectID           string                  `json:"project_id"`
	ExternalID          string                  `json:"external_id"`
	Status              string                  `json:"status"`
	IsAcceptingPayments bool                    `json:"is_accepting_payments"`
	IsFullyProvisioned  bool                    `json:"is_fully_provisioned"`
	IsTest              bool                    `json:"is_test"`
	AppliedFeePercent   float64                 `json:"applied_fee_percent"`
	CustomerFeePercent  int                     `json:"customer_fee_percent"`
	Networks            []PaymentChannelNetwork `json:"networks"`
	CreatedAt           int64                   `json:"created_at"`
	UpdatedAt           int64                   `json:"updated_at"`
}

// ListPaymentChannelsOptions specifies filters and keyset pagination for GET /v1/payment-channels.
type ListPaymentChannelsOptions struct {
	Limit      int
	Cursor     string
	Statuses   []string
	ProjectID  string
	ExternalID string
}

// Page represents a cursor-paginated response envelope returned by Paymos list endpoints.
type Page[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"next_cursor"`
}
