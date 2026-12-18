package invoices_test

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	v1 "github.com/naufal/latasya-erp/internal/api/v1"
	v1invoices "github.com/naufal/latasya-erp/internal/api/v1/invoices"
	"github.com/naufal/latasya-erp/internal/idempotency"
	invoiceModule "github.com/naufal/latasya-erp/internal/invoice"
	"github.com/naufal/latasya-erp/internal/model"
	"github.com/naufal/latasya-erp/internal/testutil"
)

func validateOpenAPIJSON(t *testing.T, doc *openapi3.T, method, path string, status int, body []byte) {
	t.Helper()
	item := doc.Paths.Find(path)
	if item == nil {
		t.Fatalf("OpenAPI path %s not found", path)
	}
	var operation *openapi3.Operation
	switch method {
	case http.MethodGet:
		operation = item.Get
	case http.MethodPost:
		operation = item.Post
	case http.MethodPut:
		operation = item.Put
	case http.MethodDelete:
		operation = item.Delete
	}
	if operation == nil {
		t.Fatalf("OpenAPI operation %s %s not found", method, path)
	}
	response := operation.Responses.Value(strconv.Itoa(status))
	if response == nil || response.Value == nil {
		t.Fatalf("OpenAPI response %s %s status %d not found", method, path, status)
	}
	media := response.Value.Content.Get("application/json")
	if media == nil || media.Schema == nil || media.Schema.Value == nil {
		t.Fatalf("OpenAPI JSON schema %s %s status %d not found", method, path, status)
	}
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		t.Fatalf("decode response JSON: %v\n%s", err, body)
	}
	if err := media.Schema.Value.VisitJSON(value); err != nil {
		t.Fatalf("response violates OpenAPI schema for %s %s status %d: %v\n%s", method, path, status, err, body)
	}
}

func setupServer(t *testing.T) (*httptest.Server, *sql.DB) {
	t.Helper()
	return setupServerWithConfig(t, "", false)
}

func setupServerWithConfig(t *testing.T, publicURL string, devMode bool) (*httptest.Server, *sql.DB) {
	t.Helper()
	db := testutil.SetupTestDB(t)

	apiMux := http.NewServeMux()
	h := &v1invoices.Handler{Invoices: invoiceModule.New(db), PublicURL: publicURL, DevMode: devMode}
	idem := v1.Idempotency(idempotency.New(db))
	h.RegisterRoutes(apiMux, idem)

	mux := http.NewServeMux()
	mux.Handle("/api/v1/", v1.BearerOrCookie(db)(apiMux))

	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts, db
}

func adminToken(t *testing.T, db *sql.DB) string {
	t.Helper()
	var adminID int
	if err := db.QueryRow("SELECT id FROM users WHERE username = 'admin'").Scan(&adminID); err != nil {
		t.Fatalf("get admin: %v", err)
	}
	_, plaintext, err := testutil.CreateAPIToken(db, adminID, fmt.Sprintf("test-%d", time.Now().UnixNano()),
		[]string{model.CapInvoicesManage}, nil)
	if err != nil {
		t.Fatalf("create token: %v", err)
	}
	return plaintext
}

func noScopeToken(t *testing.T, db *sql.DB) string {
	t.Helper()
	userID := testutil.CreateTestUser(t, db, fmt.Sprintf("noscope-%d", time.Now().UnixNano()), "pw", model.RoleViewer)
	_, plaintext, err := testutil.CreateAPIToken(db, userID, "noscope", []string{}, nil)
	if err != nil {
		t.Fatalf("create no-scope token: %v", err)
	}
	return plaintext
}

func seedContact(t *testing.T, db *sql.DB) int {
	t.Helper()
	res, err := db.Exec("INSERT INTO contacts (name, contact_type, is_active) VALUES (?, 'customer', 1)",
		fmt.Sprintf("Customer-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatalf("seed contact: %v", err)
	}
	id, _ := res.LastInsertId()
	return int(id)
}

func accountID(t *testing.T, db *sql.DB, code string) int {
	t.Helper()
	var id int
	if err := db.QueryRow("SELECT id FROM accounts WHERE code = ?", code).Scan(&id); err != nil {
		t.Fatalf("get account %s: %v", code, err)
	}
	return id
}

func defaultInvoiceBody(contactID, revenueAccountID int) map[string]any {
	return map[string]any{
		"contact_id":   contactID,
		"invoice_date": "2026-05-10",
		"due_date":     "2026-06-10",
		"tax_amount":   "0",
		"notes":        "test invoice",
		"lines": []map[string]any{
			{
				"description": "School bus service",
				"quantity":    "1.00",
				"unit_price":  "500000",
				"account_id":  revenueAccountID,
			},
		},
	}
}

func doRequest(t *testing.T, ts *httptest.Server, method, path, token string, body any, headers map[string]string) *http.Response {
	t.Helper()
	var buf *bytes.Buffer
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		buf = bytes.NewBuffer(b)
	} else {
		buf = bytes.NewBuffer(nil)
	}
	req, err := http.NewRequest(method, ts.URL+path, buf)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	return resp
}

func doRawJSONRequest(t *testing.T, ts *httptest.Server, method, path, token, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, ts.URL+path, bytes.NewBufferString(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func createInvoice(t *testing.T, ts *httptest.Server, token string, body any) (int, string) {
	t.Helper()
	resp := doRequest(t, ts, http.MethodPost, "/api/v1/invoices", token, body, nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create invoice: status %d", resp.StatusCode)
	}
	var env struct {
		Data struct {
			ID            int    `json:"id"`
			InvoiceNumber string `json:"invoice_number"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return env.Data.ID, env.Data.InvoiceNumber
}

func TestInvoiceResponsesMatchOpenAPI(t *testing.T) {
	doc, err := openapi3.NewLoader().LoadFromFile("../../../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	ts, db := setupServer(t)
	token := adminToken(t, db)
	contactID := seedContact(t, db)
	revenueID := accountID(t, db, "4-1001")

	check := func(method, requestPath, specPath string, status int, body any) []byte {
		t.Helper()
		resp := doRequest(t, ts, method, requestPath, token, body, nil)
		defer resp.Body.Close()
		payload, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != status {
			t.Fatalf("%s %s status=%d want %d: %s", method, requestPath, resp.StatusCode, status, payload)
		}
		validateOpenAPIJSON(t, doc, method, specPath, status, payload)
		return payload
	}

	createdBody := check(http.MethodPost, "/api/v1/invoices", "/invoices", http.StatusCreated, defaultInvoiceBody(contactID, revenueID))
	var created struct {
		Data struct {
			ID int `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(createdBody, &created); err != nil {
		t.Fatal(err)
	}
	idPath := fmt.Sprintf("/api/v1/invoices/%d", created.Data.ID)
	check(http.MethodGet, "/api/v1/invoices", "/invoices", http.StatusOK, nil)
	check(http.MethodGet, idPath, "/invoices/{id}", http.StatusOK, nil)
	check(http.MethodPost, idPath+"/send", "/invoices/{id}/send", http.StatusOK, nil)
	check(http.MethodPost, idPath+"/payment", "/invoices/{id}/payment", http.StatusOK, map[string]any{
		"amount": "500000", "payment_date": "2026-05-20", "payment_account": accountID(t, db, "1-1001"),
	})
}

func TestListInvoices(t *testing.T) {
	ts, db := setupServer(t)
	token := adminToken(t, db)
	cid := seedContact(t, db)
	rev := accountID(t, db, "4-1001")

	createInvoice(t, ts, token, defaultInvoiceBody(cid, rev))
	createInvoice(t, ts, token, defaultInvoiceBody(cid, rev))

	resp := doRequest(t, ts, http.MethodGet, "/api/v1/invoices", token, nil, nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status: got %d, want 200", resp.StatusCode)
	}
	var env struct {
		Data []json.RawMessage `json:"data"`
		Meta v1.Meta           `json:"meta"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if env.Meta.Total < 2 {
		t.Errorf("total: got %d, want >= 2", env.Meta.Total)
	}
}

func TestGetInvoice(t *testing.T) {
	ts, db := setupServer(t)
	token := adminToken(t, db)
	cid := seedContact(t, db)
	rev := accountID(t, db, "4-1001")

	id, _ := createInvoice(t, ts, token, defaultInvoiceBody(cid, rev))

	t.Run("found", func(t *testing.T) {
		resp := doRequest(t, ts, http.MethodGet, fmt.Sprintf("/api/v1/invoices/%d", id), token, nil, nil)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status: got %d, want 200", resp.StatusCode)
		}
		var env struct {
			Data struct {
				ID        int               `json:"id"`
				Status    string            `json:"status"`
				Total     string            `json:"total"`
				AmountDue string            `json:"amount_due"`
				Lines     []json.RawMessage `json:"lines"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if env.Data.ID != id {
			t.Errorf("id: got %d want %d", env.Data.ID, id)
		}
		if env.Data.Total != "500000" {
			t.Errorf("total: got %q want %q", env.Data.Total, "500000")
		}
		if env.Data.AmountDue != "500000" {
			t.Errorf("amount_due: got %q want %q", env.Data.AmountDue, "500000")
		}
		if len(env.Data.Lines) == 0 {
			t.Errorf("expected lines, got none")
		}
	})

	t.Run("not_found", func(t *testing.T) {
		resp := doRequest(t, ts, http.MethodGet, "/api/v1/invoices/999999", token, nil, nil)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("status: got %d want 404", resp.StatusCode)
		}
	})
}

func TestCreateInvoice(t *testing.T) {
	ts, db := setupServer(t)
	cid := seedContact(t, db)
	rev := accountID(t, db, "4-1001")

	t.Run("success", func(t *testing.T) {
		token := adminToken(t, db)
		resp := doRequest(t, ts, http.MethodPost, "/api/v1/invoices", token, defaultInvoiceBody(cid, rev), nil)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("status: got %d want 201", resp.StatusCode)
		}
		var env struct {
			Data struct {
				ID            int    `json:"id"`
				InvoiceNumber string `json:"invoice_number"`
				Status        string `json:"status"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if env.Data.InvoiceNumber == "" {
			t.Error("expected invoice_number, got empty")
		}
		if env.Data.Status != "draft" {
			t.Errorf("status: got %q want draft", env.Data.Status)
		}
	})

	t.Run("no_capability_403", func(t *testing.T) {
		token := noScopeToken(t, db)
		resp := doRequest(t, ts, http.MethodPost, "/api/v1/invoices", token, defaultInvoiceBody(cid, rev), nil)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("status: got %d want 403", resp.StatusCode)
		}
	})

	t.Run("validation_failed", func(t *testing.T) {
		token := adminToken(t, db)
		body := map[string]any{"contact_id": 0, "lines": []any{}}
		resp := doRequest(t, ts, http.MethodPost, "/api/v1/invoices", token, body, nil)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("status: got %d want 422", resp.StatusCode)
		}
	})
}

func TestCreateInvoice_Idempotency(t *testing.T) {
	ts, db := setupServer(t)
	token := adminToken(t, db)
	cid := seedContact(t, db)
	rev := accountID(t, db, "4-1001")
	body := defaultInvoiceBody(cid, rev)

	headers := map[string]string{"Idempotency-Key": "create-key-1"}

	r1 := doRequest(t, ts, http.MethodPost, "/api/v1/invoices", token, body, headers)
	b1, _ := readBody(r1)
	r1.Body.Close()
	if r1.StatusCode != http.StatusCreated {
		t.Fatalf("first: %d", r1.StatusCode)
	}

	r2 := doRequest(t, ts, http.MethodPost, "/api/v1/invoices", token, body, headers)
	b2, _ := readBody(r2)
	r2.Body.Close()
	if r2.StatusCode != http.StatusCreated {
		t.Fatalf("second: %d", r2.StatusCode)
	}

	if string(b1) != string(b2) {
		t.Errorf("responses differ:\n%s\n---\n%s", b1, b2)
	}

	var count int
	db.QueryRow("SELECT COUNT(*) FROM invoices").Scan(&count)
	if count != 1 {
		t.Errorf("invoices count: got %d, want 1", count)
	}
}

func TestUpdateInvoiceChecksTargetBeforeDecodingBody(t *testing.T) {
	ts, db := setupServer(t)
	token := adminToken(t, db)
	cid := seedContact(t, db)
	rev := accountID(t, db, "4-1001")
	id, _ := createInvoice(t, ts, token, defaultInvoiceBody(cid, rev))
	if _, err := db.Exec("UPDATE invoices SET status=? WHERE id=?", model.StatusSent, id); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		path string
		want int
	}{
		{name: "missing", path: "/api/v1/invoices/999999", want: http.StatusNotFound},
		{name: "non_draft", path: fmt.Sprintf("/api/v1/invoices/%d", id), want: http.StatusConflict},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := doRawJSONRequest(t, ts, http.MethodPut, tt.path, token, "{")
			defer resp.Body.Close()
			if resp.StatusCode != tt.want {
				t.Fatalf("status=%d want %d", resp.StatusCode, tt.want)
			}
		})
	}
}

func TestPaymentPreservesDecodeValidationAndStatusPrecedence(t *testing.T) {
	ts, db := setupServer(t)
	token := adminToken(t, db)
	cid := seedContact(t, db)
	rev := accountID(t, db, "4-1001")
	id, _ := createInvoice(t, ts, token, defaultInvoiceBody(cid, rev))

	tests := []struct {
		name string
		path string
		body string
		want int
	}{
		{name: "missing_before_decode", path: "/api/v1/invoices/999999/payment", body: "{", want: http.StatusNotFound},
		{name: "decode_before_status", path: fmt.Sprintf("/api/v1/invoices/%d/payment", id), body: "{", want: http.StatusBadRequest},
		{name: "validation_before_status", path: fmt.Sprintf("/api/v1/invoices/%d/payment", id), body: `{}`, want: http.StatusUnprocessableEntity},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := doRawJSONRequest(t, ts, http.MethodPost, tt.path, token, tt.body)
			defer resp.Body.Close()
			if resp.StatusCode != tt.want {
				t.Fatalf("status=%d want %d", resp.StatusCode, tt.want)
			}
		})
	}
}

func TestSendInvoice(t *testing.T) {
	ts, db := setupServer(t)
	token := adminToken(t, db)
	cid := seedContact(t, db)
	rev := accountID(t, db, "4-1001")
	id, _ := createInvoice(t, ts, token, defaultInvoiceBody(cid, rev))

	t.Run("success", func(t *testing.T) {
		resp := doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/send", id), token, nil, nil)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status: got %d want 200", resp.StatusCode)
		}
		var env struct {
			Data struct {
				Status string `json:"status"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if env.Data.Status != "sent" {
			t.Errorf("status: got %q want sent", env.Data.Status)
		}
	})

	t.Run("already_sent_409", func(t *testing.T) {
		resp := doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/send", id), token, nil, nil)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("status: got %d want 409", resp.StatusCode)
		}
	})
}

func TestSendInvoice_Idempotency(t *testing.T) {
	ts, db := setupServer(t)
	token := adminToken(t, db)
	cid := seedContact(t, db)
	rev := accountID(t, db, "4-1001")
	id, _ := createInvoice(t, ts, token, defaultInvoiceBody(cid, rev))

	headers := map[string]string{"Idempotency-Key": "send-key-1"}

	r1 := doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/send", id), token, nil, headers)
	b1, _ := readBody(r1)
	r1.Body.Close()
	if r1.StatusCode != http.StatusOK {
		t.Fatalf("first: %d", r1.StatusCode)
	}

	r2 := doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/send", id), token, nil, headers)
	b2, _ := readBody(r2)
	r2.Body.Close()
	if r2.StatusCode != http.StatusOK {
		t.Fatalf("second: %d", r2.StatusCode)
	}
	if string(b1) != string(b2) {
		t.Errorf("responses differ")
	}

	var jeCount int
	db.QueryRow("SELECT COUNT(*) FROM journal_entries WHERE source_type = 'invoice'").Scan(&jeCount)
	if jeCount != 1 {
		t.Errorf("journal entries: got %d, want 1", jeCount)
	}
}

func TestInvoicePayment(t *testing.T) {
	ts, db := setupServer(t)
	token := adminToken(t, db)
	cid := seedContact(t, db)
	rev := accountID(t, db, "4-1001")
	bank := accountID(t, db, "1-1002")

	id, _ := createInvoice(t, ts, token, defaultInvoiceBody(cid, rev))
	r := doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/send", id), token, nil, nil)
	r.Body.Close()

	t.Run("partial_payment", func(t *testing.T) {
		body := map[string]any{
			"amount":          "200000",
			"payment_date":    "2026-05-15",
			"payment_account": bank,
		}
		resp := doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/payment", id), token, body, nil)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status: got %d want 200", resp.StatusCode)
		}
		var env struct {
			Data struct {
				Status string `json:"status"`
			} `json:"data"`
		}
		json.NewDecoder(resp.Body).Decode(&env)
		if env.Data.Status != "partial" {
			t.Errorf("status: got %q want partial", env.Data.Status)
		}
	})

	t.Run("full_payment", func(t *testing.T) {
		body := map[string]any{
			"amount":          "300000",
			"payment_date":    "2026-05-20",
			"payment_account": bank,
		}
		resp := doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/payment", id), token, body, nil)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status: got %d want 200", resp.StatusCode)
		}
		var env struct {
			Data struct {
				Status string `json:"status"`
			} `json:"data"`
		}
		json.NewDecoder(resp.Body).Decode(&env)
		if env.Data.Status != "paid" {
			t.Errorf("status: got %q want paid", env.Data.Status)
		}
	})

	t.Run("over_payment_422", func(t *testing.T) {
		id2, _ := createInvoice(t, ts, token, defaultInvoiceBody(cid, rev))
		r := doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/send", id2), token, nil, nil)
		r.Body.Close()

		body := map[string]any{
			"amount":          "9999999",
			"payment_date":    "2026-05-15",
			"payment_account": bank,
		}
		resp := doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/payment", id2), token, body, nil)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("status: got %d want 422", resp.StatusCode)
		}
	})
}

func TestInvoicePayment_Idempotency(t *testing.T) {
	ts, db := setupServer(t)
	token := adminToken(t, db)
	cid := seedContact(t, db)
	rev := accountID(t, db, "4-1001")
	bank := accountID(t, db, "1-1002")

	id, _ := createInvoice(t, ts, token, defaultInvoiceBody(cid, rev))
	r := doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/send", id), token, nil, nil)
	r.Body.Close()

	body := map[string]any{
		"amount":          "100000",
		"payment_date":    "2026-05-15",
		"payment_account": bank,
	}
	headers := map[string]string{"Idempotency-Key": "pay-key-1"}

	r1 := doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/payment", id), token, body, headers)
	b1, _ := readBody(r1)
	r1.Body.Close()
	if r1.StatusCode != http.StatusOK {
		t.Fatalf("first: %d", r1.StatusCode)
	}

	r2 := doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/payment", id), token, body, headers)
	b2, _ := readBody(r2)
	r2.Body.Close()
	if r2.StatusCode != http.StatusOK {
		t.Fatalf("second: %d", r2.StatusCode)
	}
	if string(b1) != string(b2) {
		t.Errorf("responses differ")
	}

	var payCount int
	db.QueryRow("SELECT COUNT(*) FROM payments WHERE reference_id = ? AND payment_type = 'invoice'", id).Scan(&payCount)
	if payCount != 1 {
		t.Errorf("payments: got %d, want 1", payCount)
	}
}

func TestUpdateInvoice_NonDraft(t *testing.T) {
	ts, db := setupServer(t)
	token := adminToken(t, db)
	cid := seedContact(t, db)
	rev := accountID(t, db, "4-1001")
	id, _ := createInvoice(t, ts, token, defaultInvoiceBody(cid, rev))
	r := doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/send", id), token, nil, nil)
	r.Body.Close()

	resp := doRequest(t, ts, http.MethodPut, fmt.Sprintf("/api/v1/invoices/%d", id), token, defaultInvoiceBody(cid, rev), nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("status: got %d want 409", resp.StatusCode)
	}
}

func TestDeleteInvoice_NonDraft(t *testing.T) {
	ts, db := setupServer(t)
	token := adminToken(t, db)
	cid := seedContact(t, db)
	rev := accountID(t, db, "4-1001")
	id, _ := createInvoice(t, ts, token, defaultInvoiceBody(cid, rev))
	r := doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/send", id), token, nil, nil)
	r.Body.Close()

	resp := doRequest(t, ts, http.MethodDelete, fmt.Sprintf("/api/v1/invoices/%d", id), token, nil, nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("status: got %d want 409", resp.StatusCode)
	}
}

func TestDeleteInvoice_Draft(t *testing.T) {
	ts, db := setupServer(t)
	token := adminToken(t, db)
	cid := seedContact(t, db)
	rev := accountID(t, db, "4-1001")
	id, _ := createInvoice(t, ts, token, defaultInvoiceBody(cid, rev))

	resp := doRequest(t, ts, http.MethodDelete, fmt.Sprintf("/api/v1/invoices/%d", id), token, nil, nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status: got %d want 204", resp.StatusCode)
	}
}

func TestGenerateRecurring(t *testing.T) {
	ts, db := setupServer(t)
	token := adminToken(t, db)
	cid := seedContact(t, db)

	// Give the contact distance pricing so the generator picks it up.
	db.Exec("UPDATE contacts SET distance_km = 8.5, has_sibling_discount = 1, is_return_only = 1 WHERE id = ?", cid)

	t.Run("success", func(t *testing.T) {
		resp := doRequest(t, ts, http.MethodPost, "/api/v1/invoices/generate-recurring", token, nil, nil)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status: got %d want 200", resp.StatusCode)
		}
		var env struct {
			Data struct {
				Created int `json:"created"`
				Skipped int `json:"skipped"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if env.Data.Created < 1 {
			t.Errorf("created: got %d want >= 1", env.Data.Created)
		}
	})

	t.Run("no_capability_403", func(t *testing.T) {
		tok := noScopeToken(t, db)
		resp := doRequest(t, ts, http.MethodPost, "/api/v1/invoices/generate-recurring", tok, nil, nil)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("status: got %d want 403", resp.StatusCode)
		}
	})
}

func TestBulkDelete(t *testing.T) {
	ts, db := setupServer(t)
	token := adminToken(t, db)
	cid := seedContact(t, db)
	rev := accountID(t, db, "4-1001")

	id1, _ := createInvoice(t, ts, token, defaultInvoiceBody(cid, rev))
	id2, _ := createInvoice(t, ts, token, defaultInvoiceBody(cid, rev))

	t.Run("success", func(t *testing.T) {
		body := map[string]any{"ids": []int{id1, id2}}
		resp := doRequest(t, ts, http.MethodPost, "/api/v1/invoices/bulk-delete", token, body, nil)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status: got %d want 200", resp.StatusCode)
		}
		var env struct {
			Data struct {
				Deleted int   `json:"deleted"`
				Skipped []int `json:"skipped"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if env.Data.Deleted != 2 {
			t.Errorf("deleted: got %d want 2", env.Data.Deleted)
		}
	})

	t.Run("empty_422", func(t *testing.T) {
		resp := doRequest(t, ts, http.MethodPost, "/api/v1/invoices/bulk-delete", token, map[string]any{"ids": []int{}}, nil)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("status: got %d want 422", resp.StatusCode)
		}
	})

	t.Run("no_capability_403", func(t *testing.T) {
		tok := noScopeToken(t, db)
		resp := doRequest(t, ts, http.MethodPost, "/api/v1/invoices/bulk-delete", tok, map[string]any{"ids": []int{1}}, nil)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("status: got %d want 403", resp.StatusCode)
		}
	})
}

func TestBulkSend(t *testing.T) {
	ts, db := setupServer(t)
	token := adminToken(t, db)
	cid := seedContact(t, db)
	rev := accountID(t, db, "4-1001")

	id1, _ := createInvoice(t, ts, token, defaultInvoiceBody(cid, rev))
	id2, _ := createInvoice(t, ts, token, defaultInvoiceBody(cid, rev))

	t.Run("success", func(t *testing.T) {
		body := map[string]any{"ids": []int{id1, id2}}
		resp := doRequest(t, ts, http.MethodPost, "/api/v1/invoices/bulk-send", token, body, nil)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status: got %d want 200", resp.StatusCode)
		}
		var env struct {
			Data struct {
				Sent int `json:"sent"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if env.Data.Sent != 2 {
			t.Errorf("sent: got %d want 2", env.Data.Sent)
		}
	})

	t.Run("empty_422", func(t *testing.T) {
		resp := doRequest(t, ts, http.MethodPost, "/api/v1/invoices/bulk-send", token, map[string]any{"ids": []int{}}, nil)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("status: got %d want 422", resp.StatusCode)
		}
	})

	t.Run("no_capability_403", func(t *testing.T) {
		tok := noScopeToken(t, db)
		resp := doRequest(t, ts, http.MethodPost, "/api/v1/invoices/bulk-send", tok, map[string]any{"ids": []int{1}}, nil)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("status: got %d want 403", resp.StatusCode)
		}
	})
}

func readBody(r *http.Response) ([]byte, error) {
	buf := new(bytes.Buffer)
	_, err := buf.ReadFrom(r.Body)
	return buf.Bytes(), err
}

func TestInvoicePDF(t *testing.T) {
	ts, db := setupServer(t)
	token := adminToken(t, db)
	cid := seedContact(t, db)
	rev := accountID(t, db, "4-1001")

	id, _ := createInvoice(t, ts, token, defaultInvoiceBody(cid, rev))

	t.Run("success", func(t *testing.T) {
		resp := doRequest(t, ts, http.MethodGet, fmt.Sprintf("/api/v1/invoices/%d/pdf", id), token, nil, nil)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status: got %d, want 200", resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); ct != "application/pdf" {
			t.Errorf("Content-Type: got %q, want application/pdf", ct)
		}
		body, err := readBody(resp)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		if len(body) == 0 {
			t.Error("expected non-empty PDF body")
		}
	})

	t.Run("forbidden_without_capability", func(t *testing.T) {
		viewerID := testutil.CreateTestUser(t, db, "pdf-viewer", "pw", "viewer")
		_, tok, err := testutil.CreateAPIToken(db, viewerID, "pdf-viewer-tok",
			[]string{model.CapReportsView}, nil)
		if err != nil {
			t.Fatalf("create token: %v", err)
		}
		resp := doRequest(t, ts, http.MethodGet, fmt.Sprintf("/api/v1/invoices/%d/pdf", id), tok, nil, nil)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("status: got %d, want 403 (bank details require invoices.manage)", resp.StatusCode)
		}
	})

	t.Run("not_found", func(t *testing.T) {
		resp := doRequest(t, ts, http.MethodGet, "/api/v1/invoices/999999/pdf", token, nil, nil)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("status: got %d, want 404", resp.StatusCode)
		}
	})

	t.Run("invalid_id", func(t *testing.T) {
		resp := doRequest(t, ts, http.MethodGet, "/api/v1/invoices/notanumber/pdf", token, nil, nil)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("status: got %d, want 404", resp.StatusCode)
		}
	})
}

func TestUpdateDraftInvoice(t *testing.T) {
	ts, db := setupServer(t)
	token := adminToken(t, db)
	body := defaultInvoiceBody(seedContact(t, db), accountID(t, db, "4-1001"))
	id, _ := createInvoice(t, ts, token, body)
	put := func(body any) (int, map[string]any) {
		t.Helper()
		resp := doRequest(t, ts, http.MethodPut, fmt.Sprintf("/api/v1/invoices/%d", id), token, body, nil)
		defer resp.Body.Close()
		var out map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, out
	}
	body["notes"] = "changed"
	body["tax_amount"] = "500"
	if code, out := put(body); code != http.StatusOK || out["data"].(map[string]any)["notes"] != "changed" {
		t.Fatalf("update: %d %v", code, out)
	}
	var tax, total, subtotal int
	if err := db.QueryRow("SELECT tax_amount,total,subtotal FROM invoices WHERE id=?", id).Scan(&tax, &total, &subtotal); err != nil || tax != 500 || total != subtotal+500 {
		t.Errorf("tax %d total %d subtotal %d, err %v", tax, total, subtotal, err)
	}
	body["tax_amount"] = "-5"
	if code, out := put(body); code != http.StatusUnprocessableEntity || out["fields"].(map[string]any)["tax_amount"] == nil {
		t.Errorf("negative tax: %d %v", code, out)
	}
}

func TestPostingIntoLockedBooksIsConflict(t *testing.T) {
	ts, db := setupServer(t)
	token := adminToken(t, db)
	id, _ := createInvoice(t, ts, token, defaultInvoiceBody(seedContact(t, db), accountID(t, db, "4-1001")))
	if _, err := db.Exec("UPDATE company_profile SET books_locked_through='2999-12-31'"); err != nil {
		t.Fatal(err)
	}
	resp := doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/send", id), token, nil, nil)
	defer resp.Body.Close()
	var out struct{ Error, Code string }
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusConflict || out.Code != "conflict" || !strings.HasPrefix(out.Error, "books are locked through") {
		t.Errorf("got %d %+v", resp.StatusCode, out)
	}
}

func TestInvoiceWhatsApp(t *testing.T) {
	doc, err := openapi3.NewLoader().LoadFromFile("../../../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}

	seedWithPhone := func(t *testing.T, db *sql.DB, phone string) int {
		t.Helper()
		res, err := db.Exec("INSERT INTO contacts (name, phone, contact_type, is_active) VALUES (?, ?, 'customer', 1)",
			"Budi", phone)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return int(id)
	}

	portalCodeOf := func(t *testing.T, db *sql.DB, contactID int) sql.NullString {
		t.Helper()
		var code sql.NullString
		if err := db.QueryRow("SELECT portal_code FROM contacts WHERE id = ?", contactID).Scan(&code); err != nil {
			t.Fatal(err)
		}
		return code
	}

	t.Run("sent_partial_overdue_and_paid", func(t *testing.T) {
		ts, db := setupServerWithConfig(t, "https://latasya.example.com/", false)
		token := adminToken(t, db)
		cid := seedWithPhone(t, db, "081234567890")
		rev := accountID(t, db, "4-1001")
		cash := accountID(t, db, "1-1001")
		id, _ := createInvoice(t, ts, token, defaultInvoiceBody(cid, rev))

		// Draft must be rejected with 409 and leave portal_code NULL.
		draftResp := doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/whatsapp", id), token, nil, nil)
		draftResp.Body.Close()
		if draftResp.StatusCode != http.StatusConflict {
			t.Fatalf("draft whatsapp status=%d, want 409", draftResp.StatusCode)
		}
		if portalCodeOf(t, db, cid).Valid {
			t.Fatal("draft whatsapp must not issue portal_code")
		}

		// Mark as sent -> 200 OK.
		sendResp := doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/send", id), token, nil, nil)
		sendResp.Body.Close()
		if sendResp.StatusCode != http.StatusOK {
			t.Fatalf("send status=%d", sendResp.StatusCode)
		}

		resp := doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/whatsapp", id), token, nil, nil)
		defer resp.Body.Close()
		payload, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("whatsapp status=%d: %s", resp.StatusCode, payload)
		}
		validateOpenAPIJSON(t, doc, http.MethodPost, "/invoices/{id}/whatsapp", http.StatusOK, payload)

		var out struct {
			Data struct {
				WhatsAppURL string `json:"whatsapp_url"`
				Message     string `json:"message"`
				PortalURL   string `json:"portal_url"`
				Phone       string `json:"phone"`
			} `json:"data"`
		}
		if err := json.Unmarshal(payload, &out); err != nil {
			t.Fatal(err)
		}
		if out.Data.Phone != "6281234567890" {
			t.Errorf("phone=%q, want 6281234567890", out.Data.Phone)
		}
		if !strings.HasPrefix(out.Data.PortalURL, "https://latasya.example.com/p/") {
			t.Errorf("portal_url=%q, want prefix https://latasya.example.com/p/", out.Data.PortalURL)
		}
		if !strings.HasPrefix(out.Data.WhatsAppURL, "https://api.whatsapp.com/send?phone=6281234567890&text=") {
			t.Errorf("whatsapp_url=%q", out.Data.WhatsAppURL)
		}
		parsedWA, err := url.Parse(out.Data.WhatsAppURL)
		if err != nil || parsedWA.Query().Get("text") != out.Data.Message {
			t.Errorf("whatsapp_url text=%q, want %q (err=%v)", parsedWA.Query().Get("text"), out.Data.Message, err)
		}
		if !strings.Contains(out.Data.Message, "Ananda Budi bulan Mei sebesar Rp 500.000") || !strings.Contains(out.Data.Message, out.Data.PortalURL) {
			t.Errorf("unexpected message: %q", out.Data.Message)
		}

		// Partial payment -> reminder uses remaining balance (Rp 300.000), not total.
		partResp := doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/payment", id), token, map[string]any{
			"amount": "200000", "payment_date": "2026-05-15", "payment_account": cash,
		}, nil)
		partResp.Body.Close()
		if partResp.StatusCode != http.StatusOK {
			t.Fatalf("partial payment status=%d", partResp.StatusCode)
		}
		partWA := doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/whatsapp", id), token, nil, nil)
		partBody, _ := io.ReadAll(partWA.Body)
		partWA.Body.Close()
		if partWA.StatusCode != http.StatusOK {
			t.Fatalf("partial whatsapp status=%d: %s", partWA.StatusCode, partBody)
		}
		var partOut struct {
			Data struct {
				Message string `json:"message"`
			} `json:"data"`
		}
		if err := json.Unmarshal(partBody, &partOut); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(partOut.Data.Message, "sebesar Rp 300.000") {
			t.Errorf("partial message=%q, want remaining amount due Rp 300.000", partOut.Data.Message)
		}

		// Overdue status -> 200 OK.
		if _, err := db.Exec("UPDATE invoices SET status='overdue' WHERE id=?", id); err != nil {
			t.Fatal(err)
		}
		overdueWA := doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/whatsapp", id), token, nil, nil)
		overdueWA.Body.Close()
		if overdueWA.StatusCode != http.StatusOK {
			t.Fatalf("overdue whatsapp status=%d, want 200", overdueWA.StatusCode)
		}

		// Pay remaining balance on a fresh contact -> 409 without issuing portal_code.
		cidPaid := seedWithPhone(t, db, "081299998888")
		paidID, _ := createInvoice(t, ts, token, defaultInvoiceBody(cidPaid, rev))
		doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/send", paidID), token, nil, nil).Body.Close()
		payResp := doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/payment", paidID), token, map[string]any{
			"amount": "500000", "payment_date": "2026-05-20", "payment_account": cash,
		}, nil)
		payResp.Body.Close()
		if payResp.StatusCode != http.StatusOK {
			t.Fatalf("payment status=%d", payResp.StatusCode)
		}
		paidResp := doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/whatsapp", paidID), token, nil, nil)
		paidResp.Body.Close()
		if paidResp.StatusCode != http.StatusConflict {
			t.Fatalf("paid whatsapp status=%d, want 409", paidResp.StatusCode)
		}
		if portalCodeOf(t, db, cidPaid).Valid {
			t.Fatal("paid invoice 409 must not issue portal_code")
		}
	})

	t.Run("contact_without_phone_or_digits_is_422", func(t *testing.T) {
		ts, db := setupServerWithConfig(t, "https://latasya.example.com", false)
		token := adminToken(t, db)
		for _, phone := range []string{"", "-", "N/A"} {
			var cid int
			if phone == "" {
				cid = seedContact(t, db)
			} else {
				cid = seedWithPhone(t, db, phone)
			}
			id, _ := createInvoice(t, ts, token, defaultInvoiceBody(cid, accountID(t, db, "4-1001")))
			doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/send", id), token, nil, nil).Body.Close()

			resp := doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/whatsapp", id), token, nil, nil)
			resp.Body.Close()
			if resp.StatusCode != http.StatusUnprocessableEntity {
				t.Fatalf("phone=%q status=%d, want 422", phone, resp.StatusCode)
			}
			if portalCodeOf(t, db, cid).Valid {
				t.Fatalf("phone=%q 422 must not issue portal_code", phone)
			}
		}
	})

	t.Run("public_url_and_loopback_guards", func(t *testing.T) {
		for _, cfg := range []string{"", "/", "latasya.example.com"} {
			ts, db := setupServerWithConfig(t, cfg, false)
			token := adminToken(t, db)
			cid := seedWithPhone(t, db, "081234567890")
			id, _ := createInvoice(t, ts, token, defaultInvoiceBody(cid, accountID(t, db, "4-1001")))
			doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/send", id), token, nil, nil).Body.Close()

			resp := doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/whatsapp", id), token, nil, nil)
			resp.Body.Close()
			if resp.StatusCode != http.StatusConflict {
				t.Fatalf("PublicURL=%q loopback status=%d, want 409", cfg, resp.StatusCode)
			}
		}

		// Non-loopback host without PUBLIC_URL is allowed and uses https://<Host>.
		ts, db := setupServerWithConfig(t, "", false)
		token := adminToken(t, db)
		cid := seedWithPhone(t, db, "081234567890")
		id, _ := createInvoice(t, ts, token, defaultInvoiceBody(cid, accountID(t, db, "4-1001")))
		doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/send", id), token, nil, nil).Body.Close()

		req, _ := http.NewRequest(http.MethodPost, ts.URL+fmt.Sprintf("/api/v1/invoices/%d/whatsapp", id), nil)
		req.Host = "erp.latasya.test"
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("non-loopback host status=%d, want 200", resp.StatusCode)
		}
		var out struct {
			Data struct {
				PortalURL string `json:"portal_url"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(out.Data.PortalURL, "https://erp.latasya.test/p/") {
			t.Errorf("non-loopback portal_url=%q", out.Data.PortalURL)
		}
	})

	t.Run("loopback_allowed_in_dev_mode", func(t *testing.T) {
		ts, db := setupServerWithConfig(t, "", true)
		token := adminToken(t, db)
		cid := seedWithPhone(t, db, "081234567890")
		id, _ := createInvoice(t, ts, token, defaultInvoiceBody(cid, accountID(t, db, "4-1001")))
		doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/send", id), token, nil, nil).Body.Close()

		resp := doRequest(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/invoices/%d/whatsapp", id), token, nil, nil)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("dev loopback status=%d, want 200", resp.StatusCode)
		}
		var out struct {
			Data struct {
				PortalURL string `json:"portal_url"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(out.Data.PortalURL, "http://127.0.0.1:") {
			t.Errorf("dev loopback portal_url=%q, want http://127.0.0.1:...", out.Data.PortalURL)
		}
	})

	t.Run("forbidden_and_not_found", func(t *testing.T) {
		ts, db := setupServerWithConfig(t, "https://latasya.example.com", false)
		token := adminToken(t, db)
		noScope := noScopeToken(t, db)

		r403 := doRequest(t, ts, http.MethodPost, "/api/v1/invoices/1/whatsapp", noScope, nil, nil)
		r403.Body.Close()
		if r403.StatusCode != http.StatusForbidden {
			t.Fatalf("forbidden status=%d, want 403", r403.StatusCode)
		}
		r404 := doRequest(t, ts, http.MethodPost, "/api/v1/invoices/999999/whatsapp", token, nil, nil)
		r404.Body.Close()
		if r404.StatusCode != http.StatusNotFound {
			t.Fatalf("not found status=%d, want 404", r404.StatusCode)
		}
		rInvalid := doRequest(t, ts, http.MethodPost, "/api/v1/invoices/bad/whatsapp", token, nil, nil)
		rInvalid.Body.Close()
		if rInvalid.StatusCode != http.StatusNotFound {
			t.Fatalf("invalid id status=%d, want 404", rInvalid.StatusCode)
		}
	})
}
