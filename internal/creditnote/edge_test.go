package creditnote_test

import (
	"context"
	"errors"
	"testing"

	"github.com/naufal/latasya-erp/internal/creditnote"
	"github.com/naufal/latasya-erp/internal/model"
	"github.com/naufal/latasya-erp/internal/testutil"
)

func TestTaxedCreditNoteVoidRestoresEveryAccount(t *testing.T) {
	ctx := context.Background()
	db := testutil.SetupTestDB(t)
	var revenue int
	if err := db.QueryRow("SELECT id FROM accounts WHERE code='4-1001'").Scan(&revenue); err != nil {
		t.Fatal(err)
	}
	contact := &model.Contact{Name: "C", ContactType: "customer", IsActive: true}
	if err := testutil.CreateContact(db, contact); err != nil {
		t.Fatal(err)
	}
	m, actor := creditnote.New(db), creditnote.Actor{UserID: 1, CanManage: true}
	draft := creditnote.Draft{ContactID: contact.ID, Date: "2026-08-01", Reason: model.CreditNoteReasonOther, TaxAmount: 110,
		Lines: []creditnote.Line{{Description: "x", Quantity: 100, UnitPrice: 1000, AccountID: revenue}}}
	cn, err := m.Create(ctx, actor, draft)
	if err != nil {
		t.Fatal(err)
	}
	balances := func(want map[string]int) {
		t.Helper()
		for code, w := range want {
			var got int
			if err := db.QueryRow("SELECT COALESCE(SUM(jl.debit-jl.credit),0) FROM journal_lines jl JOIN accounts a ON a.id=jl.account_id WHERE a.code=?", code).Scan(&got); err != nil || got != w {
				t.Errorf("%s balance = %d (%v), want %d", code, got, err, w)
			}
		}
	}
	if _, err := m.Issue(ctx, actor, cn.ID); err != nil {
		t.Fatal(err)
	}
	balances(map[string]int{"4-1001": 1000, model.AccountCodeTax: 110, model.AccountCodeAR: -1110})
	if _, err := m.Void(ctx, actor, cn.ID); err != nil {
		t.Fatal(err)
	}
	balances(map[string]int{"4-1001": 0, model.AccountCodeTax: 0, model.AccountCodeAR: 0})
	var conflict *creditnote.ConflictError
	if _, err := m.Void(ctx, actor, cn.ID); !errors.As(err, &conflict) {
		t.Errorf("second void: %v", err)
	}

	bad := draft
	missing := 9999
	bad.InvoiceID = &missing
	var validation *creditnote.ValidationError
	if _, err := m.Create(ctx, actor, bad); !errors.As(err, &validation) || validation.Fields["invoice_id"] == "" {
		t.Errorf("unknown invoice: %v", err)
	}
	bad = draft
	bad.TaxAmount = -1
	bad.Lines = []creditnote.Line{{Description: "x", Quantity: 0, UnitPrice: 1000, AccountID: revenue}}
	if _, err := m.Create(ctx, actor, bad); !errors.As(err, &validation) || validation.Fields["tax_amount"] == "" || validation.Fields["lines[0].quantity"] == "" {
		t.Errorf("negative tax, zero quantity: %v", err)
	}
}

func TestForInvoiceListsItsCreditNotes(t *testing.T) {
	ctx := context.Background()
	db := testutil.SetupTestDB(t)
	var revenue int
	if err := db.QueryRow("SELECT id FROM accounts WHERE code='4-1001'").Scan(&revenue); err != nil {
		t.Fatal(err)
	}
	contact := &model.Contact{Name: "C", ContactType: "customer", IsActive: true}
	if err := testutil.CreateContact(db, contact); err != nil {
		t.Fatal(err)
	}
	inv, err := testutil.CreateInvoice(db, &model.Invoice{ContactID: contact.ID, InvoiceDate: "2026-08-01", DueDate: "2026-08-31", CreatedBy: 1},
		[]model.InvoiceLine{{Description: "x", Quantity: 100, UnitPrice: 1000, AccountID: revenue}})
	if err != nil {
		t.Fatal(err)
	}
	m, actor := creditnote.New(db), creditnote.Actor{UserID: 1, CanManage: true}
	cn, err := m.Create(ctx, actor, creditnote.Draft{ContactID: contact.ID, InvoiceID: &inv, Date: "2026-08-02", Reason: model.CreditNoteReasonDiscount,
		Lines: []creditnote.Line{{Description: "x", Quantity: 100, UnitPrice: 100, AccountID: revenue}}})
	if err != nil {
		t.Fatal(err)
	}
	if notes, err := m.ForInvoice(ctx, inv); err != nil || len(notes) != 1 || notes[0].ID != cn.ID || notes[0].Total != 100 {
		t.Errorf("notes = %+v, err %v", notes, err)
	}
	if notes, err := m.ForInvoice(ctx, inv+1); err != nil || len(notes) != 0 {
		t.Errorf("other invoice: notes = %+v, err %v", notes, err)
	}
}
