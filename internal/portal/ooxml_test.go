package portal

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/AbrahamCete/transparencia-cli/internal/portaltest"
)

func TestParseNumber(t *testing.T) {
	for in, want := range map[string]float64{"95943.96": 95943.96, "2.9899999999999999E-2": 0.0299, "+1.5E+2": 150, "5.": 5, "-.5": -0.5, "0": 0} {
		if got, ok := parseNumber(in); !ok || got != want {
			t.Errorf("%s = %v, %v", in, got, ok)
		}
	}
	// NaN, infinities, and Go literals are not decimal numbers.
	for _, in := range []string{"", ".", "nu", "NaN", "Inf", "Infinity", "1e999", "0x1p4", "0x_1p4", "1_000", "20,89", "1.234,5", " 1"} {
		if got, ok := parseNumber(in); ok {
			t.Errorf("%q accepted as %v", in, got)
		}
	}
}

func TestColumnIndex(t *testing.T) {
	for ref, want := range map[string]int{"A1": 0, "Z9": 25, "AA10": 26, "AB12": 27, "BL1": 63, "BM1": -1, "ZZZZZZZZZZZZZZ1": -1, "A": -1, "1": -1, "a1": -1, "A1B": -1, "": -1} {
		if got := columnIndex(ref); got != want {
			t.Errorf("%s = %d, want %d", ref, got, want)
		}
	}
}

func TestSheetsResolveByNameAndCellsAreSparse(t *testing.T) {
	body := portaltest.Workbook(
		portaltest.Sheet{Name: "Otra", Rows: [][]any{{"wrong"}}},
		portaltest.Sheet{Name: "HOJA DE EJEMPLO ÚNICA ", Rows: [][]any{
			append(make([]any, 27), "AB1", portaltest.Inline("inline"), portaltest.RawCell{Type: "e", XML: "<v>#NUM!</v>"}, portaltest.RawCell{Type: "str", XML: "<f>A1</f><v>formula</v>"}, 5),
		}},
	)
	wb, err := openWorkbook(bg, body)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := wb.sharedStrings(bg)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	err = wb.rows(bg, "Hoja de ejemplo única", shared, func(cells []cell) error {
		calls++
		want := []cell{{cellText, "AB1"}, {cellText, "inline"}, {cellOther, "#NUM!"}, {cellText, "formula"}, {cellNumber, "5"}}
		if len(cells) != 32 || fmt.Sprint(cells[27:]) != fmt.Sprint(want) || cells[0].kind != cellEmpty {
			t.Errorf("cells = %+v", cells)
		}
		return nil
	})
	if err != nil || calls != 1 {
		t.Fatalf("rows = %d, %v", calls, err)
	}
}

func TestCellsWithoutReferencesFollowEachOther(t *testing.T) {
	wb, err := openWorkbook(bg, portaltest.Workbook(portaltest.Sheet{Name: "S", Raw: `<x:worksheet xmlns:x="m"><x:sheetData><x:row><x:c><x:v>1</x:v></x:c><x:c r="C1"/><x:c><x:v>4</x:v></x:c></x:row><x:row/></x:sheetData></x:worksheet>`}))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	if err := wb.rows(bg, "S", nil, func(cells []cell) error { got = append(got, fmt.Sprint(cells)); return nil }); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ";") != "[{2 1} {0 } {0 } {2 4}];[]" {
		t.Errorf("rows = %v", got)
	}
}

// replacePart changes the body of one ZIP entry.
func replacePart(parts []portaltest.Part, name string, change func(string) string) []portaltest.Part {
	out := append([]portaltest.Part(nil), parts...)
	for i := range out {
		if out[i].Name == name {
			out[i].Body = change(out[i].Body)
		}
	}
	return out
}

// severanceRows is a valid sheet.
var severanceRows = [][]any{
	portaltest.Headers[portaltest.Severance],
	{"A", "B", "C", "13/07/2021", "01/08/2021", "07/11/2021", 1, 2},
	{"D", "E", "F", "13/07/2021", "01/08/2021", "07/11/2021", 3, 4},
}

func severanceErr(t *testing.T, export []byte) (*Result[Severance], error) {
	t.Helper()
	c, srv := newTestClient(t)
	srv.SetExport(portaltest.Severance, export)
	res, err := c.Severance(bg, Query{Limit: 5})
	if srv.Hits.Load() != 2 {
		t.Errorf("%d requests, want 2: a bad file must not be retried", srv.Hits.Load())
	}
	return res, err
}

func corrupt(body []byte, at int, v uint32) []byte {
	out := bytes.Clone(body)
	central := bytes.LastIndex(out, []byte("PK\x01\x02"))
	binary.LittleEndian.PutUint32(out[central+at:], v)
	return out
}

func TestHostileOuterFilesAreRefused(t *testing.T) {
	xlsx := portaltest.Workbook(portaltest.Sheet{Name: "HOJA1", Rows: severanceRows})
	good := portaltest.Wrap(xlsx)
	if _, err := severanceErr(t, good); err != nil {
		t.Fatal(err)
	}
	entry := portaltest.Part{Name: "a.xlsx", Body: string(xlsx)}
	var flood []portaltest.Part
	for i := range 5 * maxZipEntries {
		flood = append(flood, portaltest.Part{Name: fmt.Sprint("x", i, ".xlsx")})
	}
	for name, tt := range map[string]struct {
		body []byte
		want string
	}{
		"empty":           {[]byte{}, "not a valid ZIP"},
		"html":            {[]byte("<html>blocked</html>"), "not a valid ZIP"},
		"truncated":       {good[:len(good)/2], "not a valid ZIP"},
		"bare workbook":   {xlsx, "exactly one XLSX"},
		"no entries":      {portaltest.Zip(nil), "exactly one XLSX"},
		"two workbooks":   {portaltest.Zip([]portaltest.Part{entry, {Name: "b.xlsx", Body: string(xlsx)}}), "exactly one XLSX"},
		"another type":    {portaltest.Zip([]portaltest.Part{{Name: "a.csv", Body: "a"}}), "exactly one XLSX"},
		"entry flood":     {portaltest.Zip(flood), "too many ZIP entries"},
		"some entries":    {portaltest.Zip(flood[:maxOuterEntries+1]), "too many ZIP entries"},
		"outer bomb":      {portaltest.Wrap(make([]byte, maxWorkbookBytes+1)), "size safety limit"},
		"lying outer":     {corrupt(portaltest.Wrap(make([]byte, maxWorkbookBytes+1)), 24, 10), "truncated or corrupt"},
		"outer checksum":  {corrupt(good, 16, 1), "truncated or corrupt"},
		"inner not a ZIP": {portaltest.Wrap([]byte("<html>")), "not a valid XLSX"},
		"ZIP in ZIP":      {portaltest.Wrap(good), "has no part"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := severanceErr(t, tt.body)
			var up *UpstreamError
			if !errors.As(err, &up) || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestHostileWorkbooksAreRefused(t *testing.T) {
	const sheet = "xl/worksheets/sheet1.xml"
	parts := portaltest.Parts(portaltest.Sheet{Name: "HOJA1", Rows: severanceRows})
	with := func(name string, change func(string) string) []byte {
		return portaltest.Zip(replacePart(parts, name, change))
	}
	set := func(body string) func(string) string { return func(string) string { return body } }
	good := portaltest.Zip(parts)
	flood := parts
	for i := range maxZipEntries {
		flood = append(flood[:len(flood):len(flood)], portaltest.Part{Name: fmt.Sprint("x", i)})
	}

	for name, body := range map[string][]byte{
		"truncated":         good[:len(good)/2],
		"bad checksum":      corrupt(good, 16, 1),
		"false size":        corrupt(good, 24, 10),
		"too many entries":  portaltest.Zip(flood),
		"duplicate entries": portaltest.Zip(append(parts[:len(parts):len(parts)], parts[0])),
		"no workbook":       portaltest.Zip(parts[:1]),
		"sheet bomb":        with(sheet, set(strings.Repeat(" ", maxSheetBytes+1))),
		"string bomb":       with("xl/sharedStrings.xml", set(strings.Repeat(" ", maxSharedStringBytes+1))),
		"doctype":           with(sheet, func(s string) string { return `<!DOCTYPE a [<!ENTITY b "c">]>` + s }),
		"truncated XML":     with(sheet, func(s string) string { return s[:len(s)/2] }),
		"malformed XML":     with(sheet, set("<worksheet><a b></worksheet>")),
		"deep XML":          with(sheet, set(strings.Repeat("<a>", maxXMLDepth+1))),
		"bad string index":  with(sheet, set(`<worksheet><sheetData><row><c t="s"><v>99999</v></c></row></sheetData></worksheet>`)),
		"bad reference":     with(sheet, set(`<worksheet><sheetData><row><c r="ZZZ1"><v>1</v></c></row></sheetData></worksheet>`)),
		"attribute flood":   with(sheet, set(`<worksheet><sheetData><row`+strings.Repeat(` a="1"`, maxXMLAttributes+1)+`/></sheetData></worksheet>`)),
		"row flood": with(sheet, func(s string) string {
			return strings.Replace(s, "</sheetData>", strings.Repeat("<row/>", maxSheetRows)+"</sheetData>", 1)
		}),
		"long cell":             with(sheet, set(`<worksheet><sheetData><row><c t="str"><v>`+strings.Repeat("a", maxCellBytes+1)+`</v></c></row></sheetData></worksheet>`)),
		"no header":             with(sheet, set(`<worksheet><sheetData/></worksheet>`)),
		"external target":       with("xl/_rels/workbook.xml.rels", func(s string) string { return strings.ReplaceAll(s, " Target=", ` TargetMode="External" Target=`) }),
		"target outside of zip": with("xl/_rels/workbook.xml.rels", func(s string) string { return strings.ReplaceAll(s, "worksheets/", "../../etc/") }),
		"missing sheet":         portaltest.Workbook(portaltest.Sheet{Name: "Otra", Rows: severanceRows}),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := severanceErr(t, portaltest.Wrap(body))
			var up *UpstreamError
			if !errors.As(err, &up) {
				t.Errorf("err = %v", err)
			}
		})
	}
}

// TestSharedStringAmplificationIsRefused covers small files whose rows would expand to
// hundreds of megabytes by referring to one long shared string again and again.
func TestSharedStringAmplificationIsRefused(t *testing.T) {
	var raw strings.Builder
	raw.WriteString(`<worksheet><sheetData><row>`)
	for _, h := range severanceRows[0] {
		fmt.Fprintf(&raw, `<c t="inlineStr"><is><t>%s</t></is></c>`, h)
	}
	raw.WriteString(`</row>` + strings.Repeat(`<row>`+strings.Repeat(`<c t="s"><v>0</v></c>`, 8)+`</row>`, 9_000) + `</sheetData></worksheet>`)
	parts := portaltest.Parts(portaltest.Sheet{Name: "HOJA1", Raw: raw.String()})
	for name, tt := range map[string]struct {
		size int
		want string
	}{"longer than a cell": {maxCellBytes + 1, "a cell is too long"}, "longest allowed": {maxCellBytes, "more than 8 MiB of text"}} {
		t.Run(name, func(t *testing.T) {
			body := portaltest.Wrap(portaltest.Zip(replacePart(parts, "xl/sharedStrings.xml", func(string) string {
				return `<sst><si><t>` + strings.Repeat("a", tt.size) + `</t></si></sst>`
			})))
			if len(body) > 64<<10 {
				t.Fatalf("the file has %d bytes, so it shows no amplification", len(body))
			}
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := severanceErr(t, body)
			runtime.ReadMemStats(&after)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
			if got := (after.TotalAlloc - before.TotalAlloc) >> 20; got > 64 {
				t.Errorf("allocated %d MiB in total", got)
			}
		})
	}
}

func TestHugeXMLTokensAreRefusedEarly(t *testing.T) {
	huge := strings.Repeat("a", 8<<20)
	for name, raw := range map[string]string{
		"attribute": `<worksheet><sheetData><row x="` + huge + `"/></sheetData></worksheet>`,
		"name":      `<worksheet><` + huge + `/></worksheet>`,
		"text":      `<worksheet>` + huge + `</worksheet>`,
		"comment":   `<worksheet><!--` + huge + `--></worksheet>`,
	} {
		t.Run(name, func(t *testing.T) {
			wb, err := openWorkbook(bg, portaltest.Workbook(portaltest.Sheet{Name: "S", Raw: raw}))
			if err != nil {
				t.Fatal(err)
			}
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			err = wb.rows(bg, "S", nil, func([]cell) error { return nil })
			runtime.ReadMemStats(&after)
			var bad *formatError
			if !errors.As(err, &bad) || !strings.Contains(bad.msg, "XML token") {
				t.Errorf("err = %v", err)
			}
			if got := (after.TotalAlloc - before.TotalAlloc) >> 20; got > 4 {
				t.Errorf("allocated %d MiB", got)
			}
		})
	}
}

func TestCanceledContextStopsDecompression(t *testing.T) {
	ctx, cancel := context.WithCancel(bg)
	cancel()
	export := portaltest.Export(severanceRows...)
	if _, err := unwrapExport(ctx, export); !errors.Is(err, context.Canceled) {
		t.Errorf("outer file: %v", err)
	}
	inner, err := unwrapExport(bg, export)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := openWorkbook(ctx, inner); !errors.Is(err, context.Canceled) {
		t.Errorf("workbook: %v", err)
	}
	wb, err := openWorkbook(bg, inner)
	if err != nil {
		t.Fatal(err)
	}
	if err := wb.verify(ctx, exportSheet); !errors.Is(err, context.Canceled) {
		t.Errorf("sheet: %v", err)
	}
}

func TestHeaderChanges(t *testing.T) {
	for _, tt := range []struct {
		name string
		from int
		to   any
		want string // error text, or "" for success
	}{
		{"cosmetic", 6, " PERCEPCION\n mensual ** (€) ", ""},
		{"another unit", 6, "Percepción mensual (miles)", "another unit"},
		{"no unit", 7, "Total percibido", "another unit"},
		{"column gone", 2, nil, "lacks the columns: position"},
		{"duplicate", 2, "Nombre", "duplicated"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			head := append([]any(nil), severanceRows[0]...)
			head[tt.from] = tt.to
			res, err := severanceErr(t, portaltest.Export(head, severanceRows[1], severanceRows[2]))
			if tt.want == "" && (err != nil || *res.Rows[0].Monthly != 1) || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
				t.Fatalf("result = %+v, %v", res, err)
			}
		})
	}
	// The corrected spelling of the published typo works too.
	c, srv := newTestClient(t)
	head := append([]any(nil), portaltest.Headers[portaltest.Authorisations]...)
	head[4] = "Empresa / Actividad autorizada"
	row := []any{"A", "B", "C", "01/02/2020", "X", "01/03/2020"}
	srv.SetExport(portaltest.Authorisations, portaltest.Export(head, row, row, row))
	if res, err := c.RevolvingDoor(bg, Query{Limit: 1}); err != nil || *res.Rows[0].Company != "X" {
		t.Errorf("result = %+v, %v", res, err)
	}
}
