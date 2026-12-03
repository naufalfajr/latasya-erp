package model

// Cash flow statement activities, also the values of Account.CashFlowCategory.
const (
	CashFlowOperating = "operating"
	CashFlowInvesting = "investing"
	CashFlowFinancing = "financing"
)

// ReportRow is one row of an exported report. Cells are strings or int rupiah;
// a row without cells is a spacer.
type ReportRow struct {
	Cells []any
	Bold  bool
}
