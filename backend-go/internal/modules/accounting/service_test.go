package accounting

import (
	"testing"

	"github.com/google/uuid"
)

func TestValidateJournalLines(t *testing.T) {
	acc1 := uuid.New()
	acc2 := uuid.New()

	cases := []struct {
		name    string
		lines   []JournalLineInput
		wantErr bool
	}{
		{
			name: "valid balanced entry",
			lines: []JournalLineInput{
				{AccountID: acc1, DebitCents: 150000, CreditCents: 0},
				{AccountID: acc2, DebitCents: 0, CreditCents: 150000},
			},
			wantErr: false,
		},
		{
			name: "fewer than 2 lines",
			lines: []JournalLineInput{
				{AccountID: acc1, DebitCents: 1000, CreditCents: 0},
			},
			wantErr: true,
		},
		{
			name: "both debit and credit on same line",
			lines: []JournalLineInput{
				{AccountID: acc1, DebitCents: 1000, CreditCents: 500},
				{AccountID: acc2, DebitCents: 0, CreditCents: 500},
			},
			wantErr: true,
		},
		{
			name: "zero debit and zero credit",
			lines: []JournalLineInput{
				{AccountID: acc1, DebitCents: 0, CreditCents: 0},
				{AccountID: acc2, DebitCents: 0, CreditCents: 1000},
			},
			wantErr: true,
		},
		{
			name: "unbalanced debits and credits",
			lines: []JournalLineInput{
				{AccountID: acc1, DebitCents: 150000, CreditCents: 0},
				{AccountID: acc2, DebitCents: 0, CreditCents: 100000},
			},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateJournalLines(tc.lines)
			if (err != nil) != tc.wantErr {
				t.Fatalf("ValidateJournalLines() err = %v, wantErr = %v", err, tc.wantErr)
			}
		})
	}
}

