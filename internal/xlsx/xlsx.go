// Package xlsx writes a minimal single-sheet Excel workbook using only the
// standard library.
package xlsx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"

	"github.com/naufal/latasya-erp/internal/model"
)

const xmlHead = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"

// parts are the fixed workbook files. Style 0 is plain, 1 bold; both show
// negative numbers in parentheses.
var parts = [][2]string{
	{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/><Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/></Types>`},
	{"_rels/.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
	{"xl/workbook.xml", `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Report" sheetId="1" r:id="rId1"/></sheets></workbook>`},
	{"xl/_rels/workbook.xml.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/></Relationships>`},
	{"xl/styles.xml", `<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><numFmts count="1"><numFmt numFmtId="164" formatCode="#,##0;(#,##0)"/></numFmts><fonts count="2"><font><sz val="11"/><name val="Calibri"/></font><font><b/><sz val="11"/><name val="Calibri"/></font></fonts><fills count="2"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill></fills><borders count="1"><border><left/><right/><top/><bottom/><diagonal/></border></borders><cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs><cellXfs count="2"><xf numFmtId="164" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1"/><xf numFmtId="164" fontId="1" fillId="0" borderId="0" xfId="0" applyNumberFormat="1" applyFont="1"/></cellXfs></styleSheet>`},
}

// Report writes heading lines and rows. Int cells become numbers, everything
// else inline text, so no cell is ever evaluated as a formula.
func Report(heading []string, rows []model.ReportRow) ([]byte, error) {
	var all []model.ReportRow
	for _, h := range heading {
		all = append(all, model.ReportRow{Bold: true, Cells: []any{h}})
	}
	all = append(append(all, model.ReportRow{}), rows...)

	var sheet bytes.Buffer
	sheet.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><cols><col min="1" max="1" width="60" customWidth="1"/><col min="2" max="7" width="16" customWidth="1"/></cols><sheetData>`)
	for i, row := range all {
		fmt.Fprintf(&sheet, `<row r="%d">`, i+1)
		for c, cell := range row.Cells {
			style := 0
			if row.Bold {
				style = 1
			}
			ref := fmt.Sprintf("%c%d", 'A'+c, i+1) // ponytail: 26 columns at most
			if n, ok := cell.(int); ok {
				fmt.Fprintf(&sheet, `<c r="%s" s="%d"><v>%d</v></c>`, ref, style, n)
				continue
			}
			fmt.Fprintf(&sheet, `<c r="%s" s="%d" t="inlineStr"><is><t>`, ref, style)
			if err := xml.EscapeText(&sheet, []byte(fmt.Sprint(cell))); err != nil {
				return nil, fmt.Errorf("escape cell: %w", err)
			}
			sheet.WriteString(`</t></is></c>`)
		}
		sheet.WriteString(`</row>`)
	}
	sheet.WriteString(`</sheetData></worksheet>`)

	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, part := range append(parts[:len(parts):len(parts)], [2]string{"xl/worksheets/sheet1.xml", sheet.String()}) {
		w, err := zw.Create(part[0])
		if err != nil {
			return nil, fmt.Errorf("create %s: %w", part[0], err)
		}
		if _, err := w.Write([]byte(xmlHead + part[1])); err != nil {
			return nil, fmt.Errorf("write %s: %w", part[0], err)
		}
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("close workbook: %w", err)
	}
	return out.Bytes(), nil
}
