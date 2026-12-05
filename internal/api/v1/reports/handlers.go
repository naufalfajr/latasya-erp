package reports

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	v1 "github.com/naufal/latasya-erp/internal/api/v1"
	"github.com/naufal/latasya-erp/internal/company"
	"github.com/naufal/latasya-erp/internal/model"
	"github.com/naufal/latasya-erp/internal/reporting"
)

type Handler struct {
	Reporting *reporting.Module
	Company   *company.Module
}

func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/reports/trial-balance", h.TrialBalance)
	mux.HandleFunc("GET /api/v1/reports/profit-loss", h.ProfitLoss)
	mux.HandleFunc("GET /api/v1/reports/balance-sheet", h.BalanceSheet)
	mux.HandleFunc("GET /api/v1/reports/cash-flow", h.CashFlow)
	mux.HandleFunc("GET /api/v1/reports/general-ledger", h.GeneralLedger)
	mux.HandleFunc("GET /api/v1/reports/book-lock", h.BookLock)
}

// BookLock is read-only on purpose: a client blocked by the lock must not be
// able to move it. Only an admin can, on the web.
func (h *Handler) BookLock(w http.ResponseWriter, r *http.Request) {
	if !v1.HasEffectiveCapability(r.Context(), model.CapReportsView) {
		v1.WriteError(w, r, http.StatusForbidden, v1.CodeForbidden, "reports.view capability required", nil)
		return
	}
	date, err := h.Company.LockedThrough(r.Context())
	if err != nil {
		v1.WriteError(w, r, http.StatusInternalServerError, v1.CodeInternal, "failed to read book lock", nil)
		return
	}
	var lockedThrough *string
	if date != "" {
		lockedThrough = &date
	}
	v1.WriteJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"locked_through": lockedThrough}})
}

func idr(n int) string {
	return fmt.Sprintf("%d", n)
}

func defaultDateRange() (string, string) {
	now := reporting.BusinessNow()
	from := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).Format("2006-01-02")
	to := now.Format("2006-01-02")
	return from, to
}

func getDateRange(r *http.Request) (string, string) {
	from := r.URL.Query().Get("from")
	to := r.URL.Query().Get("to")
	if from == "" || to == "" {
		from, to = defaultDateRange()
	}
	return from, to
}

type trialBalanceRowResp struct {
	AccountID     int    `json:"account_id"`
	AccountCode   string `json:"account_code"`
	AccountName   string `json:"account_name"`
	AccountType   string `json:"account_type"`
	NormalBalance string `json:"normal_balance"`
	TotalDebit    string `json:"total_debit"`
	TotalCredit   string `json:"total_credit"`
	Balance       string `json:"balance"`
}

type trialBalanceResp struct {
	Rows        []trialBalanceRowResp `json:"rows"`
	TotalDebit  string                `json:"total_debit"`
	TotalCredit string                `json:"total_credit"`
	From        string                `json:"from"`
	To          string                `json:"to"`
}

func (h *Handler) TrialBalance(w http.ResponseWriter, r *http.Request) {
	if !v1.HasEffectiveCapability(r.Context(), model.CapReportsView) {
		v1.WriteError(w, r, http.StatusForbidden, v1.CodeForbidden, "reports.view capability required", nil)
		return
	}
	from, to := getDateRange(r)

	report, err := h.Reporting.TrialBalance(r.Context(), from, to)
	if err != nil {
		v1.WriteError(w, r, http.StatusInternalServerError, v1.CodeInternal, "failed to generate trial balance", nil)
		return
	}

	resp := trialBalanceResp{From: from, To: to, Rows: make([]trialBalanceRowResp, 0, len(report.Rows))}
	for _, row := range report.Rows {
		resp.Rows = append(resp.Rows, trialBalanceRowResp{
			AccountID:     row.AccountID,
			AccountCode:   row.AccountCode,
			AccountName:   row.AccountName,
			AccountType:   row.AccountType,
			NormalBalance: row.NormalBalance,
			TotalDebit:    idr(row.TotalDebit),
			TotalCredit:   idr(row.TotalCredit),
			Balance:       idr(row.Balance),
		})
	}
	resp.TotalDebit = idr(report.TotalDebit)
	resp.TotalCredit = idr(report.TotalCredit)

	v1.WriteJSON(w, http.StatusOK, map[string]any{"data": resp})
}

type profitLossRowResp struct {
	AccountCode string `json:"account_code"`
	AccountName string `json:"account_name"`
	AccountType string `json:"account_type"`
	Amount      string `json:"amount"`
}

type profitLossResp struct {
	Revenue      []profitLossRowResp `json:"revenue"`
	Expenses     []profitLossRowResp `json:"expenses"`
	TotalRevenue string              `json:"total_revenue"`
	TotalExpense string              `json:"total_expense"`
	NetIncome    string              `json:"net_income"`
	From         string              `json:"from"`
	To           string              `json:"to"`
}

func (h *Handler) ProfitLoss(w http.ResponseWriter, r *http.Request) {
	if !v1.HasEffectiveCapability(r.Context(), model.CapReportsView) {
		v1.WriteError(w, r, http.StatusForbidden, v1.CodeForbidden, "reports.view capability required", nil)
		return
	}
	from, to := getDateRange(r)

	report, err := h.Reporting.ProfitLoss(r.Context(), from, to)
	if err != nil {
		v1.WriteError(w, r, http.StatusInternalServerError, v1.CodeInternal, "failed to generate profit & loss", nil)
		return
	}

	resp := profitLossResp{
		From:         from,
		To:           to,
		TotalRevenue: idr(report.TotalRevenue),
		TotalExpense: idr(report.TotalExpense),
		NetIncome:    idr(report.NetIncome),
		Revenue:      make([]profitLossRowResp, 0, len(report.Revenue)),
		Expenses:     make([]profitLossRowResp, 0, len(report.Expenses)),
	}
	for _, row := range report.Revenue {
		resp.Revenue = append(resp.Revenue, profitLossRowResp{
			AccountCode: row.AccountCode,
			AccountName: row.AccountName,
			AccountType: row.AccountType,
			Amount:      idr(row.Amount),
		})
	}
	for _, row := range report.Expenses {
		resp.Expenses = append(resp.Expenses, profitLossRowResp{
			AccountCode: row.AccountCode,
			AccountName: row.AccountName,
			AccountType: row.AccountType,
			Amount:      idr(row.Amount),
		})
	}

	v1.WriteJSON(w, http.StatusOK, map[string]any{"data": resp})
}

type balanceSheetRowResp struct {
	AccountCode string `json:"account_code"`
	AccountName string `json:"account_name"`
	Balance     string `json:"balance"`
}

type balanceSheetSectionResp struct {
	Accounts []balanceSheetRowResp `json:"accounts"`
	Total    string                `json:"total"`
}

type balanceSheetResp struct {
	Assets              balanceSheetSectionResp `json:"assets"`
	Liabilities         balanceSheetSectionResp `json:"liabilities"`
	Equity              balanceSheetSectionResp `json:"equity"`
	RetainedEarnings    string                  `json:"retained_earnings"`
	PriorYearsEarnings  string                  `json:"prior_years_earnings"`
	CurrentYearEarnings string                  `json:"current_year_earnings"`
	TotalLiabEquity     string                  `json:"total_liab_equity"`
	AsOf                string                  `json:"as_of"`
}

func toSectionResp(s reporting.BalanceSheetSection) balanceSheetSectionResp {
	rows := make([]balanceSheetRowResp, 0, len(s.Accounts))
	for _, a := range s.Accounts {
		rows = append(rows, balanceSheetRowResp{
			AccountCode: a.AccountCode,
			AccountName: a.AccountName,
			Balance:     idr(a.Balance),
		})
	}
	return balanceSheetSectionResp{Accounts: rows, Total: idr(s.Total)}
}

func (h *Handler) BalanceSheet(w http.ResponseWriter, r *http.Request) {
	if !v1.HasEffectiveCapability(r.Context(), model.CapReportsView) {
		v1.WriteError(w, r, http.StatusForbidden, v1.CodeForbidden, "reports.view capability required", nil)
		return
	}
	asOf := r.URL.Query().Get("date")
	if asOf == "" {
		asOf = reporting.BusinessNow().Format("2006-01-02")
	}

	report, err := h.Reporting.BalanceSheet(r.Context(), asOf)
	if err != nil {
		v1.WriteError(w, r, http.StatusInternalServerError, v1.CodeInternal, "failed to generate balance sheet", nil)
		return
	}

	resp := balanceSheetResp{
		Assets:              toSectionResp(report.Assets),
		Liabilities:         toSectionResp(report.Liabilities),
		Equity:              toSectionResp(report.Equity),
		RetainedEarnings:    idr(report.RetainedEarnings),
		PriorYearsEarnings:  idr(report.PriorYearsEarnings),
		CurrentYearEarnings: idr(report.CurrentYearEarnings),
		TotalLiabEquity:     idr(report.TotalLiabEquity),
		AsOf:                asOf,
	}
	v1.WriteJSON(w, http.StatusOK, map[string]any{"data": resp})
}

type cashFlowLineResp struct {
	Label     string `json:"label"`
	AccountID int    `json:"account_id"`
	Inflow    string `json:"inflow"`
	Outflow   string `json:"outflow"`
	Net       string `json:"net"`
}

type cashFlowSectionResp struct {
	Lines []cashFlowLineResp `json:"lines"`
	Net   string             `json:"net"`
}

type cashAccountFlowResp struct {
	AccountID    int    `json:"account_id"`
	Code         string `json:"code"`
	Name         string `json:"name"`
	Opening      string `json:"opening"`
	Inflow       string `json:"inflow"`
	Outflow      string `json:"outflow"`
	TransfersIn  string `json:"transfers_in"`
	TransfersOut string `json:"transfers_out"`
	Closing      string `json:"closing"`
}

type cashFlowWarningResp struct {
	AccountID     int    `json:"account_id"`
	Code          string `json:"code"`
	Name          string `json:"name"`
	Date          string `json:"date"`
	LowestBalance string `json:"lowest_balance"`
	Message       string `json:"message"`
}

type cashFlowRowResp struct {
	AccountCode string `json:"account_code"`
	AccountName string `json:"account_name"`
	Amount      string `json:"amount"`
}

// Figures are null when no account is classified as Cash/Bank.
type cashFlowResp struct {
	Operating      *cashFlowSectionResp  `json:"operating"`
	Investing      *cashFlowSectionResp  `json:"investing"`
	Financing      *cashFlowSectionResp  `json:"financing"`
	Accounts       []cashAccountFlowResp `json:"accounts"`
	Warnings       []cashFlowWarningResp `json:"warnings"`
	Movements      []cashFlowRowResp     `json:"movements"` // net per cash account, zero omitted
	TotalMovement  *string               `json:"total_movement"`
	NetCashChange  *string               `json:"net_cash_change"`
	OpeningCash    *string               `json:"opening_cash"`
	ClosingCash    *string               `json:"closing_cash"`
	From           string                `json:"from"`
	To             string                `json:"to"`
	CashConfigured bool                  `json:"cash_configured"`
}

func cashFlowSection(s reporting.CashFlowSection) *cashFlowSectionResp {
	resp := &cashFlowSectionResp{Lines: make([]cashFlowLineResp, 0, len(s.Lines)), Net: idr(s.Net)}
	for _, l := range s.Lines {
		resp.Lines = append(resp.Lines, cashFlowLineResp{Label: l.Label, AccountID: l.AccountID, Inflow: idr(l.Inflow), Outflow: idr(l.Outflow), Net: idr(l.Net)})
	}
	return resp
}

func (h *Handler) CashFlow(w http.ResponseWriter, r *http.Request) {
	if !v1.HasEffectiveCapability(r.Context(), model.CapReportsView) {
		v1.WriteError(w, r, http.StatusForbidden, v1.CodeForbidden, "reports.view capability required", nil)
		return
	}
	from, to := getDateRange(r)

	report, err := h.Reporting.CashFlow(r.Context(), from, to)
	if err != nil {
		v1.WriteError(w, r, http.StatusInternalServerError, v1.CodeInternal, "failed to generate cash flow", nil)
		return
	}

	resp := cashFlowResp{
		From:           from,
		To:             to,
		Accounts:       make([]cashAccountFlowResp, 0, len(report.Accounts)),
		Warnings:       make([]cashFlowWarningResp, 0, len(report.Warnings)),
		Movements:      make([]cashFlowRowResp, 0, len(report.Accounts)),
		CashConfigured: report.CashConfigured,
	}
	if report.CashConfigured {
		resp.Operating = cashFlowSection(report.Operating)
		resp.Investing = cashFlowSection(report.Investing)
		resp.Financing = cashFlowSection(report.Financing)
		resp.TotalMovement = reportIDRPtr(report.Totals.Inflow - report.Totals.Outflow)
		resp.NetCashChange = reportIDRPtr(report.NetCashChange)
		resp.OpeningCash = reportIDRPtr(report.OpeningCash)
		resp.ClosingCash = reportIDRPtr(report.ClosingCash)
	}
	for _, a := range report.Accounts {
		resp.Accounts = append(resp.Accounts, cashAccountFlowResp{
			AccountID: a.AccountID, Code: a.Code, Name: a.Name,
			Opening: idr(a.Opening), Inflow: idr(a.Inflow), Outflow: idr(a.Outflow),
			TransfersIn: idr(a.TransfersIn), TransfersOut: idr(a.TransfersOut), Closing: idr(a.Closing),
		})
		if net := a.Inflow - a.Outflow; net != 0 {
			resp.Movements = append(resp.Movements, cashFlowRowResp{AccountCode: a.Code, AccountName: a.Name, Amount: idr(net)})
		}
	}
	for _, warning := range report.Warnings {
		resp.Warnings = append(resp.Warnings, cashFlowWarningResp{
			AccountID: warning.AccountID, Code: warning.Code, Name: warning.Name,
			Date: warning.Date, LowestBalance: idr(warning.LowestBalance),
			Message: fmt.Sprintf("%s balance went negative (lowest %d on %s); an entry may be missing or misdated", warning.Name, warning.LowestBalance, warning.Date),
		})
	}

	v1.WriteJSON(w, http.StatusOK, map[string]any{"data": resp})
}

func reportIDRPtr(n int) *string {
	value := idr(n)
	return &value
}

type generalLedgerEntryResp struct {
	EntryDate   string `json:"entry_date"`
	Reference   string `json:"reference"`
	Description string `json:"description"`
	Debit       string `json:"debit"`
	Credit      string `json:"credit"`
	Balance     string `json:"balance"`
}

type generalLedgerResp struct {
	AccountID   int                      `json:"account_id"`
	AccountCode string                   `json:"account_code"`
	AccountName string                   `json:"account_name"`
	Entries     []generalLedgerEntryResp `json:"entries"`
	From        string                   `json:"from"`
	To          string                   `json:"to"`
}

func (h *Handler) GeneralLedger(w http.ResponseWriter, r *http.Request) {
	if !v1.HasEffectiveCapability(r.Context(), model.CapReportsView) {
		v1.WriteError(w, r, http.StatusForbidden, v1.CodeForbidden, "reports.view capability required", nil)
		return
	}
	from, to := getDateRange(r)
	accountIDStr := r.URL.Query().Get("account")
	accountID, err := strconv.Atoi(accountIDStr)
	if err != nil || accountID <= 0 {
		v1.WriteError(w, r, http.StatusBadRequest, v1.CodeInvalidRequest, "account query parameter required (integer account id)", nil)
		return
	}

	report, err := h.Reporting.GeneralLedger(r.Context(), accountID, from, to)
	if errors.Is(err, reporting.ErrNotFound) {
		v1.WriteError(w, r, http.StatusNotFound, v1.CodeNotFound, "account not found", nil)
		return
	}
	if err != nil {
		v1.WriteError(w, r, http.StatusInternalServerError, v1.CodeInternal, "failed to generate general ledger", nil)
		return
	}

	resp := generalLedgerResp{
		AccountID:   accountID,
		AccountCode: report.Code,
		AccountName: report.Name,
		From:        from,
		To:          to,
		Entries:     make([]generalLedgerEntryResp, 0, len(report.Entries)),
	}
	for _, e := range report.Entries {
		resp.Entries = append(resp.Entries, generalLedgerEntryResp{
			EntryDate:   e.EntryDate,
			Reference:   e.Reference,
			Description: e.Description,
			Debit:       idr(e.Debit),
			Credit:      idr(e.Credit),
			Balance:     idr(e.Balance),
		})
	}

	v1.WriteJSON(w, http.StatusOK, map[string]any{"data": resp})
}
