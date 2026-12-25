// Package portaltest provides small XLSX workbooks and an in-process fake of the
// transparency portal for tests.
package portaltest

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
)

// Inline is a cell stored as an inline string instead of a shared string.
type Inline string

// Number is a numeric cell with its exact stored digits.
type Number string

// RawCell is a literal cell body with its type, such as {"e", "<v>#NUM!</v>"}.
type RawCell struct{ Type, XML string }

// Sheet is one worksheet. Rows hold strings, numbers, Number, Inline, RawCell, or nil for a cell
// that the file omits.
type Sheet struct {
	Name string
	Rows [][]any
	Raw  string // replaces the whole sheet XML when it is not empty
}

// Workbook builds an XLSX file. Part numbers run against the sheet order, so code that
// guesses sheetN.xml reads the wrong sheet.
func Workbook(sheets ...Sheet) []byte { return Zip(Parts(sheets...)) }

// Part is one ZIP entry.
type Part struct{ Name, Body string }

// Parts returns the ZIP entries of Workbook, so that tests can corrupt them.
func Parts(sheets ...Sheet) []Part {
	var shared []string
	index := map[string]int{}
	var list, rels strings.Builder
	var parts []Part
	for i, s := range sheets {
		file := fmt.Sprintf("worksheets/sheet%d.xml", len(sheets)-i)
		fmt.Fprintf(&list, `<sheet name="%s" sheetId="%d" r:id="rId%d"/>`, esc(s.Name), i+40, i+7)
		fmt.Fprintf(&rels, `<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="%s"/>`, i+7, file)
		body := s.Raw
		if body == "" {
			body = sheetXML(s.Rows, func(text string) int {
				n, ok := index[text]
				if !ok {
					n = len(shared)
					index[text] = n
					shared = append(shared, text)
				}
				return n
			})
		}
		parts = append(parts, Part{"xl/" + file, body})
	}
	rels.WriteString(`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/sharedStrings" Target="/xl/sharedStrings.xml"/>`)
	var sst strings.Builder
	for i, s := range shared {
		if i%2 == 0 { // rich text runs with a phonetic hint that is not part of the value
			half := len([]rune(s)) / 2
			fmt.Fprintf(&sst, `<si><r><rPr><b/></rPr><t xml:space="preserve">%s</t></r><rPh sb="0" eb="1"><t>PHONETIC</t></rPh><r><t xml:space="preserve">%s</t></r></si>`, esc(string([]rune(s)[:half])), esc(string([]rune(s)[half:])))
			continue
		}
		fmt.Fprintf(&sst, `<si><t xml:space="preserve">%s</t></si>`, esc(s))
	}
	const ns = `xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	return append(parts,
		Part{"xl/workbook.xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><workbook ` + ns + `><workbookPr codeName="ThisWorkbook"/><sheets>` + list.String() + `</sheets></workbook>`},
		Part{"xl/_rels/workbook.xml.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` + rels.String() + `</Relationships>`},
		Part{"xl/sharedStrings.xml", `<sst ` + ns + `>` + sst.String() + `</sst>`},
	)
}

// Zip packs the parts.
func Zip(parts []Part) []byte {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, p := range parts {
		w, err := zw.Create(p.Name)
		if err != nil {
			panic(err)
		}
		if _, err := w.Write([]byte(p.Body)); err != nil {
			panic(err)
		}
	}
	if err := zw.Close(); err != nil {
		panic(err)
	}
	return b.Bytes()
}

func esc(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func sheetXML(rows [][]any, intern func(string) int) string {
	var b strings.Builder
	b.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><cols><col min="1" max="2"/></cols><sheetData>`)
	for i, row := range rows {
		fmt.Fprintf(&b, `<row r="%d">`, i+1)
		for j, v := range row {
			ref := columnName(j) + strconv.Itoa(i+1)
			switch v := v.(type) {
			case nil:
			case string:
				fmt.Fprintf(&b, `<c r="%s" s="3" t="s"><v>%d</v></c>`, ref, intern(v))
			case Inline:
				fmt.Fprintf(&b, `<c r="%s" t="inlineStr"><is><t>%s</t></is></c>`, ref, esc(string(v)))
			case RawCell:
				fmt.Fprintf(&b, `<c r="%s" t="%s">%s</c>`, ref, v.Type, v.XML)
			default:
				fmt.Fprintf(&b, `<c r="%s"><f>1+1</f><v>%v</v></c>`, ref, v)
			}
		}
		b.WriteString(`</row>`)
	}
	b.WriteString(`</sheetData><mergeCells count="1"><mergeCell ref="A1:B1"/></mergeCells></worksheet>`)
	return b.String()
}

func columnName(i int) string {
	name := ""
	for i++; i > 0; i = (i - 1) / 26 {
		name = string(rune('A'+(i-1)%26)) + name
	}
	return name
}
