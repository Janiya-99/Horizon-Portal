-- Phase 1 Double-Entry Accounting Queries

-- name: ListActiveChartOfAccounts :many
SELECT *
FROM chart_of_accounts
WHERE is_active = TRUE
ORDER BY account_code ASC;

-- name: GetAccountByCode :one
SELECT *
FROM chart_of_accounts
WHERE account_code = $1;

-- name: CreateAccountingPeriod :one
INSERT INTO accounting_periods (
    period_name,
    starts_on,
    ends_on,
    status
) VALUES (
    $1, $2, $3, $4
)
RETURNING *;

-- name: ListAccountingPeriods :many
SELECT *
FROM accounting_periods
ORDER BY starts_on DESC
LIMIT $1 OFFSET $2;

-- name: GetTrialBalance :many
SELECT
    coa.id,
    coa.account_code,
    coa.account_name,
    coa.account_type,
    COALESCE(SUM(jel.debit_cents), 0)::bigint AS total_debit_cents,
    COALESCE(SUM(jel.credit_cents), 0)::bigint AS total_credit_cents
FROM chart_of_accounts coa
LEFT JOIN journal_entry_lines jel ON jel.account_id = coa.id
WHERE coa.is_active = TRUE
GROUP BY coa.id, coa.account_code, coa.account_name, coa.account_type
ORDER BY coa.account_code ASC;

-- name: GetOpenAccountingPeriodForDate :one
SELECT *
FROM accounting_periods
WHERE status = 'OPEN'
  AND $1::date BETWEEN starts_on AND ends_on
LIMIT 1;

-- name: CloseAccountingPeriod :one
UPDATE accounting_periods
SET status    = 'CLOSED',
    closed_at = NOW(),
    closed_by = $2
WHERE id = $1
  AND status = 'OPEN'
RETURNING *;

-- name: CreateJournalEntry :one
INSERT INTO journal_entries (
    accounting_period_id,
    reference_type,
    reference_id,
    description,
    created_by
) VALUES (
    $1, $2, $3, $4, $5
)
RETURNING *;

-- name: CreateJournalEntryLine :one
INSERT INTO journal_entry_lines (
    journal_entry_id,
    account_id,
    debit_cents,
    credit_cents
) VALUES (
    $1, $2, $3, $4
)
RETURNING *;

-- name: ListJournalEntryLinesByEntry :many
SELECT jel.*, coa.account_code, coa.account_name, coa.account_type
FROM journal_entry_lines jel
JOIN chart_of_accounts coa ON coa.id = jel.account_id
WHERE jel.journal_entry_id = $1;

-- name: CreateExpenseVoucher :one
INSERT INTO expense_vouchers (
    voucher_number,
    category,
    description,
    amount_cents,
    receipt_s3_key,
    status,
    approved_by
) VALUES (
    $1, $2, $3, $4, $5, $6, $7
)
RETURNING *;

-- name: UpdateExpenseVoucherStatus :one
UPDATE expense_vouchers
SET status      = $2,
    approved_by = COALESCE($3, approved_by)
WHERE id = $1
RETURNING *;

-- name: CreateBankReconciliation :one
INSERT INTO bank_reconciliations (
    provider,
    statement_date,
    system_total_cents,
    gateway_total_cents,
    variance_cents,
    status,
    reconciled_by,
    reconciled_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8
)
RETURNING *;

-- name: ListBankReconciliations :many
SELECT *
FROM bank_reconciliations
ORDER BY statement_date DESC
LIMIT $1 OFFSET $2;

-- name: CreateProfitAllocationRecord :one
INSERT INTO profit_allocation_records (
    accounting_period_id,
    net_profit_cents,
    operations_reserve_cents,
    cooperative_fund_cents,
    status
) VALUES (
    $1, $2, $3, $4, $5
)
RETURNING *;

