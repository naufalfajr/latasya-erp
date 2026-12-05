package handler

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/naufal/latasya-erp/internal/account"
	"github.com/naufal/latasya-erp/internal/auth"
	"github.com/naufal/latasya-erp/internal/model"
	"github.com/naufal/latasya-erp/internal/pdf"
	"github.com/naufal/latasya-erp/internal/reporting"
	"github.com/naufal/latasya-erp/internal/xlsx"
)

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

func (h *Handler) TrialBalance(w http.ResponseWriter, r *http.Request) {
	from, to := getDateRange(r)

	report, err := h.Reporting.TrialBalance(r.Context(), from, to)
	if err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}

	h.render(w, r, "templates/reports/trial_balance.html", "Trial Balance", map[string]any{
		"Rows":        report.Rows,
		"TotalDebit":  report.TotalDebit,
		"TotalCredit": report.TotalCredit,
		"From":        from,
		"To":          to,
	})
}

func (h *Handler) ProfitLoss(w http.ResponseWriter, r *http.Request) {
	from, to := getDateRange(r)

	report, err := h.Reporting.ProfitLoss(r.Context(), from, to)
	if err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}

	h.render(w, r, "templates/reports/profit_loss.html", "Profit & Loss", map[string]any{
		"Report": report,
		"From":   from,
		"To":     to,
	})
}

func (h *Handler) BalanceSheet(w http.ResponseWriter, r *http.Request) {
	asOf := r.URL.Query().Get("date")
	if asOf == "" {
		asOf = reporting.BusinessNow().Format("2006-01-02")
	}

	report, err := h.Reporting.BalanceSheet(r.Context(), asOf)
	if err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}

	h.render(w, r, "templates/reports/balance_sheet.html", "Balance Sheet", map[string]any{
		"Report": report,
		"AsOf":   asOf,
	})
}

func (h *Handler) CashFlowReport(w http.ResponseWriter, r *http.Request) {
	from, to := getDateRange(r)

	report, err := h.Reporting.CashFlow(r.Context(), from, to)
	if err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}

	h.render(w, r, "templates/reports/cash_flow.html", "Cash Flow", map[string]any{
		"Report":  report,
		"From":    from,
		"To":      to,
		"Presets": periodPresets(time.Now()),
	})
}

type periodPreset struct{ Label, From, To string }

var businessZone = time.FixedZone("WIB", 7*60*60)

func periodPresets(now time.Time) []periodPreset {
	now = now.In(businessZone)
	day := func(y int, m time.Month, d int) string {
		return time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
	}
	y, m, d := now.Date()
	return []periodPreset{
		{"This month", day(y, m, 1), day(y, m, d)},
		{"Last month", day(y, m-1, 1), day(y, m, 0)},
		{"This year", day(y, 1, 1), day(y, m, d)},
	}
}

// CashFlowExport serves the statement as a PDF or Excel download.
func (h *Handler) CashFlowExport(w http.ResponseWriter, r *http.Request) {
	from, to := getDateRange(r)
	for _, date := range []string{from, to} {
		if _, err := time.Parse(time.DateOnly, date); err != nil {
			http.Error(w, "Invalid date", http.StatusBadRequest)
			return
		}
	}
	report, err := h.Reporting.CashFlow(r.Context(), from, to)
	if err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	company, err := h.Company.Get(r.Context())
	if err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	heading := []string{company.Name, "Statement of cash flows", "Period " + from + " to " + to + " (IDR)"}

	var data []byte
	ext, contentType := "pdf", "application/pdf"
	if strings.HasSuffix(r.URL.Path, ".xlsx") {
		ext, contentType = "xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
		if data, err = xlsx.Report(heading, report.Rows()); err != nil {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
	} else {
		data = pdf.Report(heading, report.Rows())
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", "cash-flow-"+from+"-"+to+"."+ext))
	w.Write(data)
}

func (h *Handler) GeneralLedger(w http.ResponseWriter, r *http.Request) {
	from, to := getDateRange(r)
	accountIDStr := r.URL.Query().Get("account")
	accountID, _ := strconv.Atoi(accountIDStr)

	active := true
	accountResult, _ := h.Accounts.List(r.Context(), account.Filter{IsActive: &active})

	var report *reporting.GeneralLedgerReport
	if accountID > 0 {
		var err error
		report, err = h.Reporting.GeneralLedger(r.Context(), accountID, from, to)
		if err != nil && !errors.Is(err, reporting.ErrNotFound) {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
	}
	var entries []reporting.GeneralLedgerEntry
	var totalDebit, totalCredit, net int
	if report != nil {
		entries, totalDebit, totalCredit, net = report.Entries, report.TotalDebit, report.TotalCredit, report.Net
	}

	h.render(w, r, "templates/reports/general_ledger.html", "General Ledger", map[string]any{
		"Accounts":        accountResult.Accounts,
		"Entries":         entries,
		"SelectedAccount": report,
		"AccountID":       accountID,
		"From":            from,
		"To":              to,
		"TotalDebit":      totalDebit,
		"TotalCredit":     totalCredit,
		"Net":             net,
	})
}

func (h *Handler) RegisterReportingRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", h.Dashboard)
	reports := http.NewServeMux()
	reports.HandleFunc("GET /reports/trial-balance", h.TrialBalance)
	reports.HandleFunc("GET /reports/profit-loss", h.ProfitLoss)
	reports.HandleFunc("GET /reports/balance-sheet", h.BalanceSheet)
	reports.HandleFunc("GET /reports/cash-flow", h.CashFlowReport)
	reports.HandleFunc("GET /reports/cash-flow.pdf", h.CashFlowExport)
	reports.HandleFunc("GET /reports/cash-flow.xlsx", h.CashFlowExport)
	reports.HandleFunc("GET /reports/general-ledger", h.GeneralLedger)
	mux.Handle("/reports/", auth.RequireCapability(model.CapReportsView)(reports))
}
