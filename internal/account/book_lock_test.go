package account_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/naufal/latasya-erp/internal/account"
	"github.com/naufal/latasya-erp/internal/model"
	"github.com/naufal/latasya-erp/internal/testutil"
)

// Reclassifying an account would rewrite reports of locked months.
func TestUpdateCannotReclassifyAccountInLockedBooks(t *testing.T) {
	ctx := context.Background()
	db := testutil.SetupTestDB(t)
	m := account.New(db)
	actor := account.Actor{UserID: 1, CanManage: true}
	create := func(code string) int {
		a, err := m.Create(ctx, actor, account.Draft{Code: code, Name: code, AccountType: model.AccountTypeAsset, NormalBalance: "debit", IsActive: true})
		if err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	used, unused := create("T-USED"), create("T-UNUSED")
	if _, err := testutil.CreateJournalEntry(db, &model.JournalEntry{EntryDate: "2026-03-31", Description: "x", SourceType: model.SourceManual, IsPosted: true, CreatedBy: 1},
		[]model.JournalLine{{AccountID: used, Debit: 100}, {AccountID: systemAccountID(t, db), Credit: 100}}); err != nil {
		t.Fatal(err)
	}
	base := account.Draft{Code: "T-USED", Name: "Renamed", AccountType: model.AccountTypeAsset, NormalBalance: "debit", IsActive: true}
	asExpense, asCash, asInvesting := base, base, base
	asExpense.AccountType = model.AccountTypeExpense
	asCash.IsCash = true
	asInvesting.CashFlowCategory = "investing"
	changes := map[string]account.Draft{"account_type": asExpense, "is_cash": asCash, "cash_flow_category": asInvesting}

	lock := func(date any) {
		t.Helper()
		if _, err := db.Exec("UPDATE company_profile SET books_locked_through=?", date); err != nil {
			t.Fatal(err)
		}
	}
	lock("2026-03-31")
	for field, d := range changes {
		var validation *account.ValidationError
		if _, err := m.Update(ctx, actor, used, d); !errors.As(err, &validation) || validation.Fields[field] == "" {
			t.Errorf("%s: got %v", field, err)
		}
	}
	if _, err := m.Update(ctx, actor, used, base); err != nil {
		t.Errorf("rename should stay allowed: %v", err)
	}
	free := asExpense
	free.Code = "T-UNUSED"
	if _, err := m.Update(ctx, actor, unused, free); err != nil {
		t.Errorf("unused account should stay editable: %v", err)
	}
	for _, date := range []any{"2026-03-30", nil} { // entry is after the lock, then no lock
		lock(date)
		for field, d := range changes {
			if _, err := m.Update(ctx, actor, used, d); err != nil {
				t.Errorf("lock %v, %s: %v", date, field, err)
			}
			if _, err := m.Update(ctx, actor, used, base); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestSystemAccountStructureIsFixed(t *testing.T) {
	ctx := context.Background()
	db := testutil.SetupTestDB(t)
	m := account.New(db)
	s, err := m.Get(ctx, systemAccountID(t, db))
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Update(ctx, account.Actor{UserID: 1, CanManage: true}, s.ID, account.Draft{
		Code: "X", Name: s.Name, AccountType: model.AccountTypeExpense, NormalBalance: "credit", IsActive: !s.IsActive, IsCash: false})
	var validation *account.ValidationError
	if !errors.As(err, &validation) {
		t.Fatalf("got %v", err)
	}
	for _, field := range []string{"code", "account_type", "normal_balance", "is_active"} {
		if validation.Fields[field] == "" {
			t.Errorf("%s change was accepted on a system account", field)
		}
	}
}

func systemAccountID(t *testing.T, db *sql.DB) (id int) {
	t.Helper()
	if err := db.QueryRow("SELECT id FROM accounts WHERE code='1-1001'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}
