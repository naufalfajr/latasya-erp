package handler_test

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/naufal/latasya-erp/internal/model"
	"github.com/naufal/latasya-erp/internal/testutil"
)

func TestCashFlowReport_November2026(t *testing.T) {
	t.Parallel()
	ts, db := testServer(t)
	cookies := loginAsAdmin(t, ts)
	if _, err := db.Exec(`INSERT INTO accounts(code,name,account_type,normal_balance) VALUES('2-1300','Utang kepada Pemegang Saham','liability','credit')`); err != nil {
		t.Fatal(err)
	}
	ids := map[string]int{}
	for _, code := range []string{"1-1002", "1-1003", "1-1100", "2-1300", "4-1001", "5-3001"} {
		var id int
		if err := db.QueryRow(`SELECT id FROM accounts WHERE code=?`, code).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids[code] = id
	}
	post := func(date, description, debit, credit string, amount int) {
		t.Helper()
		if _, err := testutil.CreateJournalEntry(db, &model.JournalEntry{EntryDate: date, Description: description, IsPosted: true, CreatedBy: 1},
			[]model.JournalLine{{AccountID: ids[debit], Debit: amount}, {AccountID: ids[credit], Credit: amount}}); err != nil {
			t.Fatal(err)
		}
	}
	post("2026-11-01", "invoice issued", "1-1100", "4-1001", 8650000)
	post("2026-11-02", "customer payment", "1-1002", "1-1100", 8650000)
	post("2026-11-03", "pemindahbukuan", "1-1003", "1-1002", 8650000)
	post("2026-11-30", "driver salary", "5-3001", "1-1003", 9650000)
	post("2026-11-30", "talangan", "1-1003", "2-1300", 1000000)

	get := func(path string) (*http.Response, string) {
		t.Helper()
		req, _ := requestWithCookies(db, "GET", ts.URL+path, cookies, "")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp, string(body)
	}
	const period = "from=2026-11-01&to=2026-11-30"

	_, page := get("/reports/cash-flow?" + period)
	for _, want := range []string{
		"Receipts from customers", "Rp 8.650.000", "(Rp 9.650.000)", "Shareholder advances received",
		"Net cash from investing activities", "Cash on Hand", "lowest balance (Rp 1.000.000)",
		"This month", "Last month", "This year", "/reports/cash-flow.xlsx?from=2026-11-01",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page missing %q", want)
		}
	}

	_, empty := get("/reports/cash-flow?from=2026-12-05&to=2026-12-06")
	if !strings.Contains(empty, "No cash transactions in this period") || !strings.Contains(empty, "Cash at end of period") {
		t.Error("empty period must still show opening and closing cash")
	}

	// The drill-down lists the payment, not the non-cash invoice posting.
	_, drill := get("/journals?cash=1&account=" + strconv.Itoa(ids["1-1100"]) + "&" + period)
	if !strings.Contains(drill, "customer payment") || strings.Contains(drill, "invoice issued") {
		t.Error("drill-down must list only the cash entries of the account")
	}

	resp, pdf := get("/reports/cash-flow.pdf?" + period)
	if resp.Header.Get("Content-Type") != "application/pdf" || !strings.HasPrefix(pdf, "%PDF-") || !strings.Contains(pdf, `\(9.650.000\)`) {
		t.Error("PDF export is missing the statement")
	}
	_, book := get("/reports/cash-flow.xlsx?" + period)
	zr, err := zip.NewReader(bytes.NewReader([]byte(book)), int64(len(book)))
	if err != nil {
		t.Fatalf("xlsx: %v", err)
	}
	f, err := zr.Open("xl/worksheets/sheet1.xml")
	if err != nil {
		t.Fatal(err)
	}
	sheet, _ := io.ReadAll(f)
	if !strings.Contains(string(sheet), "<v>-9650000</v>") {
		t.Error("Excel export must hold numeric amounts")
	}
	if resp, _ := get("/reports/cash-flow.pdf?from=x&to=y"); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("invalid export dates: got %d, want 400", resp.StatusCode)
	}
}
