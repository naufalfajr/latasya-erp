package handler_test

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// noRedirect returns the first response, so a test sees the redirect itself.
func noRedirect(t *testing.T, req *http.Request) (int, string, http.Header) {
	t.Helper()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body), resp.Header
}

func flashIn(h http.Header) string {
	for _, c := range (&http.Response{Header: h}).Cookies() {
		if c.Name == "flash" {
			return c.Value
		}
	}
	return ""
}

// A stale or hand-typed link must give a 404, never a 500 or a blank form.
func TestWebPagesForMissingRecordsAre404(t *testing.T) {
	t.Parallel()
	ts, db := testServer(t)
	cookies := loginAsAdmin(t, ts)
	for _, pattern := range []string{
		"/accounts/%s/edit", "/contacts/%s/edit", "/users/%s/edit", "/roles/%s/edit",
		"/income/%s/edit", "/expenses/%s/edit", "/journals/%s", "/journals/%s/edit",
		"/invoices/%s", "/invoices/%s/edit", "/invoices/%s/print", "/invoices/%s/pdf", "/invoices/%s/whatsapp",
		"/bills/%s", "/bills/%s/edit", "/credit-notes/%s", "/credit-notes/%s/edit",
	} {
		for _, id := range []string{"abc", "999999"} {
			path := fmt.Sprintf(pattern, id)
			req, _ := requestWithCookies(db, http.MethodGet, ts.URL+path, cookies, "")
			if code, _, _ := noRedirect(t, req); code != http.StatusNotFound {
				t.Errorf("GET %s: got %d, want 404", path, code)
			}
		}
	}
}

// Every write action: a viewer is refused, and an admin acting on a record
// that does not exist gets a 404 or an error message, never a 500 or "success".
func TestWebWritesGuardPermissionsAndMissingRecords(t *testing.T) {
	t.Parallel()
	ts, db := testServer(t)
	admin := loginAsAdmin(t, ts)
	viewer := loginAsViewer(t, ts, db)
	for _, route := range []string{
		"POST /accounts/{id}", "DELETE /accounts/{id}",
		"POST /contacts/{id}", "DELETE /contacts/{id}", "POST /contacts/{id}/portal-code",
		"POST /users/{id}", "DELETE /users/{id}", "POST /roles/{id}", "DELETE /roles/{id}",
		"POST /income/{id}", "DELETE /income/{id}", "POST /expenses/{id}", "DELETE /expenses/{id}",
		"POST /journals/{id}", "DELETE /journals/{id}",
		"POST /invoices/{id}", "DELETE /invoices/{id}", "POST /invoices/{id}/send", "POST /invoices/{id}/payment",
		"POST /bills/{id}", "DELETE /bills/{id}", "POST /bills/{id}/receive", "POST /bills/{id}/payment",
		"POST /credit-notes/{id}", "DELETE /credit-notes/{id}", "POST /credit-notes/{id}/issue", "POST /credit-notes/{id}/void",
	} {
		method, pattern, _ := strings.Cut(route, " ")
		for _, id := range []string{"abc", "999999"} {
			path := strings.Replace(pattern, "{id}", id, 1)
			req, _ := requestWithCookies(db, method, ts.URL+path, viewer, "x=1")
			if code, _, _ := noRedirect(t, req); code != http.StatusForbidden {
				t.Errorf("viewer %s %s: got %d, want 403", method, path, code)
			}
			req, _ = requestWithCookies(db, method, ts.URL+path, admin, "x=1")
			code, body, header := noRedirect(t, req)
			flash, _ := url.QueryUnescape(flashIn(header))
			lower := strings.ToLower(flash)
			switch {
			case code >= 500:
				t.Errorf("admin %s %s: got %d", method, path, code)
			case code == http.StatusSeeOther && (strings.Contains(lower, "success") || strings.Contains(lower, "created") || strings.Contains(lower, "deleted")):
				t.Errorf("admin %s %s: claims success: %q", method, path, flash)
			case code == http.StatusOK && !strings.Contains(body, `role="alert"`) && !strings.Contains(flash, "Error"):
				t.Errorf("admin %s %s: 200 without an error message", method, path)
			}
		}
	}
}

// Locked books: each web action tells the user why, and nothing is posted.
func TestWebShowsBookLockMessage(t *testing.T) {
	t.Parallel()
	ts, db := testServer(t)
	cookies := loginAsAdmin(t, ts)
	var cash, revenue, fuel int
	mustScan(t, db.QueryRow("SELECT id FROM accounts WHERE code='1-1001'").Scan(&cash))
	mustScan(t, db.QueryRow("SELECT id FROM accounts WHERE code='4-1001'").Scan(&revenue))
	mustScan(t, db.QueryRow("SELECT id FROM accounts WHERE code='5-1001'").Scan(&fuel))
	mustExec(t, db, "INSERT INTO contacts (id,name,contact_type,is_active) VALUES (901,'C','customer',1),(902,'S','supplier',1)")

	post := func(path string, form url.Values) (int, string, http.Header) {
		t.Helper()
		req, _ := requestWithCookies(db, http.MethodPost, ts.URL+path, cookies, form.Encode())
		return noRedirect(t, req)
	}
	line := func(account int) url.Values {
		return url.Values{"line_description": {"x"}, "line_quantity": {"1"}, "line_unit_price": {"1000"}, "line_account_id": {strconv.Itoa(account)}}
	}
	with := func(v url.Values, kv ...string) url.Values {
		for i := 0; i < len(kv); i += 2 {
			v.Set(kv[i], kv[i+1])
		}
		return v
	}
	post("/invoices", with(line(revenue), "contact_id", "901", "invoice_date", "2026-03-10", "due_date", "2026-03-20"))
	post("/bills", with(line(fuel), "contact_id", "902", "bill_date", "2026-03-10", "due_date", "2026-03-20"))
	post("/credit-notes", with(line(revenue), "contact_id", "901", "cn_date", "2026-03-10", "reason", "other"))
	var invoiceID, billID, noteID int
	mustScan(t, db.QueryRow("SELECT id FROM invoices").Scan(&invoiceID))
	mustScan(t, db.QueryRow("SELECT id FROM bills").Scan(&billID))
	mustScan(t, db.QueryRow("SELECT id FROM credit_notes").Scan(&noteID))
	mustExec(t, db, "UPDATE company_profile SET books_locked_through='2026-03-31'")

	const want = "books are locked through 2026-03-31"
	for path, form := range map[string]url.Values{
		"/income":   {"entry_date": {"2026-03-10"}, "description": {"x"}, "amount": {"1000"}, "revenue_account": {strconv.Itoa(revenue)}, "deposit_account": {strconv.Itoa(cash)}},
		"/expenses": {"entry_date": {"2026-03-10"}, "description": {"x"}, "amount": {"1000"}, "expense_account": {strconv.Itoa(fuel)}, "payment_account": {strconv.Itoa(cash)}},
	} {
		if _, body, _ := post(path, form); !strings.Contains(body, want) {
			t.Errorf("POST %s: form does not explain the lock", path)
		}
	}
	for _, path := range []string{
		fmt.Sprintf("/invoices/%d/send", invoiceID), fmt.Sprintf("/bills/%d/receive", billID), fmt.Sprintf("/credit-notes/%d/issue", noteID),
	} {
		_, _, header := post(path, url.Values{})
		if flash, _ := url.QueryUnescape(flashIn(header)); !strings.Contains(flash, want) {
			t.Errorf("POST %s: flash = %q", path, flash)
		}
	}
	_, _, header := post("/invoices/bulk-send", url.Values{"ids": {strconv.Itoa(invoiceID)}, "invoice_ids": {strconv.Itoa(invoiceID)}})
	if flash, _ := url.QueryUnescape(flashIn(header)); !strings.Contains(flash, "Failed 1") || !strings.Contains(flash, want) {
		t.Errorf("bulk send flash = %q", flash)
	}
	var posted int
	mustScan(t, db.QueryRow("SELECT COUNT(*) FROM journal_entries").Scan(&posted))
	if posted != 0 {
		t.Errorf("%d journals posted into a locked month", posted)
	}
}

func mustScan(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
