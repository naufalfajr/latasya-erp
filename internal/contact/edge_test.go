package contact_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/naufal/latasya-erp/internal/contact"
	"github.com/naufal/latasya-erp/internal/testutil"
)

func TestContactInUseCannotBeDeleted(t *testing.T) {
	ctx := context.Background()
	db := testutil.SetupTestDB(t)
	m, actor := contact.New(db), contact.Actor{UserID: 1, CanManage: true}
	c, err := m.Create(ctx, actor, contact.Draft{Name: "C", ContactType: "customer", IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO invoices (invoice_number,contact_id,invoice_date,due_date,created_by) VALUES ('I-1',?,'2026-08-01','2026-08-10',1)", c.ID); err != nil {
		t.Fatal(err)
	}
	var conflict *contact.ConflictError
	if _, err := m.Delete(ctx, actor, c.ID); !errors.As(err, &conflict) || !strings.Contains(err.Error(), "1 linked invoice") {
		t.Errorf("delete: %v", err)
	}
	if _, err := m.Get(ctx, c.ID); err != nil {
		t.Errorf("contact is gone: %v", err)
	}
	var validation *contact.ValidationError
	if _, err := m.Create(ctx, actor, contact.Draft{Name: "C", ContactType: "customer", Class: "123456"}); !errors.As(err, &validation) || validation.Fields["class"] == "" {
		t.Errorf("long class: %v", err)
	}
	if _, err := m.EnsurePortalCode(ctx, contact.PortalIssuer{UserID: 1, CanIssue: true}, 9999); !errors.Is(err, contact.ErrNotFound) {
		t.Errorf("portal code for missing contact: %v", err)
	}
}
