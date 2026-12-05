# Reporting module

`reporting` owns the read-only financial projections used by the dashboard,
HTML reports, and JSON report endpoints. It keeps SQLite joins, aggregation,
cash-classification behavior, and Jakarta business-period rules behind one
module shared by both transports.

## Boundary

- Transport handlers parse request parameters and format HTML or JSON.
- `Module` executes dashboard and financial-report queries.
- Account selection remains in `internal/account`; reporting accepts an
  account ID for general-ledger projections.
- The module is read-only and uses the concrete SQLite schema directly.

## Year-end

The fiscal year is January to December. The balance sheet splits profit to date
into `prior_years_earnings` and `current_year_earnings` on every read, so there
is no closing journal. `retained_earnings` stays their total. Locking the books
through 31 December finishes a year.

## Cash flow classification

The cash flow statement uses the direct method (IAS 7 / PSAK 207). Posted
journals that touch a cash account are classified by their non-cash accounts:

- Financing: equity accounts, `2-2xxx` loans, and `2-1300` shareholder advances.
- Investing: `1-2xxx` fixed assets.
- Operating: everything else.

`accounts.cash_flow_category` overrides this mapping per account. Receipts and
payments stay on separate lines. Cash received is split over the journal's
non-cash credits and cash paid over its non-cash debits, pro rata in integer
rupiah, so a loan-financed part of a purchase is left out. Cash beyond the
non-cash lines is a transfer and appears only in the per-account breakdown.

Closing cash is read from the ledger, not derived from the sections. A warning
is raised when an account's balance, after each journal in date and ID order,
drops below zero.
