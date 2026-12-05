package reports_test

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	v1 "github.com/naufal/latasya-erp/internal/api/v1"
	"github.com/naufal/latasya-erp/internal/api/v1/reports"
	"github.com/naufal/latasya-erp/internal/company"
	"github.com/naufal/latasya-erp/internal/model"
	"github.com/naufal/latasya-erp/internal/reporting"
	"github.com/naufal/latasya-erp/internal/testutil"
)

func newTestServer(t *testing.T, db *sql.DB) *httptest.Server {
	t.Helper()
	h := &reports.Handler{Reporting: reporting.New(db), Company: company.New(db)}
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)
	ts := httptest.NewServer(v1.BearerOrCookie(db)(mux))
	t.Cleanup(ts.Close)
	return ts
}

func adminToken(t *testing.T, db *sql.DB) string {
	t.Helper()
	var adminID int
	if err := db.QueryRow("SELECT id FROM users WHERE username = 'admin'").Scan(&adminID); err != nil {
		t.Fatalf("get admin: %v", err)
	}
	_, tok, err := testutil.CreateAPIToken(db, adminID,
		fmt.Sprintf("test-reports-%d", time.Now().UnixNano()),
		model.AllCapabilities, nil)
	if err != nil {
		t.Fatalf("create token: %v", err)
	}
	return tok
}

func doReq(t *testing.T, ts *httptest.Server, method, path, bearer string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, ts.URL+path, bytes.NewReader(nil))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	return resp
}

func TestTrialBalance(t *testing.T) {
	db := testutil.SetupTestDB(t)
	ts := newTestServer(t, db)
	tok := adminToken(t, db)

	t.Run("unauthenticated returns 401", func(t *testing.T) {
		resp := doReq(t, ts, http.MethodGet, "/api/v1/reports/trial-balance", "")
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("expected 401, got %d", resp.StatusCode)
		}
	})

	t.Run("authenticated returns 200 with expected shape", func(t *testing.T) {
		resp := doReq(t, ts, http.MethodGet, "/api/v1/reports/trial-balance", tok)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
		var env struct {
			Data struct {
				Rows        []any  `json:"rows"`
				TotalDebit  string `json:"total_debit"`
				TotalCredit string `json:"total_credit"`
				From        string `json:"from"`
				To          string `json:"to"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if env.Data.TotalDebit == "" {
			t.Error("expected total_debit string")
		}
		if env.Data.From == "" {
			t.Error("expected from date")
		}
	})
}

func TestProfitLoss(t *testing.T) {
	db := testutil.SetupTestDB(t)
	ts := newTestServer(t, db)
	tok := adminToken(t, db)

	resp := doReq(t, ts, http.MethodGet, "/api/v1/reports/profit-loss", tok)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	var env struct {
		Data struct {
			Revenue      []any  `json:"revenue"`
			Expenses     []any  `json:"expenses"`
			TotalRevenue string `json:"total_revenue"`
			NetIncome    string `json:"net_income"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if env.Data.TotalRevenue == "" {
		t.Error("expected total_revenue string")
	}
}

func TestBalanceSheet(t *testing.T) {
	db := testutil.SetupTestDB(t)
	ts := newTestServer(t, db)
	tok := adminToken(t, db)

	resp := doReq(t, ts, http.MethodGet, "/api/v1/reports/balance-sheet", tok)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	var env struct {
		Data struct {
			Assets struct {
				Total string `json:"total"`
			} `json:"assets"`
			AsOf string `json:"as_of"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if env.Data.AsOf == "" {
		t.Error("expected as_of date")
	}
}

func TestCashFlow(t *testing.T) {
	db := testutil.SetupTestDB(t)
	ts := newTestServer(t, db)
	tok := adminToken(t, db)

	resp := doReq(t, ts, http.MethodGet, "/api/v1/reports/cash-flow", tok)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	var env struct {
		Data struct {
			ClosingCash string `json:"closing_cash"`
			Operating   *struct {
				Lines []any  `json:"lines"`
				Net   string `json:"net"`
			} `json:"operating"`
			Accounts []struct {
				Inflow string `json:"inflow"`
			} `json:"accounts"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if env.Data.ClosingCash == "" {
		t.Error("expected closing_cash string")
	}
	if op := env.Data.Operating; op == nil || op.Lines == nil || op.Net != "0" {
		t.Errorf("expected an empty operating section, got %+v", op)
	}
	if len(env.Data.Accounts) != 3 || env.Data.Accounts[0].Inflow != "0" {
		t.Errorf("expected every cash account with zero activity, got %+v", env.Data.Accounts)
	}
}

func TestCashFlowWithoutConfigurationReturnsUnavailableFigures(t *testing.T) {
	db := testutil.SetupTestDB(t)
	if _, err := db.Exec(`UPDATE accounts SET is_cash = 0`); err != nil {
		t.Fatal(err)
	}
	ts := newTestServer(t, db)
	resp := doReq(t, ts, http.MethodGet, "/api/v1/reports/cash-flow", adminToken(t, db))
	defer resp.Body.Close()
	var env struct {
		Data struct {
			CashConfigured bool    `json:"cash_configured"`
			ClosingCash    *string `json:"closing_cash"`
			TotalMovement  *string `json:"total_movement"`
			Operating      *any    `json:"operating"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		t.Fatal(err)
	}
	if env.Data.CashConfigured || env.Data.ClosingCash != nil || env.Data.TotalMovement != nil || env.Data.Operating != nil {
		t.Fatalf("unconfigured cash figures must be unavailable: %+v", env.Data)
	}
}

func TestGeneralLedger(t *testing.T) {
	db := testutil.SetupTestDB(t)
	ts := newTestServer(t, db)
	tok := adminToken(t, db)

	t.Run("missing account param returns 400", func(t *testing.T) {
		resp := doReq(t, ts, http.MethodGet, "/api/v1/reports/general-ledger", tok)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("expected 400, got %d", resp.StatusCode)
		}
	})

	t.Run("nonexistent account returns 404", func(t *testing.T) {
		resp := doReq(t, ts, http.MethodGet, "/api/v1/reports/general-ledger?account=999999", tok)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("expected 404, got %d", resp.StatusCode)
		}
	})

	t.Run("valid account returns 200", func(t *testing.T) {
		var accountID int
		if err := db.QueryRow("SELECT id FROM accounts LIMIT 1").Scan(&accountID); err != nil {
			t.Fatalf("get account: %v", err)
		}
		resp := doReq(t, ts, http.MethodGet, fmt.Sprintf("/api/v1/reports/general-ledger?account=%d", accountID), tok)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
		var env struct {
			Data struct {
				AccountID int    `json:"account_id"`
				Entries   []any  `json:"entries"`
				From      string `json:"from"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if env.Data.AccountID != accountID {
			t.Errorf("expected account_id %d, got %d", accountID, env.Data.AccountID)
		}
	})
}

func TestCapabilityEnforcement(t *testing.T) {
	db := testutil.SetupTestDB(t)
	ts := newTestServer(t, db)

	// The viewer role holds reports.view, but this token's scopes are empty:
	// the request-time scope∩role intersection must deny it.
	viewerID := testutil.CreateTestUser(t, db, "viewer-reports", "pw", "viewer")
	_, noCapTok, err := testutil.CreateAPIToken(db, viewerID, "no-cap-reports", []string{}, nil)
	if err != nil {
		t.Fatalf("create token: %v", err)
	}

	endpoints := []string{
		"/api/v1/reports/trial-balance",
		"/api/v1/reports/profit-loss",
		"/api/v1/reports/balance-sheet",
		"/api/v1/reports/book-lock",
		"/api/v1/reports/cash-flow",
		"/api/v1/reports/general-ledger",
	}
	for _, ep := range endpoints {
		resp := doReq(t, ts, http.MethodGet, ep, noCapTok)
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s with empty-scope token: got %d, want 403", ep, resp.StatusCode)
		}
	}

	// A token that does carry reports.view passes the gate.
	_, reportTok, err := testutil.CreateAPIToken(db, viewerID, "report-scope",
		[]string{model.CapReportsView}, nil)
	if err != nil {
		t.Fatalf("create token: %v", err)
	}
	resp := doReq(t, ts, http.MethodGet, "/api/v1/reports/trial-balance", reportTok)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("viewer token with reports.view scope: got %d, want 200", resp.StatusCode)
	}
}

// Fields that predate the statement keep their meaning: movements is the net
// per cash account with zero accounts omitted, transfers included.
func TestCashFlowContract(t *testing.T) {
	db := testutil.SetupTestDB(t)
	ts := newTestServer(t, db)
	account := func(code string) (id int) {
		t.Helper()
		if err := db.QueryRow(`SELECT id FROM accounts WHERE code=?`, code).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	cash, bank, ar := account("1-1001"), account("1-1002"), account("1-1100")
	for _, lines := range [][]model.JournalLine{
		{{AccountID: bank, Debit: 1000}, {AccountID: ar, Credit: 1000}},
		{{AccountID: cash, Debit: 300}, {AccountID: bank, Credit: 300}},
		{{AccountID: ar, Debit: 500}, {AccountID: cash, Credit: 500}},
	} {
		if _, err := testutil.CreateJournalEntry(db, &model.JournalEntry{EntryDate: "2026-11-10", Description: "x", IsPosted: true, CreatedBy: 1}, lines); err != nil {
			t.Fatal(err)
		}
	}
	resp := doReq(t, ts, http.MethodGet, "/api/v1/reports/cash-flow?from=2026-11-01&to=2026-11-30", adminToken(t, db))
	defer resp.Body.Close()
	var env struct {
		Data map[string]any `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		t.Fatal(err)
	}
	line := func(label, in, out, net string) map[string]any {
		return map[string]any{"label": label, "account_id": float64(ar), "inflow": in, "outflow": out, "net": net}
	}
	for key, want := range map[string]any{
		"movements": []any{
			map[string]any{"account_code": "1-1001", "account_name": "Cash on Hand", "amount": "-200"},
			map[string]any{"account_code": "1-1002", "account_name": "Bank Account - BCA", "amount": "700"},
		},
		"total_movement": "500", "net_cash_change": "500", "opening_cash": "0", "closing_cash": "500",
		"from": "2026-11-01", "to": "2026-11-30", "cash_configured": true,
		"operating": map[string]any{"net": "500", "lines": []any{
			line("Receipts from customers", "1000", "0", "1000"), line("Refunds to customers", "0", "500", "-500"),
		}},
		"investing": map[string]any{"net": "0", "lines": []any{}},
	} {
		if !reflect.DeepEqual(env.Data[key], want) {
			t.Errorf("%s = %v, want %v", key, env.Data[key], want)
		}
	}
	accounts := env.Data["accounts"].([]any)
	if first := accounts[0].(map[string]any); len(accounts) != 3 || first["transfers_in"] != "300" || first["outflow"] != "500" || first["closing"] != "-200" {
		t.Errorf("accounts = %v", accounts)
	}
	if warnings := env.Data["warnings"].([]any); len(warnings) != 1 || warnings[0].(map[string]any)["lowest_balance"] != "-200" {
		t.Errorf("warnings = %v", warnings)
	}
}

func TestBookLock(t *testing.T) {
	db := testutil.SetupTestDB(t)
	ts := newTestServer(t, db)
	tok := adminToken(t, db)
	for _, want := range []string{"", "2026-03-31"} {
		if err := company.New(db).LockBooks(t.Context(), company.Actor{UserID: 1, CanManage: true}, want); err != nil {
			t.Fatal(err)
		}
		resp := doReq(t, ts, http.MethodGet, "/api/v1/reports/book-lock", tok)
		var env struct {
			Data struct {
				LockedThrough *string `json:"locked_through"`
			} `json:"data"`
		}
		err := json.NewDecoder(resp.Body).Decode(&env)
		resp.Body.Close()
		if err != nil || (want == "") != (env.Data.LockedThrough == nil) || (want != "" && *env.Data.LockedThrough != want) {
			t.Fatalf("want %q, got %v (%v)", want, env.Data.LockedThrough, err)
		}
	}
}
