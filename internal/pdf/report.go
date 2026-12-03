package pdf

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/naufal/latasya-erp/internal/model"
)

// Report renders heading lines and rows on as many A4 pages as needed. The
// first cell is left-aligned; the others fill right-aligned columns ending at
// the right margin.
func Report(heading []string, rows []model.ReportRow) []byte {
	const colWidth, size, rowHeight = 60.0, 8.0, 14.0
	d := newDoc()
	y := pageHeight - 50.0
	for i, h := range heading {
		d.text(marginLeft, y, 14-2*float64(min(i, 2)), i < 2, h)
		y -= 17
	}
	y -= 8
	for _, row := range rows {
		if y < 50 {
			d.newPage()
			y = pageHeight - 50
		}
		for i, cell := range row.Cells {
			s := fmt.Sprint(cell)
			if n, ok := cell.(int); ok {
				s = formatAccounting(n)
			}
			if i == 0 {
				space := marginRight - marginLeft - colWidth*float64(len(row.Cells)-1)
				for len(s) > 0 && stringWidth(s, size, row.Bold) > space {
					s = s[:len(s)-1]
				}
				d.text(marginLeft, y, size, row.Bold, s)
				continue
			}
			d.textRight(marginRight-colWidth*float64(len(row.Cells)-1-i), y, size, row.Bold, s)
		}
		y -= rowHeight
	}
	return d.render()
}

// formatAccounting renders 1234 as "1.234" and -1234 as "(1.234)".
func formatAccounting(n int) string {
	if n < 0 {
		return "(" + formatAccounting(-n) + ")"
	}
	s := strconv.Itoa(n)
	var groups []string
	for len(s) > 3 {
		groups = append([]string{s[len(s)-3:]}, groups...)
		s = s[:len(s)-3]
	}
	return strings.Join(append([]string{s}, groups...), ".")
}
