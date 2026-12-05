package company_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/naufal/latasya-erp/internal/bill"
	"github.com/naufal/latasya-erp/internal/company"
	"github.com/naufal/latasya-erp/internal/creditnote"
	"github.com/naufal/latasya-erp/internal/invoice"
	"github.com/naufal/latasya-erp/internal/journal"
	"github.com/naufal/latasya-erp/internal/model"
	"github.com/naufal/latasya-erp/internal/testutil"
)

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func accountID(t *testing.T, db *sql.DB, code string) int {
	t.Helper()
	var id int
	if err := db.QueryRow("SELECT id FROM accounts WHERE code=?", code).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// Every path that writes a journal must respect the lock, and work again once
// the lock is moved back.
func TestBookLockBlocksEveryJournalWrite(t *testing.T) {
	const closed, open = "2026-03-31", "2026-04-01"
	ctx := context.Background()
	db := testutil.SetupTestDB(t)
	books := company.New(db)
	admin := company.Actor{UserID: 1, CanManage: true}
	cash, revenue, fuel := accountID(t, db, "1-1001"), accountID(t, db, "4-1001"), accountID(t, db, "5-1001")

	customer := &model.Contact{Name: "Customer", ContactType: "customer", IsActive: true}
	supplier := &model.Contact{Name: "Supplier", ContactType: "supplier", IsActive: true}
	for _, c := range []*model.Contact{customer, supplier} {
		if err := testutil.CreateContact(db, c); err != nil {
			t.Fatal(err)
		}
	}

	journals, ja := journal.New(db), journal.Actor{UserID: 1, CanManageJournals: true, CanManageIncome: true, CanManageExpenses: true}
	manual := func(date string) journal.ManualDraft {
		return journal.ManualDraft{EntryDate: date, Description: "x", Lines: []journal.Line{{AccountID: cash, Debit: 1000}, {AccountID: revenue, Credit: 1000}}}
	}
	income := func(date string) journal.IncomeDraft {
		return journal.IncomeDraft{EntryDate: date, Description: "x", Amount: 1000, RevenueAccount: revenue, DepositAccount: cash}
	}
	expense := func(date string) journal.ExpenseDraft {
		return journal.ExpenseDraft{EntryDate: date, Description: "x", Amount: 1000, ExpenseAccount: fuel, PaymentAccount: cash}
	}
	entry := must[*model.JournalEntry](t)
	closedManual, openManual := entry(journals.CreateManual(ctx, ja, manual(closed))), entry(journals.CreateManual(ctx, ja, manual(open)))
	lockedManual := entry(journals.CreateManual(ctx, ja, manual(closed)))
	closedIncome, closedExpense := entry(journals.CreateIncome(ctx, ja, income(closed))), entry(journals.CreateExpense(ctx, ja, expense(closed)))

	invoices, ia := invoice.New(db), invoice.Actor{UserID: 1, CanManage: true}
	newInvoice := func() int {
		return must[*model.Invoice](t)(invoices.Create(ctx, ia, invoice.Draft{ContactID: customer.ID, InvoiceDate: closed, DueDate: open,
			Lines: []invoice.DraftLine{{Description: "x", Quantity: 100, UnitPrice: 1000, AccountID: revenue}}})).ID
	}
	draftInvoice, sentInvoice := newInvoice(), newInvoice()
	must[*model.Invoice](t)(invoices.Send(ctx, ia, sentInvoice))

	bills, ba := bill.New(db), bill.Actor{UserID: 1, CanManage: true}
	newBill := func() int {
		return must[*model.Bill](t)(bills.Create(ctx, ba, bill.Draft{ContactID: supplier.ID, BillDate: closed, DueDate: open,
			Lines: []bill.Line{{Description: "x", Quantity: 100, UnitPrice: 1000, AccountID: fuel}}})).ID
	}
	draftBill, receivedBill := newBill(), newBill()
	must[*model.Bill](t)(bills.Receive(ctx, ba, receivedBill))

	notes, ca := creditnote.New(db), creditnote.Actor{UserID: 1, CanManage: true}
	newNote := func() int {
		return must[*model.CreditNote](t)(notes.Create(ctx, ca, creditnote.Draft{ContactID: customer.ID, Date: closed, Reason: model.CreditNoteReasonOther,
			Lines: []creditnote.Line{{Description: "x", Quantity: 100, UnitPrice: 1000, AccountID: revenue}}})).ID
	}
	draftNote, issuedNote := newNote(), newNote()
	must[*model.CreditNote](t)(notes.Issue(ctx, ca, issuedNote))

	writes := []struct {
		name string
		run  func() error
	}{
		{"create manual", func() error { _, err := journals.CreateManual(ctx, ja, manual(closed)); return err }},
		{"create income", func() error { _, err := journals.CreateIncome(ctx, ja, income(closed)); return err }},
		{"create expense", func() error { _, err := journals.CreateExpense(ctx, ja, expense(closed)); return err }},
		{"move into locked month", func() error { _, err := journals.UpdateManual(ctx, ja, openManual.ID, manual(closed)); return err }},
		{"move out of locked month", func() error { _, err := journals.UpdateManual(ctx, ja, closedManual.ID, manual(open)); return err }},
		{"update income", func() error { _, err := journals.UpdateIncome(ctx, ja, closedIncome.ID, income(closed)); return err }},
		{"update expense", func() error { _, err := journals.UpdateExpense(ctx, ja, closedExpense.ID, expense(closed)); return err }},
		{"delete manual", func() error { _, err := journals.DeleteManual(ctx, ja, lockedManual.ID); return err }},
		{"delete income", func() error { _, err := journals.DeleteIncome(ctx, ja, closedIncome.ID); return err }},
		{"delete expense", func() error { _, err := journals.DeleteExpense(ctx, ja, closedExpense.ID); return err }},
		{"send invoice", func() error { _, err := invoices.Send(ctx, ia, draftInvoice); return err }},
		{"invoice payment", func() error {
			_, err := invoices.RecordPayment(ctx, ia, sentInvoice, invoice.Payment{Amount: 400, Date: closed, AccountID: cash})
			return err
		}},
		{"receive bill", func() error { _, err := bills.Receive(ctx, ba, draftBill); return err }},
		{"bill payment", func() error {
			_, err := bills.RecordPayment(ctx, ba, receivedBill, bill.Payment{Amount: 400, PaymentDate: closed, PaymentAccount: cash})
			return err
		}},
		{"issue credit note", func() error { _, err := notes.Issue(ctx, ca, draftNote); return err }},
		{"void credit note", func() error { _, err := notes.Void(ctx, ca, issuedNote); return err }},
	}

	if err := books.LockBooks(ctx, admin, closed); err != nil {
		t.Fatal(err)
	}
	snapshot := func() (s string) {
		t.Helper()
		if err := db.QueryRow(`SELECT (SELECT group_concat(id||entry_date||description) FROM journal_entries) || (SELECT COUNT(*) FROM journal_lines)`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := snapshot()
	for _, w := range writes {
		err := w.run()
		var jc *journal.ConflictError
		var ic *invoice.ConflictError
		var bc *bill.ConflictError
		var cc *creditnote.ConflictError
		if !(errors.As(err, &jc) || errors.As(err, &ic) || errors.As(err, &bc) || errors.As(err, &cc)) || !strings.HasPrefix(err.Error(), "books are locked through "+closed) {
			t.Errorf("%s: want book lock conflict, got %v", w.name, err)
		}
	}
	if _, err := journals.CreateManual(ctx, ja, manual("2026-3-5")); err == nil {
		t.Error("a malformed date slipped past the lock")
	}
	if after := snapshot(); after != before {
		t.Errorf("locked journals changed:\n%s\n%s", before, after)
	}

	// The day after the lock stays open, including paying a locked month's invoice.
	entry(journals.CreateManual(ctx, ja, manual(open)))
	must[*model.Invoice](t)(invoices.RecordPayment(ctx, ia, sentInvoice, invoice.Payment{Amount: 100, Date: open, AccountID: cash}))

	if err := books.LockBooks(ctx, admin, ""); err != nil {
		t.Fatal(err)
	}
	for _, w := range writes {
		if err := w.run(); err != nil {
			t.Errorf("%s after unlock: %v", w.name, err)
		}
	}
}

func TestLockBooksRulesAndAudit(t *testing.T) {
	ctx := context.Background()
	db := testutil.SetupTestDB(t)
	m := company.New(db)
	admin := company.Actor{UserID: 1, CanManage: true}

	if err := m.LockBooks(ctx, company.Actor{UserID: 1}, "2026-03-31"); !errors.Is(err, company.ErrForbidden) {
		t.Fatalf("non-admin: got %v", err)
	}
	for _, bad := range []string{"2026-3-31", "nope", time.Now().AddDate(0, 0, 2).Format(time.DateOnly)} {
		var validation *company.ValidationError
		if err := m.LockBooks(ctx, admin, bad); !errors.As(err, &validation) {
			t.Errorf("%q: got %v", bad, err)
		}
	}
	for _, date := range []string{"2026-03-31", "2026-02-28", "2026-02-28", ""} {
		if err := m.LockBooks(ctx, admin, date); err != nil {
			t.Fatal(err)
		}
		if got, err := m.LockedThrough(ctx); err != nil || got != date {
			t.Fatalf("got %q, %v; want %q", got, err, date)
		}
	}
	var audits int
	if err := db.QueryRow("SELECT COUNT(*) FROM audit_log WHERE action='book_lock.update'").Scan(&audits); err != nil || audits != 3 {
		t.Fatalf("audit rows = %d, %v; want 3 (no-op not logged)", audits, err)
	}

	// Saving the company profile must not clear the lock.
	if err := m.LockBooks(ctx, admin, "2026-03-31"); err != nil {
		t.Fatal(err)
	}
	profile := must[*model.CompanyProfile](t)(m.Get(ctx))
	must[*model.CompanyProfile](t)(m.Update(ctx, admin, *profile))
	if got, _ := m.LockedThrough(ctx); got != "2026-03-31" {
		t.Fatalf("profile save changed the lock to %q", got)
	}
}
