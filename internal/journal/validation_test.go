package journal_test

import (
	"context"
	"errors"
	"testing"

	"github.com/naufal/latasya-erp/internal/journal"
	"github.com/naufal/latasya-erp/internal/model"
	"github.com/naufal/latasya-erp/internal/testutil"
)

func TestInvalidEntriesNameTheFieldAndPostNothing(t *testing.T) {
	ctx := context.Background()
	db := testutil.SetupTestDB(t)
	m := journal.New(db)
	actor := journal.Actor{UserID: 1, CanManageJournals: true, CanManageIncome: true, CanManageExpenses: true}
	cash, revenue, expense := accountID(t, db, model.AccountTypeAsset), accountID(t, db, model.AccountTypeRevenue), accountID(t, db, model.AccountTypeExpense)
	ok := []journal.Line{{AccountID: cash, Debit: 100}, {AccountID: revenue, Credit: 100}}
	manual := func(date, description string, lines ...journal.Line) func() error {
		return func() error {
			_, err := m.CreateManual(ctx, actor, journal.ManualDraft{EntryDate: date, Description: description, Lines: lines})
			return err
		}
	}
	for name, tc := range map[string]struct {
		field string
		run   func() error
	}{
		"no date":          {"entry_date", manual("", "x", ok...)},
		"blank text":       {"description", manual("2026-08-01", "  ", ok...)},
		"one line":         {"lines", manual("2026-08-01", "x", ok[0])},
		"too many lines":   {"lines", manual("2026-08-01", "x", make([]journal.Line, 101)...)},
		"no account":       {"lines[0].account_id", manual("2026-08-01", "x", journal.Line{Debit: 100}, ok[1])},
		"negative debit":   {"lines[0].debit", manual("2026-08-01", "x", journal.Line{AccountID: cash, Debit: -100}, ok[1])},
		"negative credit":  {"lines[1].credit", manual("2026-08-01", "x", ok[0], journal.Line{AccountID: revenue, Credit: -100})},
		"empty line":       {"lines[2]", manual("2026-08-01", "x", ok[0], ok[1], journal.Line{AccountID: cash})},
		"debit and credit": {"lines[0]", manual("2026-08-01", "x", journal.Line{AccountID: cash, Debit: 100, Credit: 100}, ok[1])},
		"unbalanced":       {"balance", manual("2026-08-01", "x", ok[0], journal.Line{AccountID: revenue, Credit: 99})},
		"income into expense account": {"accounts", func() error {
			_, err := m.CreateIncome(ctx, actor, journal.IncomeDraft{EntryDate: "2026-08-01", Description: "x", Amount: 1, RevenueAccount: expense, DepositAccount: cash})
			return err
		}},
		"expense paid from itself": {"accounts", func() error {
			_, err := m.CreateExpense(ctx, actor, journal.ExpenseDraft{EntryDate: "2026-08-01", Description: "x", Amount: 1, ExpenseAccount: expense, PaymentAccount: expense})
			return err
		}},
		"unknown vehicle": {"vehicle_id", func() error {
			_, err := m.CreateExpense(ctx, actor, journal.ExpenseDraft{EntryDate: "2026-08-01", Description: "x", Amount: 1, ExpenseAccount: expense, PaymentAccount: cash, VehicleID: 9999})
			return err
		}},
	} {
		var validation *journal.ValidationError
		if err := tc.run(); !errors.As(err, &validation) || validation.Fields[tc.field] == "" {
			t.Errorf("%s: want field %q, got %#v", name, tc.field, err)
		}
	}
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM journal_entries").Scan(&n); err != nil || n != 0 {
		t.Errorf("%d entries posted, err %v", n, err)
	}
}
