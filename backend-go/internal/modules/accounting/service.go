package accounting

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/horizon-business-school/horizon-portal/backend-go/internal/platform/httperr"
	"github.com/horizon-business-school/horizon-portal/backend-go/internal/repository/db"
)

// JournalLineInput represents a single debit or credit line in a double-entry journal.
type JournalLineInput struct {
	AccountID   uuid.UUID `json:"account_id"`
	DebitCents  int64     `json:"debit_cents"`
	CreditCents int64     `json:"credit_cents"`
}

// PostJournalEntryInput represents a balanced double-entry journal posting request.
type PostJournalEntryInput struct {
	ReferenceType string             `json:"reference_type"`
	ReferenceID   uuid.UUID          `json:"reference_id"`
	Description   string             `json:"description"`
	PostedAt      time.Time          `json:"posted_at"`
	CreatedBy     uuid.UUID          `json:"created_by"`
	Lines         []JournalLineInput `json:"lines"`
}

// CreatePeriodRequest is the payload for POST /api/v1/admin/accounting/periods.
type CreatePeriodRequest struct {
	PeriodName string `json:"period_name"`
	StartsOn   string `json:"starts_on"`
	EndsOn     string `json:"ends_on"`
}

// AccountingPeriodDTO represents an accounting period record.
type AccountingPeriodDTO struct {
	ID         uuid.UUID `json:"id"`
	PeriodName string    `json:"period_name"`
	StartsOn   string    `json:"starts_on"`
	EndsOn     string    `json:"ends_on"`
	Status     string    `json:"status"`
}

// TrialBalanceAccountDTO represents one account row in the trial balance report.
type TrialBalanceAccountDTO struct {
	ID               uuid.UUID `json:"id"`
	AccountCode      string    `json:"account_code"`
	AccountName      string    `json:"account_name"`
	AccountType      string    `json:"account_type"`
	TotalDebitCents  int64     `json:"total_debit_cents"`
	TotalCreditCents int64     `json:"total_credit_cents"`
}

// TrialBalanceResponse summarizes account balances and double-entry equality.
type TrialBalanceResponse struct {
	Accounts          []TrialBalanceAccountDTO `json:"accounts"`
	TotalDebitsCents  int64                    `json:"total_debits_cents"`
	TotalCreditsCents int64                    `json:"total_credits_cents"`
	IsBalanced        bool                     `json:"is_balanced"`
}

// Service implements Phase 1 double-entry accounting operations.
type Service struct {
	queries *db.Queries
}

// NewService constructs an accounting Service.
func NewService(queries *db.Queries) *Service {
	return &Service{queries: queries}
}

// ValidateJournalLines enforces >= 2 lines, single-side positive amounts, and SUM(debit) == SUM(credit).
func ValidateJournalLines(lines []JournalLineInput) error {
	if len(lines) < 2 {
		return httperr.New(http.StatusBadRequest, "INVALID_JOURNAL_LINES", "journal entry must contain at least 2 lines")
	}

	var totalDebit, totalCredit int64
	for _, line := range lines {
		if line.AccountID == uuid.Nil {
			return httperr.New(http.StatusBadRequest, "INVALID_ACCOUNT_ID", "each journal line requires a valid account_id")
		}
		if line.DebitCents < 0 || line.CreditCents < 0 {
			return httperr.New(http.StatusBadRequest, "NEGATIVE_AMOUNT", "debit_cents and credit_cents cannot be negative")
		}
		hasDebit := line.DebitCents > 0
		hasCredit := line.CreditCents > 0
		if hasDebit == hasCredit {
			return httperr.New(http.StatusBadRequest, "INVALID_JOURNAL_SIDE", "each journal line must have either debit_cents > 0 or credit_cents > 0, never both or neither")
		}
		totalDebit += line.DebitCents
		totalCredit += line.CreditCents
	}

	if totalDebit != totalCredit {
		return httperr.New(http.StatusUnprocessableEntity, "UNBALANCED_JOURNAL_ENTRY", "sum of debit_cents must equal sum of credit_cents")
	}

	return nil
}

// PostBalancedJournalEntry validates period openness and double-entry balance, then inserts entry + lines in tx.
func (s *Service) PostBalancedJournalEntry(ctx context.Context, tx pgx.Tx, input PostJournalEntryInput) (uuid.UUID, error) {
	if err := ValidateJournalLines(input.Lines); err != nil {
		return uuid.Nil, err
	}
	if strings.TrimSpace(input.ReferenceType) == "" || input.ReferenceID == uuid.Nil {
		return uuid.Nil, httperr.New(http.StatusBadRequest, "INVALID_REFERENCE", "reference_type and reference_id are required")
	}
	if strings.TrimSpace(input.Description) == "" {
		return uuid.Nil, httperr.New(http.StatusBadRequest, "INVALID_DESCRIPTION", "description is required")
	}
	if input.CreatedBy == uuid.Nil {
		return uuid.Nil, httperr.New(http.StatusBadRequest, "INVALID_CREATED_BY", "created_by is required")
	}
	if input.PostedAt.IsZero() {
		input.PostedAt = time.Now().UTC()
	}

	qtx := s.queries.WithTx(tx)

	period, err := qtx.GetOpenAccountingPeriodForDate(ctx, pgtype.Date{Time: input.PostedAt.UTC(), Valid: true})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, httperr.New(http.StatusUnprocessableEntity, "NO_OPEN_ACCOUNTING_PERIOD", "no OPEN accounting period covers posted_at")
		}
		return uuid.Nil, httperr.Wrap(http.StatusInternalServerError, "PERIOD_LOOKUP_FAILED", "failed to verify open accounting period", err)
	}

	entry, err := qtx.CreateJournalEntry(ctx, db.CreateJournalEntryParams{
		AccountingPeriodID: period.ID,
		ReferenceType:      strings.TrimSpace(input.ReferenceType),
		ReferenceID:        pgtype.UUID{Bytes: input.ReferenceID, Valid: true},
		Description:        strings.TrimSpace(input.Description),
		CreatedBy:          pgtype.UUID{Bytes: input.CreatedBy, Valid: true},
	})
	if err != nil {
		return uuid.Nil, httperr.Wrap(http.StatusInternalServerError, "JOURNAL_CREATE_FAILED", "failed to create journal entry", err)
	}

	for _, line := range input.Lines {
		if _, err := qtx.CreateJournalEntryLine(ctx, db.CreateJournalEntryLineParams{
			JournalEntryID: entry.ID,
			AccountID:      pgtype.UUID{Bytes: line.AccountID, Valid: true},
			DebitCents:     line.DebitCents,
			CreditCents:    line.CreditCents,
		}); err != nil {
			return uuid.Nil, httperr.Wrap(http.StatusInternalServerError, "JOURNAL_LINE_CREATE_FAILED", "failed to create journal entry line", err)
		}
	}

	return uuid.UUID(entry.ID.Bytes), nil
}

// CreatePeriod opens a new accounting period.
func (s *Service) CreatePeriod(ctx context.Context, req CreatePeriodRequest) (*AccountingPeriodDTO, error) {
	req.PeriodName = strings.TrimSpace(req.PeriodName)
	if req.PeriodName == "" {
		return nil, httperr.New(http.StatusBadRequest, "INVALID_PERIOD_NAME", "period_name is required")
	}

	startsOn, err := time.Parse("2006-01-02", strings.TrimSpace(req.StartsOn))
	if err != nil {
		return nil, httperr.New(http.StatusBadRequest, "INVALID_STARTS_ON", "starts_on must be YYYY-MM-DD")
	}
	endsOn, err := time.Parse("2006-01-02", strings.TrimSpace(req.EndsOn))
	if err != nil {
		return nil, httperr.New(http.StatusBadRequest, "INVALID_ENDS_ON", "ends_on must be YYYY-MM-DD")
	}
	if endsOn.Before(startsOn) {
		return nil, httperr.New(http.StatusBadRequest, "INVALID_DATE_RANGE", "ends_on must be on or after starts_on")
	}

	created, err := s.queries.CreateAccountingPeriod(ctx, db.CreateAccountingPeriodParams{
		PeriodName: req.PeriodName,
		StartsOn:   pgtype.Date{Time: startsOn, Valid: true},
		EndsOn:     pgtype.Date{Time: endsOn, Valid: true},
		Status:     "OPEN",
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, httperr.New(http.StatusConflict, "PERIOD_EXISTS", "accounting period with this name already exists")
		}
		return nil, httperr.Wrap(http.StatusInternalServerError, "PERIOD_CREATE_FAILED", "failed to create accounting period", err)
	}

	return &AccountingPeriodDTO{
		ID:         uuid.UUID(created.ID.Bytes),
		PeriodName: created.PeriodName,
		StartsOn:   created.StartsOn.Time.Format("2006-01-02"),
		EndsOn:     created.EndsOn.Time.Format("2006-01-02"),
		Status:     created.Status,
	}, nil
}

// GetTrialBalance aggregates chart_of_accounts with journal_entry_lines and verifies debit == credit.
func (s *Service) GetTrialBalance(ctx context.Context) (*TrialBalanceResponse, error) {
	rows, err := s.queries.GetTrialBalance(ctx)
	if err != nil {
		return nil, httperr.Wrap(http.StatusInternalServerError, "TRIAL_BALANCE_FAILED", "failed to compute trial balance", err)
	}

	accounts := make([]TrialBalanceAccountDTO, 0, len(rows))
	var totalDebits, totalCredits int64
	for _, r := range rows {
		accounts = append(accounts, TrialBalanceAccountDTO{
			ID:               uuid.UUID(r.ID.Bytes),
			AccountCode:      r.AccountCode,
			AccountName:      r.AccountName,
			AccountType:      r.AccountType,
			TotalDebitCents:  r.TotalDebitCents,
			TotalCreditCents: r.TotalCreditCents,
		})
		totalDebits += r.TotalDebitCents
		totalCredits += r.TotalCreditCents
	}

	return &TrialBalanceResponse{
		Accounts:          accounts,
		TotalDebitsCents:  totalDebits,
		TotalCreditsCents: totalCredits,
		IsBalanced:        totalDebits == totalCredits,
	}, nil
}

