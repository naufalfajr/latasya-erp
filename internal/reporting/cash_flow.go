package reporting

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"math/bits"
	"slices"
	"strings"

	"github.com/naufal/latasya-erp/internal/model"
)

// CashFlowLine is the cash received from or paid to one counterpart account.
// Receipts and payments of the same account are separate lines.
type CashFlowLine struct {
	Label     string
	AccountID int
	Inflow    int
	Outflow   int
	Net       int
}

// CashFlowSection is one activity: operating, investing or financing.
type CashFlowSection struct {
	Name  string
	Lines []CashFlowLine
	Net   int
}

// CashAccountFlow is the gross activity of one cash account. Inflow and
// Outflow include the transfers.
type CashAccountFlow struct {
	AccountID    int
	Code         string
	Name         string
	Opening      int
	Inflow       int
	Outflow      int
	TransfersIn  int
	TransfersOut int
	Closing      int
}

// CashFlowWarning reports a cash account whose end-of-day balance went negative,
// which usually means a missing or misdated entry.
type CashFlowWarning struct {
	AccountID     int
	Code          string
	Name          string
	Date          string // first date the lowest balance was reached
	LowestBalance int
}

// CashFlowReport is a direct-method cash flow statement (IAS 7 / PSAK 207).
type CashFlowReport struct {
	Operating      CashFlowSection
	Investing      CashFlowSection
	Financing      CashFlowSection
	NetCashChange  int
	OpeningCash    int
	ClosingCash    int // from the ledger, independent of NetCashChange
	Accounts       []CashAccountFlow
	Totals         CashAccountFlow // sums of Accounts
	Warnings       []CashFlowWarning
	CashConfigured bool
}

// Sections returns the three activities in statement order.
func (r *CashFlowReport) Sections() []CashFlowSection {
	return []CashFlowSection{r.Operating, r.Investing, r.Financing}
}

// HasActivity reports whether any cash account moved, transfers included.
func (r *CashFlowReport) HasActivity() bool {
	return r.Totals.Inflow != 0 || r.Totals.Outflow != 0
}

type cashJournalLine struct {
	entryID   int
	date      string
	accountID int
	isCash    bool
	debit     int
	credit    int
}

type cashCounterpart struct {
	id                        int
	code, name, typ, category string
	received, paid            int
}

// CashFlow returns the direct-method cash flow statement for a date range.
func (m *Module) CashFlow(ctx context.Context, dateFrom, dateTo string) (*CashFlowReport, error) {
	if dateTo == "" {
		dateTo = "9999-12-31"
	}
	report := &CashFlowReport{
		Operating: CashFlowSection{Name: model.CashFlowOperating},
		Investing: CashFlowSection{Name: model.CashFlowInvesting},
		Financing: CashFlowSection{Name: model.CashFlowFinancing},
	}
	// One transaction, so both queries read the same snapshot of the books.
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin cash flow: %w", err)
	}
	defer tx.Rollback()
	if err := cashAccountBalances(ctx, tx, report, dateFrom, dateTo); err != nil {
		return nil, err
	}
	if len(report.Accounts) == 0 {
		return report, nil
	}
	report.CashConfigured = true

	rows, err := tx.QueryContext(ctx, `
		SELECT je.id, je.entry_date, a.id, a.code, a.name, a.account_type,
			COALESCE(a.cash_flow_category, ''), a.is_cash, jl.debit, jl.credit
		FROM journal_entries je
		JOIN journal_lines jl ON jl.entry_id = je.id
		JOIN accounts a ON a.id = jl.account_id
		WHERE je.is_posted = 1 AND je.entry_date >= ? AND je.entry_date <= ?
			AND EXISTS (
				SELECT 1 FROM journal_lines cl
				JOIN accounts ca ON ca.id = cl.account_id AND ca.is_cash = 1
				WHERE cl.entry_id = je.id)
		ORDER BY je.entry_date, je.id, jl.id`, dateFrom, dateTo)
	if err != nil {
		return nil, fmt.Errorf("cash flow query: %w", err)
	}
	defer rows.Close()

	cash := make(map[int]*CashAccountFlow, len(report.Accounts))
	running := make(map[int]int, len(report.Accounts))
	lowest := make(map[int]CashFlowWarning, len(report.Accounts))
	for i := range report.Accounts {
		a := &report.Accounts[i]
		cash[a.AccountID] = a
		running[a.AccountID] = a.Opening
		lowest[a.AccountID] = CashFlowWarning{AccountID: a.AccountID, Code: a.Code, Name: a.Name, Date: dateFrom, LowestBalance: a.Opening}
	}
	counterparts := map[int]*cashCounterpart{}

	// Entries have no time of day, so only end-of-day balances are meaningful.
	endDay := func(date string) {
		for id, low := range lowest {
			if running[id] < low.LowestBalance {
				low.Date, low.LowestBalance = date, running[id]
				lowest[id] = low
			}
		}
	}

	var journal []cashJournalLine
	flush := func() {
		postCashJournal(journal, cash, counterparts)
		for _, l := range journal {
			if l.isCash {
				running[l.accountID] += l.debit - l.credit
			}
		}
		journal = journal[:0]
	}
	for rows.Next() {
		var l cashJournalLine
		var c cashCounterpart
		if err := rows.Scan(&l.entryID, &l.date, &c.id, &c.code, &c.name, &c.typ, &c.category, &l.isCash, &l.debit, &l.credit); err != nil {
			return nil, fmt.Errorf("scan cash flow: %w", err)
		}
		l.accountID = c.id
		if !l.isCash && counterparts[c.id] == nil {
			counterparts[c.id] = &c
		}
		if len(journal) > 0 && journal[0].entryID != l.entryID {
			date := journal[0].date
			flush()
			if date != l.date {
				endDay(date)
			}
		}
		journal = append(journal, l)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate cash flow: %w", err)
	}
	if len(journal) > 0 {
		date := journal[0].date
		flush()
		endDay(date)
	}

	report.addSections(counterparts)
	for _, a := range report.Accounts {
		report.Totals.Opening += a.Opening
		report.Totals.Inflow += a.Inflow
		report.Totals.Outflow += a.Outflow
		report.Totals.TransfersIn += a.TransfersIn
		report.Totals.TransfersOut += a.TransfersOut
		report.Totals.Closing += a.Closing
		if low := lowest[a.AccountID]; low.LowestBalance < 0 {
			report.Warnings = append(report.Warnings, low)
		}
	}
	report.OpeningCash, report.ClosingCash = report.Totals.Opening, report.Totals.Closing
	return report, nil
}

// cashAccountBalances lists every cash account, including inactive ones and
// those without activity, with its ledger balance before and at the period end.
func cashAccountBalances(ctx context.Context, tx *sql.Tx, report *CashFlowReport, dateFrom, dateTo string) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT a.id, a.code, a.name,
			COALESCE(SUM(CASE WHEN l.entry_date < ? THEN l.debit - l.credit END), 0),
			COALESCE(SUM(l.debit - l.credit), 0)
		FROM accounts a
		LEFT JOIN (
			SELECT jl.account_id, jl.debit, jl.credit, je.entry_date
			FROM journal_lines jl
			JOIN journal_entries je ON je.id = jl.entry_id
			WHERE je.is_posted = 1 AND je.entry_date <= ?
		) l ON l.account_id = a.id
		WHERE a.is_cash = 1
		GROUP BY a.id, a.code, a.name
		ORDER BY a.code`, dateFrom, dateTo)
	if err != nil {
		return fmt.Errorf("cash accounts query: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var a CashAccountFlow
		if err := rows.Scan(&a.AccountID, &a.Code, &a.Name, &a.Opening, &a.Closing); err != nil {
			return fmt.Errorf("scan cash account: %w", err)
		}
		report.Accounts = append(report.Accounts, a)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate cash accounts: %w", err)
	}
	return nil
}

// postCashJournal adds one journal to the cash accounts and its counterparts.
//
// Cash received is matched to the counterpart credits and cash paid to the
// counterpart debits. Cash beyond the counterparts is a transfer between cash
// accounts. Counterparts beyond the cash are non-cash (the loan-financed part
// of a purchase), so the cash is split over them pro rata.
func postCashJournal(journal []cashJournalLine, cash map[int]*CashAccountFlow, counterparts map[int]*cashCounterpart) {
	var cashDebits, cashCredits, otherDebits, otherCredits []int
	var cashIn, cashOut, debits, credits int
	for _, l := range journal {
		if l.isCash {
			cash[l.accountID].Inflow += l.debit
			cash[l.accountID].Outflow += l.credit
			cashDebits, cashCredits = append(cashDebits, l.debit), append(cashCredits, l.credit)
			otherDebits, otherCredits = append(otherDebits, 0), append(otherCredits, 0)
			cashIn, cashOut = cashIn+l.debit, cashOut+l.credit
		} else {
			cashDebits, cashCredits = append(cashDebits, 0), append(cashCredits, 0)
			otherDebits, otherCredits = append(otherDebits, l.debit), append(otherCredits, l.credit)
			debits, credits = debits+l.debit, credits+l.credit
		}
	}
	received := prorate(min(cashIn, credits), otherCredits)
	paid := prorate(min(cashOut, debits), otherDebits)
	transfer := max(cashIn-credits, 0)
	transfersIn := prorate(transfer, cashDebits)
	transfersOut := prorate(transfer, cashCredits)
	for i, l := range journal {
		if l.isCash {
			cash[l.accountID].TransfersIn += transfersIn[i]
			cash[l.accountID].TransfersOut += transfersOut[i]
		} else {
			counterparts[l.accountID].received += received[i]
			counterparts[l.accountID].paid += paid[i]
		}
	}
}

// prorate splits amount over weights in integers; the shares always sum to
// amount. amount must not exceed the sum of weights.
func prorate(amount int, weights []int) []int {
	total := 0
	for _, w := range weights {
		total += w
	}
	shares := make([]int, len(weights))
	if total == 0 {
		return shares
	}
	cumulative, allocated := 0, 0
	for i, w := range weights {
		cumulative += w
		hi, lo := bits.Mul64(uint64(amount), uint64(cumulative)) // 128-bit: rupiah squared can overflow
		upTo, _ := bits.Div64(hi, lo, uint64(total))
		shares[i] = int(upTo) - allocated
		allocated = int(upTo)
	}
	return shares
}

func (r *CashFlowReport) addSections(counterparts map[int]*cashCounterpart) {
	sorted := make([]*cashCounterpart, 0, len(counterparts))
	for _, c := range counterparts {
		sorted = append(sorted, c)
	}
	slices.SortFunc(sorted, func(a, b *cashCounterpart) int { return cmp.Compare(a.code, b.code) })
	for _, c := range sorted {
		category, receivedLabel, paidLabel := classifyCashFlow(c.code, c.name, c.typ, c.category)
		section := &r.Operating
		switch category {
		case model.CashFlowInvesting:
			section = &r.Investing
		case model.CashFlowFinancing:
			section = &r.Financing
		}
		if c.received != 0 {
			section.Lines = append(section.Lines, CashFlowLine{Label: receivedLabel, AccountID: c.id, Inflow: c.received, Net: c.received})
		}
		if c.paid != 0 {
			section.Lines = append(section.Lines, CashFlowLine{Label: paidLabel, AccountID: c.id, Outflow: c.paid, Net: -c.paid})
		}
		section.Net += c.received - c.paid
	}
	r.NetCashChange = r.Operating.Net + r.Investing.Net + r.Financing.Net
}

// classifyCashFlow returns the activity of a counterpart account and its line
// labels for cash received and cash paid. override, when set, wins over the
// default chart-of-accounts mapping.
func classifyCashFlow(code, name, accountType, override string) (category, received, paid string) {
	category, received, paid = model.CashFlowOperating, "Receipts: "+name, "Payments: "+name
	switch {
	case accountType == accountTypeEquity:
		category, received, paid = model.CashFlowFinancing, "Capital contributions: "+name, "Dividends and withdrawals: "+name
	case code == "2-1300": // shareholder loan, filed among the current liabilities
		category, received, paid = model.CashFlowFinancing, "Shareholder advances received", "Shareholder advances repaid"
	case accountType == accountTypeLiability && strings.HasPrefix(code, "2-2"):
		category, received, paid = model.CashFlowFinancing, "Loan proceeds: "+name, "Loan repayments: "+name
	case accountType == accountTypeAsset && strings.HasPrefix(code, "1-2"):
		category, received, paid = model.CashFlowInvesting, "Sale of fixed assets: "+name, "Purchase of fixed assets: "+name
	case code == "1-1100":
		received, paid = "Receipts from customers", "Refunds to customers"
	case accountType == accountTypeRevenue:
		received, paid = "Receipts from customers: "+name, "Refunds to customers: "+name
	case code == "2-1001":
		received, paid = "Refunds from suppliers", "Payments to suppliers"
	case code == "1-1200", code == "1-1300":
		received, paid = "Refunds of prepayments: "+name, "Prepayments: "+name
	}
	if override != "" && override != category {
		return override, "Receipts: " + name, "Payments: " + name
	}
	return category, received, paid
}

// Rows lays the report out for the PDF and Excel exports.
func (r *CashFlowReport) Rows() []model.ReportRow {
	var rows []model.ReportRow
	add := func(bold bool, cells ...any) { rows = append(rows, model.ReportRow{Bold: bold, Cells: cells}) }
	if !r.CashConfigured {
		add(false, "No accounts are classified as Cash / Bank")
		return rows
	}
	if r.HasActivity() {
		for _, s := range r.Sections() {
			add(true, "Cash flows from "+s.Name+" activities")
			for _, l := range s.Lines {
				add(false, l.Label, l.Net)
			}
			add(true, "Net cash from "+s.Name+" activities", s.Net)
			add(false)
		}
	} else {
		add(false, "No cash transactions in this period")
	}
	add(true, "Net increase/(decrease) in cash", r.NetCashChange)
	add(false, "Cash at beginning of period", r.OpeningCash)
	add(true, "Cash at end of period", r.ClosingCash)
	add(false)
	add(true, "Cash accounts", "Opening", "Inflow", "Outflow", "Transfers in", "Transfers out", "Closing")
	for _, a := range r.Accounts {
		add(false, a.Code+" "+a.Name, a.Opening, a.Inflow, a.Outflow, a.TransfersIn, a.TransfersOut, a.Closing)
	}
	t := r.Totals
	add(true, "Total", t.Opening, t.Inflow, t.Outflow, t.TransfersIn, t.TransfersOut, t.Closing)
	add(false, "Inflow and outflow include transfers between cash accounts.")
	for _, w := range r.Warnings {
		add(false, "Negative balance on "+w.Date+": "+w.Name, w.LowestBalance)
	}
	return rows
}
