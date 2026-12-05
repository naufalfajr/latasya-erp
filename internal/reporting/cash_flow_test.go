package reporting_test

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"math/rand/v2"
	"testing"

	"github.com/naufal/latasya-erp/internal/model"
	"github.com/naufal/latasya-erp/internal/reporting"
	"github.com/naufal/latasya-erp/internal/testutil"
)

type leg struct {
	code   string
	amount int // positive = debit
}

func cashFlowDB(t *testing.T) *sql.DB {
	t.Helper()
	db := testutil.SetupTestDB(t)
	if _, err := db.Exec(`INSERT INTO accounts(code,name,account_type,normal_balance) VALUES('2-1300','Utang kepada Pemegang Saham','liability','credit')`); err != nil {
		t.Fatal(err)
	}
	return db
}

func post(t *testing.T, db *sql.DB, date string, posted bool, legs ...leg) {
	t.Helper()
	var lines []model.JournalLine
	for _, l := range legs {
		var id int
		if err := db.QueryRow(`SELECT id FROM accounts WHERE code = ?`, l.code).Scan(&id); err != nil {
			t.Fatalf("account %s: %v", l.code, err)
		}
		lines = append(lines, model.JournalLine{AccountID: id, Debit: max(l.amount, 0), Credit: max(-l.amount, 0)})
	}
	if _, err := testutil.CreateJournalEntry(db, &model.JournalEntry{EntryDate: date, Description: "fixture", IsPosted: posted, CreatedBy: 1}, lines); err != nil {
		t.Fatal(err)
	}
}

func cashFlow(t *testing.T, db *sql.DB, from, to string) *reporting.CashFlowReport {
	t.Helper()
	report, err := reporting.New(db).CashFlow(context.Background(), from, to)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func flowLines(r *reporting.CashFlowReport) map[string]int {
	got := map[string]int{}
	for _, s := range r.Sections() {
		for _, l := range s.Lines {
			got[s.Name+"/"+l.Label] += l.Net
		}
	}
	return got
}

func assertReconciles(t *testing.T, db *sql.DB, r *reporting.CashFlowReport, to string) {
	t.Helper()
	var ledger int
	if err := db.QueryRow(`SELECT COALESCE(SUM(jl.debit-jl.credit),0) FROM journal_lines jl
		JOIN journal_entries je ON je.id=jl.entry_id JOIN accounts a ON a.id=jl.account_id
		WHERE a.is_cash=1 AND je.is_posted=1 AND je.entry_date<=?`, to).Scan(&ledger); err != nil {
		t.Fatal(err)
	}
	if r.ClosingCash != ledger || r.OpeningCash+r.Operating.Net+r.Investing.Net+r.Financing.Net != ledger {
		t.Errorf("statement does not reconcile to ledger %d: %+v", ledger, r)
	}
	if r.Totals.TransfersIn != r.Totals.TransfersOut {
		t.Errorf("transfers in %d != out %d", r.Totals.TransfersIn, r.Totals.TransfersOut)
	}
	for _, a := range r.Accounts {
		if a.Opening+a.Inflow-a.Outflow != a.Closing {
			t.Errorf("account does not reconcile: %+v", a)
		}
	}
}

func TestCashFlow_Classification(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		override  string // "code=category"
		legs      []leg
		want      map[string]int
		transfers int
	}{
		{name: "invoice payment", legs: []leg{{"1-1002", 100}, {"1-1100", -100}}, want: map[string]int{"operating/Receipts from customers": 100}},
		{name: "expense", legs: []leg{{"5-1001", 90}, {"1-1001", -90}}, want: map[string]int{"operating/Payments: Fuel - Solar/Diesel": -90}},
		{name: "shareholder advance", legs: []leg{{"1-1002", 70}, {"2-1300", -70}}, want: map[string]int{"financing/Shareholder advances received": 70}},
		{name: "internal transfer", legs: []leg{{"1-1001", 50}, {"1-1002", -50}}, want: map[string]int{}, transfers: 50},
		{name: "transfer with bank fee", legs: []leg{{"1-1001", 50}, {"5-9001", 5}, {"1-1002", -55}}, want: map[string]int{"operating/Payments: Bank Charges": -5}, transfers: 50},
		{name: "fixed asset purchase", legs: []leg{{"1-2001", 400}, {"1-1001", -400}}, want: map[string]int{"investing/Purchase of fixed assets: Vehicles": -400}},
		{name: "loan-financed part is not cash", legs: []leg{{"1-2001", 100}, {"2-2001", -80}, {"1-1001", -20}}, want: map[string]int{"investing/Purchase of fixed assets: Vehicles": -20}},
		{name: "pro rata split keeps every rupiah", legs: []leg{{"5-1001", 100}, {"5-2001", 100}, {"5-3001", 100}, {"2-1001", -200}, {"1-1001", -100}},
			want: map[string]int{"operating/Payments: Fuel - Solar/Diesel": -33, "operating/Payments: Vehicle Maintenance": -33, "operating/Payments: Driver Salary": -34}},
		{name: "receipt and payment in one journal", legs: []leg{{"1-1002", 100}, {"1-1100", -100}, {"5-1001", 30}, {"1-1001", -30}},
			want: map[string]int{"operating/Receipts from customers": 100, "operating/Payments: Fuel - Solar/Diesel": -30}},
		{name: "account override", override: "2-1001=financing", legs: []leg{{"2-1001", 60}, {"1-1001", -60}}, want: map[string]int{"financing/Payments: Accounts Payable": -60}},
		{name: "non-cash journal", legs: []leg{{"1-1100", 100}, {"4-1001", -100}}, want: map[string]int{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := cashFlowDB(t)
			if tc.override != "" {
				if _, err := db.Exec(`UPDATE accounts SET cash_flow_category=? WHERE code=?`, tc.override[7:], tc.override[:6]); err != nil {
					t.Fatal(err)
				}
			}
			post(t, db, "2026-11-10", true, tc.legs...)
			r := cashFlow(t, db, "2026-11-01", "2026-11-30")
			if got := flowLines(r); !maps.Equal(got, tc.want) {
				t.Errorf("lines: got %v, want %v", got, tc.want)
			}
			if r.Totals.TransfersIn != tc.transfers {
				t.Errorf("transfers = %d, want %d", r.Totals.TransfersIn, tc.transfers)
			}
			assertReconciles(t, db, r, "2026-11-30")
		})
	}
}

// November 2026 from the live books: net zero, yet Rp 9.65M in and out.
func TestCashFlow_November2026(t *testing.T) {
	t.Parallel()
	db := cashFlowDB(t)
	seedNovember(t, db)
	r := cashFlow(t, db, "2026-11-01", "2026-11-30")
	want := map[string]int{
		"operating/Receipts from customers":       8650000,
		"operating/Payments: Fuel - Solar/Diesel": -4800000,
		"operating/Payments: Tire Replacement":    -100000,
		"operating/Payments: Driver Salary":       -4750000,
		"financing/Shareholder advances received": 1000000,
	}
	if got := flowLines(r); !maps.Equal(got, want) {
		t.Errorf("lines: got %v, want %v", got, want)
	}
	if r.NetCashChange != 0 || r.OpeningCash != 0 || r.ClosingCash != 0 || len(r.Accounts) != 3 || r.Totals.TransfersIn != 1400000 {
		t.Errorf("unexpected totals: %+v", r)
	}
	if len(r.Warnings) != 0 { // salaries and the advance covering them share a date
		t.Errorf("unexpected warnings: %+v", r.Warnings)
	}
	assertReconciles(t, db, r, "2026-11-30")
	assertReconciles(t, db, cashFlow(t, db, "2026-11-01", "2026-12-02"), "2026-12-02")
}

func TestCashFlow_WarnsOnNegativeEndOfDayOnly(t *testing.T) {
	t.Parallel()
	db := cashFlowDB(t)
	// Negative between two entries of one day, fine by the end of it.
	post(t, db, "2026-11-01", true, leg{"5-1001", 800}, leg{"1-1002", -800})
	post(t, db, "2026-11-01", true, leg{"1-1002", 800}, leg{"2-1300", -800})
	// Negative overnight, twice, and again on the last day.
	post(t, db, "2026-11-05", true, leg{"5-1001", 300}, leg{"1-1002", -300})
	post(t, db, "2026-11-06", true, leg{"5-1001", 200}, leg{"1-1002", -200})
	post(t, db, "2026-11-07", true, leg{"1-1002", 900}, leg{"1-1100", -900})
	post(t, db, "2026-11-20", true, leg{"5-1001", 50}, leg{"1-1001", -50})
	got := map[string]int{}
	for _, w := range cashFlow(t, db, "2026-11-01", "2026-11-30").Warnings {
		got[w.Code+" "+w.Date] = w.LowestBalance
	}
	if want := map[string]int{"1-1002 2026-11-06": -500, "1-1001 2026-11-20": -50}; !maps.Equal(got, want) {
		t.Errorf("warnings: got %v, want %v", got, want)
	}
}

func seedNovember(t *testing.T, db *sql.DB) {
	t.Helper()
	post(t, db, "2026-11-01", true, leg{"1-1003", 6800000}, leg{"1-1100", -6800000})
	post(t, db, "2026-11-02", true, leg{"1-1002", 1400000}, leg{"1-1100", -1400000})
	post(t, db, "2026-11-02", true, leg{"1-1001", 450000}, leg{"1-1100", -450000})
	post(t, db, "2026-11-03", true, leg{"1-1003", 950000}, leg{"1-1002", -950000})
	post(t, db, "2026-11-10", true, leg{"5-1001", 450000}, leg{"1-1001", -450000})
	post(t, db, "2026-11-21", true, leg{"1-1003", 450000}, leg{"1-1002", -450000})
	post(t, db, "2026-11-25", true, leg{"5-1001", 4350000}, leg{"1-1003", -4350000})
	post(t, db, "2026-11-30", true, leg{"5-3001", 4750000}, leg{"1-1003", -4750000})
	post(t, db, "2026-11-30", true, leg{"5-2003", 100000}, leg{"1-1003", -100000})
	post(t, db, "2026-11-30", true, leg{"1-1003", 1000000}, leg{"2-1300", -1000000})
	post(t, db, "2026-11-15", false, leg{"1-1001", 9999}, leg{"4-1001", -9999}) // unposted
	post(t, db, "2026-12-01", true, leg{"1-1003", 400000}, leg{"1-1100", -400000})
}

// Random balanced journals must reconcile for any date range.
func TestCashFlow_InvariantHoldsForAnyRange(t *testing.T) {
	t.Parallel()
	db := cashFlowDB(t)
	rng := rand.New(rand.NewPCG(1, 2))
	codes := []string{"1-1001", "1-1002", "1-1003", "1-1100", "1-2001", "2-1001", "2-1300", "2-2001", "3-1001", "4-1001", "5-1001", "5-9001"}
	for range 150 {
		var legs []leg
		sum := 0
		for _, i := range rng.Perm(len(codes))[:1+rng.IntN(4)] {
			amount := rng.IntN(2000001) - 1000000
			if amount == 0 {
				amount = 1
			}
			legs = append(legs, leg{codes[i], amount})
			sum += amount
		}
		if sum != 0 {
			legs = append(legs, leg{codes[rng.IntN(len(codes))], -sum})
		}
		post(t, db, fmt.Sprintf("2026-11-%02d", 1+rng.IntN(30)), true, legs...)
	}
	for range 40 {
		a, b := 1+rng.IntN(30), 1+rng.IntN(30)
		from, to := fmt.Sprintf("2026-11-%02d", min(a, b)), fmt.Sprintf("2026-11-%02d", max(a, b))
		assertReconciles(t, db, cashFlow(t, db, from, to), to)
	}
	assertReconciles(t, db, cashFlow(t, db, "", ""), "9999-12-31")
}
