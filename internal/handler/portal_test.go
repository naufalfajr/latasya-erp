package handler_test

import (
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/naufal/latasya-erp/internal/testutil"
)

// publicTestServer wires only the unauthenticated public routes (home page,
// parent portal) — the admin auth chain isn't needed to exercise them.
func publicTestServer(t *testing.T) (*httptest.Server, *sql.DB) {
	t.Helper()
	db := testutil.SetupTestDB(t)
	h := testutil.SetupTestHandler(t, db)

	mux := http.NewServeMux()
	// No PortalCodeLimiter here: it is exercised in internal/api/v1, and
	// omitting it keeps miss-looping tests from throttling themselves.
	h.RegisterPublicRoutes(mux, func(next http.Handler) http.Handler { return next })

	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts, db
}

// mustContact inserts a customer contact and returns its ID.
func mustContact(t *testing.T, db *sql.DB, name, phone string) int {
	t.Helper()
	if _, err := db.Exec(
		"INSERT INTO contacts (name, contact_type, phone, is_active) VALUES (?, 'customer', ?, 1)", name, phone,
	); err != nil {
		t.Fatalf("insert contact: %v", err)
	}
	var id int
	db.QueryRow("SELECT id FROM contacts WHERE name = ?", name).Scan(&id)
	return id
}

func TestPublicHome_ShowsCompanyProfile(t *testing.T) {
	t.Parallel()
	ts, db := publicTestServer(t)
	db.Exec("UPDATE company_profile SET name='Latasya Transport', phone='081234567890' WHERE id=1")

	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "Latasya Transport") {
		t.Error("expected company name in homepage body")
	}
}

func TestPublicHome_CompanyProfileLoadError(t *testing.T) {
	t.Parallel()
	ts, db := publicTestServer(t)
	if _, err := db.Exec("DELETE FROM company_profile WHERE id = 1"); err != nil {
		t.Fatalf("delete company_profile: %v", err)
	}

	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusInternalServerError {
		t.Errorf("expected 500 when the company profile can't be loaded, got %d", resp.StatusCode)
	}
}

func TestPortalIndex_ValidCode_ShowsIssuedInvoiceOnly(t *testing.T) {
	t.Parallel()
	ts, db := publicTestServer(t)
	contactID := mustContact(t, db, "Portal Kid", "081111111111")

	draftID := mustInvoice(t, db, contactID)
	sentID := mustInvoice(t, db, contactID)
	if err := testutil.SendInvoice(db, sentID, 1); err != nil {
		t.Fatalf("send invoice: %v", err)
	}

	code, err := testutil.GetOrCreatePortalCode(db, contactID)
	if err != nil {
		t.Fatalf("get code: %v", err)
	}

	resp, err := http.Get(ts.URL + "/p/" + code)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	text := string(body)

	sentInv, _ := testutil.GetInvoice(db, sentID)
	if !strings.Contains(text, sentInv.InvoiceNumber) {
		t.Error("expected the sent invoice number in the portal page")
	}

	draftInv, _ := testutil.GetInvoice(db, draftID)
	if strings.Contains(text, draftInv.InvoiceNumber) {
		t.Error("draft invoice should not appear on the parent portal")
	}
}

func TestPortalIndex_ConfirmPaymentButton_HiddenWithoutCompanyPhone(t *testing.T) {
	t.Parallel()
	ts, db := publicTestServer(t)
	db.Exec("UPDATE company_profile SET phone='' WHERE id=1")

	contactID := mustContact(t, db, "No Company Phone", "081111111111")
	invID := mustInvoice(t, db, contactID)
	if err := testutil.SendInvoice(db, invID, 1); err != nil {
		t.Fatalf("send invoice: %v", err)
	}

	code, _ := testutil.GetOrCreatePortalCode(db, contactID)
	resp, err := http.Get(ts.URL + "/p/" + code)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	text := string(body)

	if strings.Contains(text, "api.whatsapp.com") {
		t.Error("confirm-payment link should not be built with a blank company phone")
	}
	if strings.Contains(text, "Konfirmasi sudah bayar") {
		t.Error("confirm-payment button should be hidden when the company has no phone on file")
	}
}

func TestPortalInvoicePDF_WrongFamily_NotFound(t *testing.T) {
	t.Parallel()
	ts, db := publicTestServer(t)
	contactA := mustContact(t, db, "Family A", "081111111111")
	contactB := mustContact(t, db, "Family B", "082222222222")

	invB := mustInvoice(t, db, contactB)
	if err := testutil.SendInvoice(db, invB, 1); err != nil {
		t.Fatalf("send invoice: %v", err)
	}

	codeA, _ := testutil.GetOrCreatePortalCode(db, contactA)

	resp, err := http.Get(ts.URL + "/p/" + codeA + "/invoice/" + strconv.Itoa(invB) + "/pdf")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("expected 404 fetching another family's invoice PDF, got %d", resp.StatusCode)
	}
}

func TestPortalInvoicePDF_InvalidID_NotFound(t *testing.T) {
	t.Parallel()
	ts, db := publicTestServer(t)
	contactID := mustContact(t, db, "Bad ID Family", "081111111111")
	code, _ := testutil.GetOrCreatePortalCode(db, contactID)

	resp, err := http.Get(ts.URL + "/p/" + code + "/invoice/not-a-number/pdf")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("expected 404 for a non-numeric invoice id, got %d", resp.StatusCode)
	}
}

func TestPortalInvoicePDF_UnknownCode_NotFound(t *testing.T) {
	t.Parallel()
	ts, db := publicTestServer(t)
	contactID := mustContact(t, db, "Unknown Code Family", "081111111111")
	invID := mustInvoice(t, db, contactID)
	if err := testutil.SendInvoice(db, invID, 1); err != nil {
		t.Fatalf("send invoice: %v", err)
	}

	resp, err := http.Get(ts.URL + "/p/zzzz-000/invoice/" + strconv.Itoa(invID) + "/pdf")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("expected 404 for an unknown portal code, got %d", resp.StatusCode)
	}
}

func TestPortalInvoicePDF_OwnInvoice_Succeeds(t *testing.T) {
	t.Parallel()
	ts, db := publicTestServer(t)
	contactID := mustContact(t, db, "Portal PDF", "083333333333")
	invID := mustInvoice(t, db, contactID)
	if err := testutil.SendInvoice(db, invID, 1); err != nil {
		t.Fatalf("send invoice: %v", err)
	}

	code, _ := testutil.GetOrCreatePortalCode(db, contactID)

	resp, err := http.Get(ts.URL + "/p/" + code + "/invoice/" + strconv.Itoa(invID) + "/pdf")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/pdf" {
		t.Errorf("expected application/pdf, got %q", ct)
	}
}

// TestPortalPages_NoStore guards against caching an unauthenticated,
// durable financial-data URL: both the portal page and its PDF must tell
// shared caches/proxies not to store the response.
func TestPortalPages_NoStore(t *testing.T) {
	t.Parallel()
	ts, db := publicTestServer(t)
	contactID := mustContact(t, db, "No Store", "085555555555")
	invID := mustInvoice(t, db, contactID)
	if err := testutil.SendInvoice(db, invID, 1); err != nil {
		t.Fatalf("send invoice: %v", err)
	}
	code, _ := testutil.GetOrCreatePortalCode(db, contactID)

	indexResp, err := http.Get(ts.URL + "/p/" + code)
	if err != nil {
		t.Fatal(err)
	}
	defer indexResp.Body.Close()
	if cc := indexResp.Header.Get("Cache-Control"); cc != "private, no-store" {
		t.Errorf("portal index: expected Cache-Control %q, got %q", "private, no-store", cc)
	}

	pdfResp, err := http.Get(ts.URL + "/p/" + code + "/invoice/" + strconv.Itoa(invID) + "/pdf")
	if err != nil {
		t.Fatal(err)
	}
	defer pdfResp.Body.Close()
	if cc := pdfResp.Header.Get("Cache-Control"); cc != "private, no-store" {
		t.Errorf("portal PDF: expected Cache-Control %q, got %q", "private, no-store", cc)
	}
}

func TestInvoiceWhatsApp_Draft_RedirectsBackWithoutSending(t *testing.T) {
	t.Parallel()
	ts, db := testServer(t)
	cookies := loginAsAdmin(t, ts)
	contactID := mustContact(t, db, "WA Draft", "081111111111")
	invID := mustInvoice(t, db, contactID)

	req, _ := requestWithCookies(db, "GET", ts.URL+"/invoices/"+strconv.Itoa(invID)+"/whatsapp", cookies, "")
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	loc := resp.Header.Get("Location")
	if strings.Contains(loc, "whatsapp.com") {
		t.Errorf("draft invoice should not redirect to WhatsApp, got %q", loc)
	}
}

func TestInvoiceWhatsApp_NoPhone_RedirectsBackWithoutSending(t *testing.T) {
	t.Parallel()
	ts, db := testServer(t)
	cookies := loginAsAdmin(t, ts)
	contactID := mustContact(t, db, "WA NoPhone", "")
	invID := mustInvoice(t, db, contactID)
	if err := testutil.SendInvoice(db, invID, 1); err != nil {
		t.Fatalf("send invoice: %v", err)
	}

	req, _ := requestWithCookies(db, "GET", ts.URL+"/invoices/"+strconv.Itoa(invID)+"/whatsapp", cookies, "")
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	loc := resp.Header.Get("Location")
	if strings.Contains(loc, "whatsapp.com") {
		t.Errorf("phoneless contact should not redirect to WhatsApp, got %q", loc)
	}
}

func TestInvoiceWhatsApp_Sent_RedirectsToWALink(t *testing.T) {
	t.Parallel()
	ts, db := testServer(t)
	cookies := loginAsAdmin(t, ts)
	contactID := mustContact(t, db, "WA Sent", "081234567890")
	invID := mustInvoice(t, db, contactID)
	if err := testutil.SendInvoice(db, invID, 1); err != nil {
		t.Fatalf("send invoice: %v", err)
	}

	req, _ := requestWithCookies(db, "GET", ts.URL+"/invoices/"+strconv.Itoa(invID)+"/whatsapp", cookies, "")
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusFound {
		t.Fatalf("expected 302, got %d", resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	if !strings.HasPrefix(loc, "https://api.whatsapp.com/send?phone=6281234567890") {
		t.Errorf("expected WhatsApp redirect for normalized phone, got %q", loc)
	}

	var code sql.NullString
	db.QueryRow("SELECT portal_code FROM contacts WHERE id = ?", contactID).Scan(&code)
	if !code.Valid || code.String == "" {
		t.Error("expected a portal code to be created for the contact")
	}
	decoded, err := url.QueryUnescape(loc)
	if err != nil {
		t.Fatalf("decode WhatsApp redirect: %v", err)
	}
	if !strings.Contains(decoded, "/p/"+code.String) {
		t.Errorf("expected the WhatsApp message to include the short portal link, got %q", decoded)
	}
	if !strings.Contains(decoded, "Assalamualaikum Wr. Wb., kami dari Antar Jemput Latasya. Berikut link invoice Ananda WA Sent") {
		t.Errorf("expected selected WhatsApp template, got %q", decoded)
	}
	if !strings.Contains(decoded, "Link berisi daftar invoice dan akan terus aktif sesuai masa keikutsertaan antar jemput") {
		t.Errorf("expected the message to tell the parent the link is permanent, got %q", decoded)
	}
}

// TestContactEditPage_ShowsPortalLinkControl guards the second bug found
// during manual browser review: the backend route for resetting a portal
// token existed and worked, but no template ever rendered a way to reach
// it, making the feature invisible in the actual UI.
func TestContactEditPage_ShowsPortalLinkControl(t *testing.T) {
	t.Parallel()
	ts, db := testServer(t)
	cookies := loginAsAdmin(t, ts)
	contactID := mustContact(t, db, "UI Reset", "081111111111")

	req, _ := requestWithCookies(db, "GET", ts.URL+"/contacts/"+strconv.Itoa(contactID)+"/edit", cookies, "")
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	text := string(body)

	if !strings.Contains(text, "Save new link") {
		t.Error("expected the save-link control before any code exists")
	}

	code, _ := testutil.GetOrCreatePortalCode(db, contactID)
	req2, _ := requestWithCookies(db, "GET", ts.URL+"/contacts/"+strconv.Itoa(contactID)+"/edit", cookies, "")
	resp2, err := noRedirectClient().Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	body2, _ := io.ReadAll(resp2.Body)
	text2 := string(body2)

	if !strings.Contains(text2, `name="portal_code"`) {
		t.Error("expected an editable portal-code field")
	}
	if !strings.Contains(text2, `value="`+code+`"`) {
		t.Error("expected the field prefilled with the current code")
	}
	if !strings.Contains(text2, "/p/"+code) {
		t.Error("expected the current short portal link to be displayed")
	}
}

func TestSaveContactPortalCode_BlankRegeneratesAndRedirects(t *testing.T) {
	t.Parallel()
	ts, db := testServer(t)
	cookies := loginAsAdmin(t, ts)
	contactID := mustContact(t, db, "Reset Me", "081111111111")

	oldCode, _ := testutil.GetOrCreatePortalCode(db, contactID)

	req, _ := requestWithCookies(db, "POST", ts.URL+"/contacts/"+strconv.Itoa(contactID)+"/portal-code", cookies, "")
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("expected 303, got %d", resp.StatusCode)
	}
	wantLoc := "/contacts/" + strconv.Itoa(contactID) + "/edit"
	if loc := resp.Header.Get("Location"); loc != wantLoc {
		t.Errorf("expected redirect to %q, got %q", wantLoc, loc)
	}

	var newCode string
	db.QueryRow("SELECT portal_code FROM contacts WHERE id = ?", contactID).Scan(&newCode)
	if newCode == oldCode {
		t.Error("expected a new code after reset")
	}

	fam, err := testutil.ContactsByPortalCode(db, oldCode)
	if err != nil {
		t.Fatalf("lookup old code: %v", err)
	}
	if fam != nil {
		t.Error("old short code should no longer resolve")
	}
}

func TestPortalIndex_ValidCode_ShowsInvoicesAndPDFLinks(t *testing.T) {
	t.Parallel()
	ts, db := publicTestServer(t)
	contactID := mustContact(t, db, "Short Code Kid", "086666666666")
	invID := mustInvoice(t, db, contactID)
	if err := testutil.SendInvoice(db, invID, 1); err != nil {
		t.Fatalf("send invoice: %v", err)
	}

	code, err := testutil.GetOrCreatePortalCode(db, contactID)
	if err != nil {
		t.Fatalf("get code: %v", err)
	}

	resp, err := http.Get(ts.URL + "/p/" + code)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	text := string(body)

	inv, _ := testutil.GetInvoice(db, invID)
	if !strings.Contains(text, inv.InvoiceNumber) {
		t.Error("expected the invoice number on the portal page")
	}
	if !strings.Contains(text, "/p/"+code+"/invoice/") {
		t.Error("expected PDF links under the same /p/ code the parent arrived with")
	}
}

// Pins the status, not just the body: a friendly 200 would silently disable
// brute-force protection, since the limiter only counts non-2xx as a guess.
func TestPortalIndex_UnknownCode_404(t *testing.T) {
	t.Parallel()
	ts, _ := publicTestServer(t)

	resp, err := http.Get(ts.URL + "/p/zzzz-000")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("expected 404 for an unknown short code, got %d", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "Link tidak valid") {
		t.Error("expected the friendly invalid-link page body alongside the 404")
	}
}

// A sloppy spelling still gets in, and the banner shows the tidy one.
func TestPortalIndex_EchoesCanonicalLink(t *testing.T) {
	t.Parallel()
	ts, db := publicTestServer(t)
	contactID := mustContact(t, db, "Learns Short Link", "081212121212")
	code, _ := testutil.GetOrCreatePortalCode(db, contactID)

	resp, err := http.Get(ts.URL + "/p/" + strings.ToUpper(strings.ReplaceAll(code, "-", "")))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	text := string(body)

	if !strings.Contains(text, "Simpan link ini") {
		t.Error("expected the save-this-link banner")
	}
	if !strings.Contains(text, "/p/"+code) {
		t.Errorf("expected the banner to show the canonical %q spelling, not what was typed", code)
	}
	if strings.Contains(text, "/p/"+strings.ToUpper(strings.ReplaceAll(code, "-", ""))) {
		t.Error("no link on the page should echo the sloppy spelling the parent typed")
	}
}

// Locks in the decision to stop shouting "Terlambat" at parents: state the
// due date and let them draw the conclusion.
func TestPortalIndex_PastDueInvoice_ShowsDueDateNotOverdueBadge(t *testing.T) {
	t.Parallel()
	ts, db := publicTestServer(t)
	contactID := mustContact(t, db, "Past Due Kid", "081414141414")
	invID := mustInvoice(t, db, contactID)
	if err := testutil.SendInvoice(db, invID, 1); err != nil {
		t.Fatalf("send invoice: %v", err)
	}
	if _, err := db.Exec("UPDATE invoices SET due_date = '2020-01-15' WHERE id = ?", invID); err != nil {
		t.Fatalf("backdate due date: %v", err)
	}

	code, _ := testutil.GetOrCreatePortalCode(db, contactID)
	resp, err := http.Get(ts.URL + "/p/" + code)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	text := string(body)

	if strings.Contains(text, "Terlambat") {
		t.Error("the overdue badge should no longer be shown to parents")
	}
	if !strings.Contains(text, "Jatuh tempo") {
		t.Error("expected the due date to be shown on an unpaid invoice")
	}
}

func TestSaveContactPortalCode_StoresEditedCode(t *testing.T) {
	t.Parallel()
	ts, db := testServer(t)
	cookies := loginAsAdmin(t, ts)
	contactID := mustContact(t, db, "Edit Code", "081111111111")

	req, _ := requestWithCookies(db, "POST", ts.URL+"/contacts/"+strconv.Itoa(contactID)+"/portal-code",
		cookies, "portal_code=budi-kelas2b")
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("expected 303, got %d", resp.StatusCode)
	}

	var got string
	db.QueryRow("SELECT portal_code FROM contacts WHERE id = ?", contactID).Scan(&got)
	if got != "budi-kelas2b" {
		t.Errorf("portal_code = %q, want the edited value", got)
	}
}

// A taken code must leave the contact's existing link untouched.
func TestSaveContactPortalCode_TakenCodeLeavesExistingIntact(t *testing.T) {
	t.Parallel()
	ts, db := testServer(t)
	cookies := loginAsAdmin(t, ts)
	first := mustContact(t, db, "First Kid", "081111111111")
	second := mustContact(t, db, "Second Kid", "082222222222")

	testutil.SetPortalCode(db, first, "shared-777")
	original, _ := testutil.GetOrCreatePortalCode(db, second)

	req, _ := requestWithCookies(db, "POST", ts.URL+"/contacts/"+strconv.Itoa(second)+"/portal-code",
		cookies, "portal_code=shared777")
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	var got string
	db.QueryRow("SELECT portal_code FROM contacts WHERE id = ?", second).Scan(&got)
	if got != original {
		t.Errorf("a rejected edit must not change the code: got %q, want %q", got, original)
	}
}

// Editing the code is admin-only: a weak code weakens an unauthenticated
// portal, so a non-admin must be refused by the server, not just the UI.
func TestSaveContactPortalCode_NonAdminForbidden(t *testing.T) {
	t.Parallel()
	ts, db := testServer(t)
	cookies := loginAsViewer(t, ts, db)
	contactID := mustContact(t, db, "Guarded Kid", "081111111111")
	original, _ := testutil.GetOrCreatePortalCode(db, contactID)

	req, _ := requestWithCookies(db, "POST", ts.URL+"/contacts/"+strconv.Itoa(contactID)+"/portal-code",
		cookies, "portal_code=easy-guess")
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("expected 403 for a non-admin, got %d", resp.StatusCode)
	}
	var got string
	db.QueryRow("SELECT portal_code FROM contacts WHERE id = ?", contactID).Scan(&got)
	if got != original {
		t.Errorf("non-admin changed the code: got %q, want %q", got, original)
	}
}

func TestContactEditPage_HidesCodeEditorFromNonAdmin(t *testing.T) {
	t.Parallel()
	ts, db := testServer(t)
	cookies := loginAsViewer(t, ts, db)
	contactID := mustContact(t, db, "Viewer Sees", "081111111111")
	testutil.GetOrCreatePortalCode(db, contactID)

	req, _ := requestWithCookies(db, "GET", ts.URL+"/contacts/"+strconv.Itoa(contactID)+"/edit", cookies, "")
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	text := string(body)

	if strings.Contains(text, "Save new link") || strings.Contains(text, `name="portal_code"`) {
		t.Error("non-admin should not see the portal-code editor")
	}
	if !strings.Contains(text, "/p/") {
		t.Error("non-admin should still see the read-only portal link")
	}
}

func TestPublicHome_FleetIsStaticCopy(t *testing.T) {
	t.Parallel()
	ts, db := publicTestServer(t)
	// ERP vehicles must not leak onto the public page.
	if _, err := db.Exec("INSERT INTO vehicles (code, capacity) VALUES ('ZZ901', 99)"); err != nil {
		t.Fatal(err)
	}

	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	page := string(body)
	for _, want := range []string{"Toyota Hiace", "Nissan Evalia", "Daihatsu Gran Max", "4 kendaraan", "12–16 kursi", "52 kursi"} {
		if !strings.Contains(page, want) {
			t.Errorf("homepage missing %q", want)
		}
	}
	if strings.Contains(page, "ZZ901") || strings.Contains(page, "99 kursi") {
		t.Error("ERP vehicle data must not appear on the public homepage")
	}
}
