package bill_test

import (
	"context"
	"errors"
	"testing"

	"github.com/naufal/latasya-erp/internal/bill"
	"github.com/naufal/latasya-erp/internal/model"
)

func TestBillTaxPostingAndPaymentAccountRules(t *testing.T) {
	ctx := context.Background()
	db, m, contact, expense, cash := setup(t)
	d := draft(contact, expense)
	d.TaxAmount = 220_000
	b, err := m.Create(ctx, actor(), d)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Receive(ctx, actor(), b.ID); err != nil {
		t.Fatal(err)
	}
	for code, want := range map[string]int{"5-1001": 2_000_000, model.AccountCodeTax: 220_000, model.AccountCodeAP: -2_220_000} {
		var got int
		if err := db.QueryRow("SELECT COALESCE(SUM(jl.debit-jl.credit),0) FROM journal_lines jl JOIN accounts a ON a.id=jl.account_id WHERE a.code=?", code).Scan(&got); err != nil || got != want {
			t.Errorf("%s balance = %d (%v), want %d", code, got, err, want)
		}
	}
	var validation *bill.ValidationError
	for name, p := range map[string]struct {
		field   string
		payment bill.Payment
	}{
		"zero amount":     {"amount", bill.Payment{PaymentDate: "2026-08-02", PaymentAccount: cash}},
		"no date":         {"payment_date", bill.Payment{Amount: 1, PaymentAccount: cash}},
		"no account":      {"payment_account", bill.Payment{Amount: 1, PaymentDate: "2026-08-02"}},
		"unknown account": {"payment_account", bill.Payment{Amount: 1, PaymentDate: "2026-08-02", PaymentAccount: 9999}},
		"expense account": {"payment_account", bill.Payment{Amount: 1, PaymentDate: "2026-08-02", PaymentAccount: expense}},
	} {
		if _, err := m.RecordPayment(ctx, actor(), b.ID, p.payment); !errors.As(err, &validation) || validation.Fields[p.field] == "" {
			t.Errorf("%s: got %v", name, err)
		}
	}
	bad := draft(9999, cash) // unknown supplier, line on an asset account
	if _, err := m.Create(ctx, actor(), bad); !errors.As(err, &validation) || validation.Fields["contact_id"] == "" || validation.Fields["lines[0].account_id"] == "" {
		t.Errorf("bad references: %v", err)
	}
	if _, err := m.Receive(ctx, actor(), 9999); !errors.Is(err, bill.ErrNotFound) {
		t.Errorf("missing bill: %v", err)
	}
}
