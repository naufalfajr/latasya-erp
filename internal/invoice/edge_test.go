package invoice_test

import (
	"context"
	"errors"
	"testing"

	"github.com/naufal/latasya-erp/internal/invoice"
	"github.com/naufal/latasya-erp/internal/model"
	"github.com/naufal/latasya-erp/internal/testutil"
)

func TestInvoiceTaxPostsToTaxPayableAndPaymentsAreChecked(t *testing.T) {
	ctx := context.Background()
	db := testutil.SetupTestDB(t)
	m, actor := invoice.New(db), invoice.Actor{UserID: 1, CanManage: true}
	contactID, revenue := invoiceFixtures(t, db)
	var cash int
	if err := db.QueryRow("SELECT id FROM accounts WHERE code='1-1001'").Scan(&cash); err != nil {
		t.Fatal(err)
	}
	inv, err := m.Create(ctx, actor, invoice.Draft{ContactID: contactID, InvoiceDate: "2026-08-01", DueDate: "2026-08-10", TaxAmount: 110,
		Lines: []invoice.DraftLine{{Description: "x", Quantity: 100, UnitPrice: 1000, AccountID: revenue}}})
	if err != nil {
		t.Fatal(err)
	}
	pay := func(id, amount int, date string, account int) error {
		_, err := m.RecordPayment(ctx, actor, id, invoice.Payment{Amount: amount, Date: date, AccountID: account})
		return err
	}
	var conflict *invoice.ConflictError
	if err := pay(inv.ID, 10, "2026-08-02", cash); !errors.As(err, &conflict) {
		t.Errorf("payment on a draft: %v", err)
	}
	if _, err := m.Send(ctx, actor, inv.ID); err != nil {
		t.Fatal(err)
	}
	for code, want := range map[string]int{model.AccountCodeAR: 1110, "4-1001": -1000, model.AccountCodeTax: -110} {
		var got int
		if err := db.QueryRow("SELECT COALESCE(SUM(jl.debit-jl.credit),0) FROM journal_lines jl JOIN accounts a ON a.id=jl.account_id WHERE a.code=?", code).Scan(&got); err != nil || got != want {
			t.Errorf("%s balance = %d (%v), want %d", code, got, err, want)
		}
	}
	var validation *invoice.ValidationError
	for field, err := range map[string]error{"amount": pay(inv.ID, 0, "2026-08-02", cash), "payment_date": pay(inv.ID, 10, "", cash), "payment_account": pay(inv.ID, 10, "2026-08-02", 0)} {
		if !errors.As(err, &validation) || validation.Fields[field] == "" {
			t.Errorf("%s: got %v", field, err)
		}
	}
	if err := pay(inv.ID, 1111, "2026-08-02", cash); !errors.As(err, &validation) {
		t.Errorf("overpayment: %v", err)
	}
	if err := pay(inv.ID, 1110, "2026-08-02", cash); err != nil {
		t.Fatal(err)
	}
	if err := pay(inv.ID, 1, "2026-08-03", cash); !errors.As(err, &conflict) {
		t.Errorf("payment on a paid invoice: %v", err)
	}
	if err := pay(9999, 1, "2026-08-03", cash); !errors.Is(err, invoice.ErrNotFound) {
		t.Errorf("missing invoice: %v", err)
	}
}

func TestInvoiceDraftAndBatchValidation(t *testing.T) {
	ctx := context.Background()
	db := testutil.SetupTestDB(t)
	m, actor := invoice.New(db), invoice.Actor{UserID: 1, CanManage: true}
	contactID, revenue := invoiceFixtures(t, db)
	_, err := m.Create(ctx, actor, invoice.Draft{ContactID: contactID, InvoiceDate: "2026-08-01", DueDate: "2026-08-10", TaxAmount: -1,
		Lines: []invoice.DraftLine{{Description: "x", Quantity: -100, UnitPrice: 1000, AccountID: revenue}}})
	var validation *invoice.ValidationError
	if !errors.As(err, &validation) || validation.Fields["tax_amount"] == "" || len(validation.Fields) < 2 {
		t.Errorf("negative tax and quantity: %#v", err)
	}
	if _, err := m.BulkSend(ctx, actor, nil); !errors.As(err, &validation) {
		t.Errorf("empty bulk send: %v", err)
	}
	if _, err := m.BulkDelete(ctx, actor, nil); !errors.As(err, &validation) {
		t.Errorf("empty bulk delete: %v", err)
	}
	if _, err := db.Exec("UPDATE company_profile SET default_revenue_account_id=?", revenue); err != nil {
		t.Fatal(err)
	}
	for _, date := range []string{"", "2026", "not-a-date"} {
		if _, err := m.GenerateRecurring(ctx, actor, date, "2026-08-10"); err == nil {
			t.Errorf("recurring invoices generated for date %q", date)
		}
	}
}
