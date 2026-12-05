package v1_test

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/naufal/latasya-erp/internal/access"
	"github.com/naufal/latasya-erp/internal/account"
	v1 "github.com/naufal/latasya-erp/internal/api/v1"
	v1accounts "github.com/naufal/latasya-erp/internal/api/v1/accounts"
	v1apitokens "github.com/naufal/latasya-erp/internal/api/v1/apitokens"
	v1audit "github.com/naufal/latasya-erp/internal/api/v1/audit"
	v1auth "github.com/naufal/latasya-erp/internal/api/v1/auth"
	v1bills "github.com/naufal/latasya-erp/internal/api/v1/bills"
	v1contacts "github.com/naufal/latasya-erp/internal/api/v1/contacts"
	v1creditnotes "github.com/naufal/latasya-erp/internal/api/v1/credit_notes"
	v1dashboard "github.com/naufal/latasya-erp/internal/api/v1/dashboard"
	v1expenses "github.com/naufal/latasya-erp/internal/api/v1/expenses"
	v1income "github.com/naufal/latasya-erp/internal/api/v1/income"
	v1invoices "github.com/naufal/latasya-erp/internal/api/v1/invoices"
	v1journals "github.com/naufal/latasya-erp/internal/api/v1/journals"
	v1reports "github.com/naufal/latasya-erp/internal/api/v1/reports"
	v1roles "github.com/naufal/latasya-erp/internal/api/v1/roles"
	v1schoolcalendar "github.com/naufal/latasya-erp/internal/api/v1/school_calendar"
	v1users "github.com/naufal/latasya-erp/internal/api/v1/users"
	"github.com/naufal/latasya-erp/internal/apitoken"
	"github.com/naufal/latasya-erp/internal/audit"
	"github.com/naufal/latasya-erp/internal/auth"
	"github.com/naufal/latasya-erp/internal/bill"
	"github.com/naufal/latasya-erp/internal/company"
	"github.com/naufal/latasya-erp/internal/contact"
	"github.com/naufal/latasya-erp/internal/creditnote"
	"github.com/naufal/latasya-erp/internal/idempotency"
	"github.com/naufal/latasya-erp/internal/invoice"
	"github.com/naufal/latasya-erp/internal/journal"
	"github.com/naufal/latasya-erp/internal/model"
	"github.com/naufal/latasya-erp/internal/reporting"
	"github.com/naufal/latasya-erp/internal/schoolcalendar"
	"github.com/naufal/latasya-erp/internal/testutil"
)

// fullAPI wires every JSON endpoint, as cmd/server does.
func fullAPI(db *sql.DB) http.Handler {
	mux := http.NewServeMux()
	idem := v1.Idempotency(idempotency.New(db))
	journals, users := journal.New(db), access.New(db, auth.HashPassword)
	v1auth.New(db, true).RegisterRoutes(mux)
	(&v1accounts.Handler{Accounts: account.New(db)}).RegisterRoutes(mux)
	(&v1contacts.Handler{Contacts: contact.New(db)}).RegisterRoutes(mux)
	(&v1income.Handler{Journals: journals}).RegisterRoutes(mux, idem)
	(&v1expenses.Handler{Journals: journals}).RegisterRoutes(mux, idem)
	(&v1journals.Handler{Journals: journals}).RegisterRoutes(mux, idem)
	(&v1invoices.Handler{Invoices: invoice.New(db)}).RegisterRoutes(mux, idem)
	(&v1apitokens.Handler{Tokens: apitoken.New(db)}).RegisterRoutes(mux, idem)
	(&v1bills.Handler{Bills: bill.New(db)}).RegisterRoutes(mux, idem)
	(&v1creditnotes.Handler{CreditNotes: creditnote.New(db)}).RegisterRoutes(mux, idem)
	(&v1reports.Handler{Reporting: reporting.New(db), Company: company.New(db)}).RegisterRoutes(mux)
	(&v1users.Handler{Access: users}).RegisterRoutes(mux)
	(&v1roles.Handler{Access: users}).RegisterRoutes(mux)
	(&v1audit.Handler{Audit: audit.New(db)}).RegisterRoutes(mux)
	(&v1dashboard.Handler{Reporting: reporting.New(db)}).RegisterRoutes(mux)
	(&v1schoolcalendar.Handler{Calendar: schoolcalendar.New(db)}).RegisterRoutes(mux)
	return v1.BearerOrCookie(db)(mux)
}

var pathParam = regexp.MustCompile(`\{[^}]+\}`)

// Sends bad input to every bearer operation in the spec. Each must answer with
// a JSON error and a suitable status: never a 5xx, a plain-text 404 from a
// missing route, or a success.
func TestEveryOperationRejectsBadRequests(t *testing.T) {
	db := testutil.SetupTestDB(t)
	api := fullAPI(db)
	doc, err := openapi3.NewLoader().LoadFromFile("../../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	_, admin, err := testutil.CreateAPIToken(db, 1, "sweep", model.AllCapabilities, nil)
	if err != nil {
		t.Fatal(err)
	}
	viewer := testutil.CreateTestUser(t, db, "sweep-viewer", "pw", model.RoleViewer)
	_, noScope, err := testutil.CreateAPIToken(db, viewer, "sweep-none", []string{}, nil)
	if err != nil {
		t.Fatal(err)
	}

	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			class := extString(op.Extensions, "x-latasya-auth")
			if class == "public" || class == "cookie-only" || op.OperationID == "logout" {
				continue
			}
			check := func(name, token, id, body string, want ...int) {
				t.Helper()
				req := httptest.NewRequest(method, "/api/v1"+pathParam.ReplaceAllString(path, id), strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				if token != "" {
					req.Header.Set("Authorization", "Bearer "+token)
				}
				rec := httptest.NewRecorder()
				api.ServeHTTP(rec, req)
				raw, _ := io.ReadAll(rec.Body)
				var payload struct {
					Code string `json:"code"`
				}
				if json.Unmarshal(raw, &payload) != nil || payload.Code == "" {
					t.Errorf("%s, %s: status %d without a JSON error code: %.120s", op.OperationID, name, rec.Code, raw)
				}
				for _, status := range want {
					if rec.Code == status {
						return
					}
				}
				t.Errorf("%s, %s: got %d %.120s; want one of %v", op.OperationID, name, rec.Code, raw, want)
			}

			check("no credentials", "", "1", "{}", http.StatusUnauthorized)
			if extString(op.Extensions, "x-latasya-capability") != "" {
				check("missing capability", noScope, "1", "{}", http.StatusForbidden)
			}
			hasID := strings.Contains(path, "{")
			if op.RequestBody != nil && !hasID {
				check("malformed JSON", admin, "", "{", http.StatusBadRequest)
			}
			if hasID {
				check("non-numeric id", admin, "abc", "{}", http.StatusNotFound, http.StatusBadRequest, http.StatusUnprocessableEntity)
				check("unknown id", admin, "999999", "{}", http.StatusNotFound, http.StatusBadRequest, http.StatusUnprocessableEntity)
			}
		}
	}
}
