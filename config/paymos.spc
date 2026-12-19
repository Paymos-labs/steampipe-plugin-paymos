connection "paymos" {
  plugin = "paymos-labs/paymos"

  # Recommended: leave credentials commented here and provide them via environment variables
  # so API secrets are never stored in plaintext config files:
  #   export PAYMOS_API_KEY="pk_test_..."          # or pk_live_... (invoices, refunds, payment channels)
  #   export PAYMOS_API_SECRET="sk_test_..."       # or sk_live_...
  #   export PAYMOS_PAYOUT_API_KEY="rk_test_..."   # or rk_live_... (balances, withdrawals)
  #   export PAYMOS_PAYOUT_API_SECRET="sk_test_..." # or sk_live_...
  #
  # Both Production (pk_live_* / rk_live_*) and Sandbox (pk_test_* / rk_test_*) share
  # the single Paymos Merchant API host https://api.paymos.io.
  # Each credential pair is resolved atomically: if either key or secret is set in HCL,
  # both must be set in HCL (no mixing with ambient environment variables).
  # Documentation: https://paymos.io/docs/overview

  # Payment key credentials (used by paymos_invoice, paymos_refund, paymos_payment_channel):
  # api_key    = "pk_test_example"
  # api_secret = "sk_test_example"

  # Payout key credentials (used by paymos_balance, paymos_withdrawal):
  # payout_api_key    = "rk_test_example"
  # payout_api_secret = "sk_test_example"

  # Canonical Paymos Merchant API base URL (strictly pinned to https://api.paymos.io):
  # base_url = "https://api.paymos.io"

  # HTTP client timeout in seconds (1-30, default 15):
  # timeout_seconds = 15

  # Maximum paginated API pages per list query (1-1000, default 100).
  # Fails closed with an error if next_cursor remains non-null at the cap:
  # max_pages = 100
}
